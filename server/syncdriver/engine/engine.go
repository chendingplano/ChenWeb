// Package engine keeps the SemOS folder on a computer in step with the user's Cloud Files and
// synced shared folders (openspec cloud-file-driver, sync-driver-engine). One goroutine makes
// every change, so the rules in reconcile.go never race with each other: local changes, the
// server's change feed and full comparisons all end in the same three-fingerprint decision.
package engine

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/chendingplano/deepdoc/server/syncdriver/client"
	"github.com/chendingplano/deepdoc/server/syncdriver/localfs"
	"github.com/chendingplano/deepdoc/server/syncdriver/state"
)

// Logger is the part of the shared JimoLogger the engine uses.
type Logger interface {
	Debug(message string, args ...any)
	Info(message string, args ...any)
	Warn(message string, args ...any)
	Error(message string, args ...any)
}

// ErrRevoked means the server no longer accepts this device's key: it was removed or signed out.
var ErrRevoked = errors.New("this computer was removed from SemOS; sign in again (MID-20261207-32)")

// Options configure an engine.
type Options struct {
	API        client.API
	DB         *state.DB
	Folder     string // the SemOS folder, absolute
	DeviceName string // used in conflict copy names
	TrashDir   string // the driver's own trash, for files the system trash cannot take
	Log        Logger
	Now        func() time.Time
	// Trash moves a path to the computer's trash (default localfs.Trash). Tests replace it so
	// nothing reaches the real trash.
	Trash func(path, fallbackDir string) (string, error)
	// Watch starts a file watcher on the folder. Tests leave it off and call NoteLocal.
	Watch bool
}

// Transfer is a file being sent or fetched.
type Transfer struct {
	Path  string `json:"path"`
	Kind  string `json:"kind"` // send or fetch
	Done  int64  `json:"done"`
	Total int64  `json:"total"`
}

// Status is what the activity window and `semos-sync status` show.
type Status struct {
	State     string     `json:"state"` // starting, synced, syncing, paused, offline, error, signed-out
	Detail    string     `json:"detail,omitempty"`
	LastSync  time.Time  `json:"last_sync"`
	Waiting   int        `json:"waiting"`
	Failing   int        `json:"failing"`
	Transfers []Transfer `json:"transfers"`
	Folder    string     `json:"folder"`
}

// Engine syncs one SemOS folder.
type Engine struct {
	o        Options
	settings client.Settings
	roots    []Root
	shared   []client.SharedFolder
	others   map[state.Key]client.Lock // locks held by other users, on synced files
	mine     map[state.Key]client.Lock

	gone    map[state.Key]goneItem // local paths found missing, waiting one stable wait for a rename partner
	refused map[state.Key]string    // local fingerprints already refused, so a notice is shown once
	made    map[state.Key]bool      // folders known to exist on the server in this run

	needCursor bool // the server said the cursor is too old: take the next full listing's

	mu        sync.Mutex
	status    Status
	paused    bool
	transfers map[string]*Transfer

	wake      chan struct{}
	wantFull  chan struct{}
	wantPull  chan struct{}
	wantLocks chan struct{}
	wantRoots chan struct{}
	revoked   chan struct{}
	events    chan client.Event // from the stream goroutine, handled by the main loop
}

// New makes an engine.
func New(o Options) *Engine {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Trash == nil {
		o.Trash = localfs.Trash
	}
	if o.TrashDir == "" {
		o.TrashDir = filepath.Join(filepath.Dir(o.Folder), ".semos-sync-trash")
	}
	e := &Engine{o: o, others: map[state.Key]client.Lock{}, mine: map[state.Key]client.Lock{},
		gone: map[state.Key]goneItem{}, refused: map[state.Key]string{}, made: map[state.Key]bool{},
		transfers: map[string]*Transfer{},
		wake:      make(chan struct{}, 1), wantFull: make(chan struct{}, 1), wantPull: make(chan struct{}, 1),
		wantLocks: make(chan struct{}, 1), wantRoots: make(chan struct{}, 1), revoked: make(chan struct{}, 1), events: make(chan client.Event, 64)}
	e.settings = defaultSettings()
	e.status = Status{State: "starting", Folder: o.Folder, Transfers: []Transfer{}}
	return e
}

func defaultSettings() client.Settings {
	return client.Settings{StableSeconds: 5, FullScanMinutes: 10, LockDefaultMinutes: 60, LockMaxHours: 24,
		LockWarningMinutes: 5, NameMaxChars: 80, PathMaxChars: 200}
}

func signal(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func (e *Engine) now() time.Time { return e.o.Now() }

func (e *Engine) stable() time.Duration {
	return time.Duration(max(e.settings.StableSeconds, 1)) * time.Second
}

// Pause stops syncing in both directions; local changes are still noted.
func (e *Engine) Pause() {
	e.mu.Lock()
	e.paused = true
	e.status.State = "paused"
	e.mu.Unlock()
	e.o.Log.Info("sync paused", "loc", "MID-20261207-43")
}

// Resume syncs again, starting with a full comparison.
func (e *Engine) Resume() {
	e.mu.Lock()
	e.paused = false
	e.mu.Unlock()
	e.o.Log.Info("sync resumed", "loc", "MID-20261207-51")
	signal(e.wantFull)
}

// Paused reports whether syncing is paused.
func (e *Engine) Paused() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.paused
}

// Status returns a copy of the current status.
func (e *Engine) Status() Status {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.status
	if e.paused {
		s.State = "paused"
	}
	s.Transfers = []Transfer{}
	for _, t := range e.transfers {
		s.Transfers = append(s.Transfers, *t)
	}
	return s
}

func (e *Engine) setState(state, detail string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.status.State, e.status.Detail = state, detail
	if state == "synced" {
		e.status.LastSync = e.now()
	}
}

func (e *Engine) setTransfer(path, kind string, done, total int64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if done < 0 {
		delete(e.transfers, path)
		return
	}
	e.transfers[path] = &Transfer{Path: path, Kind: kind, Done: done, Total: total}
}

// RequestFullScan asks for a full comparison soon.
func (e *Engine) RequestFullScan() { signal(e.wantFull) }

// RefreshFolders asks the engine to read the shared folders and their sync choices again.
func (e *Engine) RefreshFolders() { signal(e.wantRoots) }

// RefreshLocks asks the engine to read the locks again.
func (e *Engine) RefreshLocks() { signal(e.wantLocks) }

// Settings returns the server settings in use. Only the main loop changes them.
func (e *Engine) Settings() client.Settings {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.settings
}

// NoteLocal marks a path (relative to the SemOS folder, slash-separated) as changed on disk.
func (e *Engine) NoteLocal(ctx context.Context, rel string) {
	key, _, ok := e.keyFor(rel)
	if !ok {
		return
	}
	if err := e.o.DB.PostponeDirty(ctx, key, e.now().Add(settle)); err != nil {
		e.o.Log.Error("changed path not noted", "path", rel, "error", err, "loc", "MID-20261207-19")
		return
	}
	signal(e.wake)
}

// isNetwork reports whether an error means the server could not be reached.
func isNetwork(err error) bool {
	if err == nil || client.StatusOf(err) != 0 {
		return false
	}
	if errors.Is(err, context.Canceled) {
		return false
	}
	var ne net.Error
	var oe *net.OpError
	return errors.As(err, &ne) || errors.As(err, &oe) || errors.Is(err, os.ErrDeadlineExceeded) || errors.Is(err, errOffline)
}

var errOffline = errors.New("the server cannot be reached (MID-20261207-38)")

// Prepare reads the settings, the shared folders and the locks, and makes the two top folders.
// Run calls it; tests call it before driving the engine step by step.
func (e *Engine) Prepare(ctx context.Context) error {
	st, err := e.o.API.Settings(ctx)
	if err != nil {
		return err
	}
	e.applySettings(*st)
	// cloud_files/ is made by the first full comparison, and only when nothing was synced yet: a
	// missing folder with records must never read as "everything was deleted".
	if err := os.MkdirAll(filepath.Join(e.o.Folder, "shared_files"), 0o755); err != nil {
		return err
	}
	if err := e.refreshRoots(ctx); err != nil {
		return err
	}
	return e.refreshLocks(ctx)
}

func (e *Engine) applySettings(st client.Settings) {
	def := defaultSettings()
	if st.StableSeconds <= 0 {
		st.StableSeconds = def.StableSeconds
	}
	if st.FullScanMinutes <= 0 {
		st.FullScanMinutes = def.FullScanMinutes
	}
	if st.NameMaxChars <= 0 {
		st.NameMaxChars = def.NameMaxChars
	}
	if st.PathMaxChars <= 0 {
		st.PathMaxChars = def.PathMaxChars
	}
	e.mu.Lock()
	e.settings = st
	e.mu.Unlock()
}

// SyncOnce brings everything up to date once: a full comparison, the waiting paths and the
// change feed. Tests use it; Run does the same over time.
func (e *Engine) SyncOnce(ctx context.Context) error {
	if err := e.FullCompare(ctx); err != nil {
		return err
	}
	if err := e.ProcessDirty(ctx, true); err != nil {
		return err
	}
	return e.PullChanges(ctx)
}

// Run syncs until ctx ends or the device is revoked.
func (e *Engine) Run(ctx context.Context) error {
	for {
		err := e.Prepare(ctx)
		if err == nil {
			break
		}
		if client.StatusOf(err) == 401 {
			e.setState("signed-out", ErrRevoked.Error())
			return ErrRevoked
		}
		e.setState("offline", err.Error())
		e.o.Log.Warn("server not reached at start; trying again", "error", err, "loc", "MID-20261207-02")
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(15 * time.Second):
		}
	}
	var watchPaths <-chan string
	var watchRescan <-chan struct{}
	var watchErrs <-chan error
	if e.o.Watch {
		w, err := localfs.Watch(e.o.Folder)
		if err != nil {
			return err
		}
		defer w.Close()
		watchPaths, watchRescan, watchErrs = w.Paths, w.Rescan, w.Errors
	}
	streamCtx, stopStream := context.WithCancel(ctx)
	defer stopStream()
	go e.stream(streamCtx)

	signal(e.wantFull)
	fullEvery := time.NewTicker(time.Duration(e.settings.FullScanMinutes) * time.Minute)
	defer fullEvery.Stop()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	pruneEvery := time.NewTicker(6 * time.Hour)
	defer pruneEvery.Stop()

	for {
		var err error
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-e.revoked:
			e.setState("signed-out", ErrRevoked.Error())
			return ErrRevoked
		case p := <-watchPaths:
			e.NoteLocal(ctx, p)
		case <-watchRescan:
			signal(e.wantFull)
		case werr := <-watchErrs:
			e.o.Log.Warn("a folder could not be watched; changes there are found by the full comparison", "error", werr, "loc", "MID-20261207-45")
		case <-fullEvery.C:
			signal(e.wantFull)
		case <-pruneEvery.C:
			if perr := e.o.DB.Prune(ctx, 30*24*time.Hour); perr != nil {
				e.o.Log.Warn("old activity not pruned", "error", perr, "loc", "MID-20261207-50")
			}
		case <-e.wantRoots:
			if !e.Paused() {
				err = e.syncRootsChange(ctx)
			}
		case <-e.wantLocks:
			if !e.Paused() {
				err = e.refreshLocks(ctx)
			}
		case <-e.wantFull:
			if !e.Paused() {
				e.setState("syncing", "")
				if err = e.refreshRoots(ctx); err == nil {
					err = e.FullCompare(ctx)
				}
			}
		case <-e.wantPull:
			if !e.Paused() {
				err = e.PullChanges(ctx)
			}
		case ev := <-e.events:
			e.handleEvent(ctx, ev)
		case <-e.wake:
		case <-tick.C:
		}
		if err == nil && !e.Paused() {
			err = e.ProcessDirty(ctx, false)
		}
		e.afterStep(ctx, err)
		if errors.Is(err, ErrRevoked) || client.StatusOf(err) == 401 {
			e.setState("signed-out", ErrRevoked.Error())
			return ErrRevoked
		}
	}
}

// afterStep sets the status from the step's result.
func (e *Engine) afterStep(ctx context.Context, err error) {
	total, failing, _ := e.o.DB.DirtyCount(ctx)
	e.mu.Lock()
	e.status.Waiting, e.status.Failing = total, failing
	busy := len(e.transfers) > 0
	e.mu.Unlock()
	switch {
	case e.Paused():
		e.setState("paused", "")
	case isNetwork(err):
		e.setState("offline", err.Error())
	case err != nil && !errors.Is(err, context.Canceled):
		e.o.Log.Error("sync step failed", "error", err, "loc", "MID-20261207-00")
		e.setState("error", err.Error())
	case total > 0 || busy:
		e.setState("syncing", "")
	default:
		if st := e.Status(); st.State != "synced" || st.Detail != "" {
			e.setState("synced", "")
		} else {
			e.mu.Lock()
			e.status.LastSync = e.now()
			e.mu.Unlock()
		}
	}
}

// stream keeps the event stream open and turns its events into requests for the main loop.
func (e *Engine) stream(ctx context.Context) {
	backoff := time.Second
	for ctx.Err() == nil {
		cursor, _ := e.o.DB.Cursor(ctx)
		opened := time.Now()
		err := e.o.API.Events(ctx, cursor, func(ev client.Event) {
			backoff = time.Second
			switch ev.Kind {
			case "change":
				signal(e.wantPull)
			case "resync":
				signal(e.wantRoots)
				signal(e.wantFull)
			case "revoked":
				signal(e.revoked)
			case "lock", "settings":
				select {
				case e.events <- ev:
				case <-ctx.Done():
				}
			}
		})
		if ctx.Err() != nil {
			return
		}
		if client.StatusOf(err) == 401 {
			signal(e.revoked)
			return
		}
		e.o.Log.Info("event stream ended; reconnecting", "error", err, "after", time.Since(opened).String(), "loc", "MID-20261207-45")
		if time.Since(opened) < 30*time.Second {
			// A stream that broke at once means the server is down: mark offline and back off.
			e.setState("offline", errOffline.Error())
		}
		wait := backoff + time.Duration(rand.Int64N(int64(backoff/2)+1))
		backoff = min(backoff*2, 60*time.Second)
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		// After a reconnect, compare everything once: changes may have been missed while offline.
		signal(e.wantFull)
	}
}

// handleEvent handles a lock or settings event in the main loop.
func (e *Engine) handleEvent(ctx context.Context, ev client.Event) {
	switch ev.Kind {
	case "lock":
		var le client.LockEvent
		if json.Unmarshal(ev.Data, &le) == nil {
			e.lockNotice(ctx, le)
		}
		signal(e.wantLocks)
	case "settings":
		var st client.Settings
		if json.Unmarshal(ev.Data, &st) == nil {
			e.applySettings(st)
		}
	}
}

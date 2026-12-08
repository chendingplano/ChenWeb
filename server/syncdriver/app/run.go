package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"time"

	"github.com/chendingplano/deepdoc/server/syncdriver/client"
	"github.com/chendingplano/deepdoc/server/syncdriver/engine"
	"github.com/chendingplano/deepdoc/server/syncdriver/state"
	"github.com/chendingplano/deepdoc/server/syncdriver/ui"
	"github.com/chendingplano/deepdoc/server/syncdriver/update"
)

// Runtime is the running driver: the engine, the local page and the updater. It implements
// ui.Backend for the page, the icon and the terminal commands.
type Runtime struct {
	Dir  string
	Lang string
	Log  engine.Logger
	DB   *state.DB

	mu        sync.Mutex
	cfg       Config
	keyStore  string
	api       *client.Client
	eng       *engine.Engine
	stopEng   context.CancelFunc
	engDone   chan struct{}
	signedOut bool
	restart   bool
	parent    context.Context

	quitOnce sync.Once
	quit     chan struct{}
}

// Run is `semos-sync run`: it syncs until Quit, an interrupt, or an update that needs a restart.
func Run(ctx context.Context, dir string, noTray bool, t *Term) error {
	inst, holder, err := acquire(dir)
	if err != nil {
		return err
	}
	if inst == nil {
		return UserError{t.T("err_already_running", "pid", holder)}
	}
	defer inst.release()
	log := SetupLogging(dir)
	exe, _ := os.Executable()
	guard := update.StartGuard{Dir: dir, Exe: exe, Version: Version}
	if err := guard.Begin(); errors.Is(err, update.ErrRolledBack) {
		cfg, _ := LoadConfig(dir)
		cfg.SkipVersion = Version
		_ = SaveConfig(dir, cfg)
		log.Error("update rolled back after repeated quick exits", "version", Version, "loc", "MID-20261207-63")
		if db, derr := state.Open(filepath.Join(dir, "state.db")); derr == nil {
			_ = db.AddNotice(ctx, "error", noticeJSON("update_failed", "version", Version), "")
			db.Close()
		}
		inst.release()
		return startAgain(exe)
	}
	confirm := time.AfterFunc(2*time.Minute, guard.Confirm)
	defer confirm.Stop()

	cfg, err := LoadConfig(dir)
	if err != nil {
		return err
	}
	if cfg.Server == "" || cfg.Folder == "" {
		return UserError{t.T("err_not_signed_in")}
	}
	db, err := state.Open(filepath.Join(dir, "state.db"))
	if err != nil {
		return err
	}
	defer db.Close()
	ctx, stopSignals := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stopSignals()
	rt := &Runtime{Dir: dir, Lang: t.Lang, Log: log, DB: db, cfg: cfg, quit: make(chan struct{}), parent: ctx}

	srv := &ui.Server{B: rt, Lang: t.Lang, Token: ui.NewToken()}
	old, _ := loadLocal(dir)
	if err := srv.Start(old.Port); err != nil {
		return err
	}
	defer srv.Close()
	if err := saveLocal(dir, local{Port: srv.Port, Token: srv.Token, PID: os.Getpid()}); err != nil {
		return err
	}
	defer os.Remove(localFile(dir))
	log.Info("sync program started", "version", Version, "folder", cfg.Folder, "page_port", srv.Port, "loc", "MID-20261207-00")

	rt.startEngine()
	go rt.updateLoop(ctx)

	if !noTray && ui.TrayAvailable() {
		go func() {
			select {
			case <-ctx.Done():
			case <-rt.quit:
			}
			ui.StopTray()
		}()
		ui.RunTray(ui.TrayHooks{Lang: t.Lang, Status: rt.Status, OpenWindow: func() { OpenWindow(srv.URL(), t.Lang) },
			OpenFolder: func() { _ = rt.OpenFolder() }, Pause: rt.Pause, Resume: rt.Resume, Quit: rt.Quit})
	} else {
		select {
		case <-ctx.Done():
		case <-rt.quit:
		}
	}
	rt.stopEngine()
	log.Info("sync program stopped", "loc", "MID-20261207-22")
	if rt.restart {
		srv.Close()
		os.Remove(localFile(dir))
		db.Close()
		inst.release()
		return startAgain(exe)
	}
	return nil
}

// startAgain starts the (new) binary. Under the service manager the driver just exits and is
// started again by it.
func startAgain(exe string) error {
	if os.Getenv("SEMOS_SYNC_SERVICE") == "1" {
		return nil
	}
	cmd := exec.Command(exe, os.Args[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Start()
}

// OpenWindow shows the activity window as its own process (the icon and a web view cannot share
// the main thread on macOS), or the default browser when that cannot start. The page address
// carries the session token, so it goes through the environment, not the command line.
func OpenWindow(pageURL, lang string) {
	exe, err := os.Executable()
	if err == nil {
		cmd := exec.Command(exe, "window")
		cmd.Env = append(os.Environ(), "SEMOS_SYNC_WINDOW_URL="+pageURL, "SEMOS_SYNC_LANG="+lang)
		if cmd.Start() == nil {
			go func() { _ = cmd.Wait() }()
			return
		}
	}
	_ = ui.OpenBrowser(pageURL)
}

func noticeJSON(code string, params ...string) string {
	m := map[string]string{}
	for i := 0; i+1 < len(params); i += 2 {
		m[params[i]] = params[i+1]
	}
	b, _ := json.Marshal(map[string]any{"code": code, "params": m})
	return string(b)
}

// startEngine starts syncing with the stored key, or marks the driver signed out.
func (rt *Runtime) startEngine() {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	key, where, err := KeyStore{Dir: rt.Dir, Account: rt.cfg.Server}.Load()
	if err != nil || key == "" {
		rt.signedOut, rt.eng, rt.api = true, nil, nil
		if err != nil {
			rt.Log.Error("device key not readable", "error", err, "loc", "MID-20261207-77")
		}
		return
	}
	rt.signedOut, rt.keyStore = false, where
	rt.api = &client.Client{BaseURL: rt.cfg.Server, Key: key, UserAgent: userAgent()}
	eng := engine.New(engine.Options{API: rt.api, DB: rt.DB, Folder: rt.cfg.Folder, DeviceName: rt.cfg.DeviceName,
		TrashDir: filepath.Join(rt.Dir, "trash"), Log: rt.Log, Watch: true})
	ctx, cancel := context.WithCancel(rt.parent)
	done := make(chan struct{})
	rt.eng, rt.stopEng, rt.engDone = eng, cancel, done
	go func() {
		defer close(done)
		err := eng.Run(ctx)
		switch {
		case errors.Is(err, engine.ErrRevoked):
			rt.revoked()
		case err != nil && ctx.Err() == nil:
			rt.Log.Error("syncing stopped", "error", err, "loc", "MID-20261207-95")
		}
	}()
}

// stopEngine stops syncing and waits for the engine to finish its step.
func (rt *Runtime) stopEngine() {
	rt.mu.Lock()
	cancel, done := rt.stopEng, rt.engDone
	rt.stopEng = nil
	rt.mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
}

// revoked handles a key the server no longer accepts: the key is deleted, files stay.
func (rt *Runtime) revoked() {
	rt.Log.Warn("device removed on the server; key deleted, files kept", "loc", "MID-20261207-14")
	_ = KeyStore{Dir: rt.Dir, Account: rt.cfg.Server}.Delete()
	_ = rt.DB.AddNotice(context.Background(), "error", noticeJSON("revoked"), "")
	rt.mu.Lock()
	rt.signedOut = true
	rt.mu.Unlock()
}

func (rt *Runtime) engine() *engine.Engine {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.signedOut {
		return nil
	}
	return rt.eng
}

func (rt *Runtime) client() (*client.Client, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.signedOut || rt.api == nil {
		return nil, ui.UsageError{Msg: ui.T(rt.Lang, "err_not_signed_in")}
	}
	return rt.api, nil
}

// Status implements ui.Backend.
func (rt *Runtime) Status() ui.StatusView {
	rt.mu.Lock()
	cfg, signedOut, where, eng := rt.cfg, rt.signedOut, rt.keyStore, rt.eng
	rt.mu.Unlock()
	v := ui.StatusView{Version: Version, Server: cfg.Server, KeyStore: where, Updates: cfg.UpdatesOn(), SignedOut: signedOut}
	if where == StoreFile {
		v.KeyFile = KeyStore{Dir: rt.Dir}.file()
	}
	if eng != nil && !signedOut {
		v.Status = eng.Status()
	} else {
		v.Status = engine.Status{State: "signed-out", Folder: cfg.Folder, Transfers: []engine.Transfer{}}
	}
	return v
}

func (rt *Runtime) Activity(ctx context.Context, after int64, limit int) ([]state.Activity, error) {
	return rt.DB.Activity(ctx, after, limit)
}

func (rt *Runtime) Notices(ctx context.Context, limit int) ([]state.Notice, error) {
	return rt.DB.Notices(ctx, limit)
}

func (rt *Runtime) History(ctx context.Context, before int64, limit int) (*client.HistoryPage, error) {
	c, err := rt.client()
	if err != nil {
		return nil, err
	}
	return c.MyHistory(ctx, before, limit)
}

func (rt *Runtime) Folders() []client.SharedFolder {
	if e := rt.engine(); e != nil {
		return e.SharedFolders()
	}
	return nil
}

func (rt *Runtime) SetFolder(ctx context.Context, root int64, path string, on bool) error {
	c, err := rt.client()
	if err != nil {
		return err
	}
	if _, err := c.SetSharedFolder(ctx, root, path, on); err != nil {
		return err
	}
	rt.Log.Info("shared folder choice changed", "root", root, "path", path, "sync", on, "loc", "MID-20261207-88")
	if e := rt.engine(); e != nil {
		e.RefreshFolders()
	}
	return nil
}

func (rt *Runtime) Locks() []ui.LockView {
	e := rt.engine()
	if e == nil {
		return nil
	}
	var out []ui.LockView
	for _, l := range e.Locks() {
		rel, ok := e.LocalPath(client.Loc{Space: l.Space, Root: l.Root, Path: l.Path})
		if ok {
			out = append(out, ui.LockView{Lock: l, Local: rel})
		}
	}
	return out
}

func (rt *Runtime) locate(local string) (client.Loc, *engine.Engine, error) {
	e := rt.engine()
	if e == nil {
		return client.Loc{}, nil, ui.UsageError{Msg: ui.T(rt.Lang, "err_not_signed_in")}
	}
	loc, ok := e.Locate(local)
	if !ok {
		return loc, nil, ui.UsageError{Msg: ui.T(rt.Lang, "err_not_synced_path", "path", local)}
	}
	return loc, e, nil
}

func (rt *Runtime) Lock(ctx context.Context, local string, minutes int, extend bool) (*client.Lock, error) {
	loc, e, err := rt.locate(local)
	if err != nil {
		return nil, err
	}
	c, err := rt.client()
	if err != nil {
		return nil, err
	}
	if minutes <= 0 {
		minutes = max(e.Settings().LockDefaultMinutes, 1)
	}
	var l *client.Lock
	if extend {
		l, err = c.ExtendLock(ctx, loc, minutes)
	} else {
		l, err = c.Lock(ctx, loc, minutes)
	}
	if err != nil {
		return nil, err
	}
	rt.Log.Info("lock set", "path", local, "minutes", minutes, "extend", extend, "loc", "MID-20261207-43")
	e.RefreshLocks()
	return l, nil
}

func (rt *Runtime) Unlock(ctx context.Context, local string) error {
	loc, e, err := rt.locate(local)
	if err != nil {
		return err
	}
	c, err := rt.client()
	if err != nil {
		return err
	}
	if err := c.Unlock(ctx, loc); err != nil {
		return err
	}
	rt.Log.Info("lock removed", "path", local, "loc", "MID-20261207-60")
	e.RefreshLocks()
	return nil
}

func (rt *Runtime) Pause() {
	if e := rt.engine(); e != nil {
		e.Pause()
	}
}

func (rt *Runtime) Resume() {
	if e := rt.engine(); e != nil {
		e.Resume()
	}
}

func (rt *Runtime) OpenFolder() error {
	rt.mu.Lock()
	folder := rt.cfg.Folder
	rt.mu.Unlock()
	return ui.OpenPath(folder)
}

// SignOut removes this device on the server, deletes the key and keeps the files.
func (rt *Runtime) SignOut(ctx context.Context) error {
	c, err := rt.client()
	if err != nil {
		return err
	}
	if err := c.RemoveSelf(ctx); err != nil && client.StatusOf(err) != 401 {
		return err
	}
	rt.stopEngine()
	if err := (KeyStore{Dir: rt.Dir, Account: rt.cfg.Server}).Delete(); err != nil {
		return err
	}
	rt.mu.Lock()
	rt.signedOut = true
	rt.mu.Unlock()
	rt.Log.Info("signed out; files kept", "loc", "MID-20261207-00")
	return nil
}

func (rt *Runtime) Quit() { rt.quitOnce.Do(func() { close(rt.quit) }) }

// Update checks for a newer version and, when asked, installs it and restarts.
func (rt *Runtime) Update(ctx context.Context, install bool) (ui.UpdateView, error) {
	v := ui.UpdateView{Current: Version}
	u, err := rt.updater()
	if err != nil {
		return v, err
	}
	f, err := u.Check(ctx)
	if err != nil || f == nil {
		return v, rt.logRefusal(err)
	}
	v.Available = f.File.Version
	if !install {
		return v, nil
	}
	if err := u.Install(ctx, f); err != nil {
		return v, rt.logRefusal(err)
	}
	v.Installed = true
	rt.mu.Lock()
	rt.restart = true
	rt.mu.Unlock()
	go func() { time.Sleep(500 * time.Millisecond); rt.Quit() }()
	return v, nil
}

// logRefusal logs an update the checks refused (bad signature or fingerprint), whether the hourly
// check or the update command asked, and returns err unchanged.
func (rt *Runtime) logRefusal(err error) error {
	var ref update.Refusal
	if errors.As(err, &ref) {
		rt.Log.Warn("update refused", "error", err, "loc", "MID-20261208-37")
	}
	return err
}

func (rt *Runtime) updater() (*update.Updater, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return nil, err
	}
	rt.mu.Lock()
	cfg := rt.cfg
	rt.mu.Unlock()
	return &update.Updater{Source: &client.Client{BaseURL: cfg.Server, UserAgent: userAgent()}, Current: Version, GOOS: runtime.GOOS, GOARCH: runtime.GOARCH,
		Exe: exe, Server: cfg.Server, BuiltIn: ServerURL, AllowHTTP: AllowHTTPUpdates == "1", Skip: cfg.SkipVersion, Log: rt.Log,
		Busy: func() bool { return len(rt.Status().Transfers) > 0 }}, nil
}

// updateLoop checks for updates at start and every hour while automatic updates are on.
func (rt *Runtime) updateLoop(ctx context.Context) {
	t := time.NewTimer(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-rt.quit:
			return
		case <-t.C:
		}
		t.Reset(time.Hour)
		rt.mu.Lock()
		on := rt.cfg.UpdatesOn()
		rt.mu.Unlock()
		if !on {
			continue
		}
		v, err := rt.Update(ctx, true)
		var ref update.Refusal
		switch {
		case errors.As(err, &ref):
			_ = rt.DB.AddNotice(ctx, "warn", noticeJSON("update_refused", "message", ref.Msg), "")
		case err != nil:
			rt.Log.Info("update check failed; trying again in an hour", "error", err, "loc", "MID-20261207-74")
		case v.Installed:
			return
		}
	}
}

func (rt *Runtime) SetUpdates(on bool) error {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.cfg.Updates = map[bool]string{true: "on", false: "off"}[on]
	rt.Log.Info("automatic updates changed", "on", on, "loc", "MID-20261207-85")
	return SaveConfig(rt.Dir, rt.cfg)
}

// MoveFolder moves the SemOS folder: syncing stops, the folder moves in one step, syncing starts
// again from the new place. The record stays valid because only the folder's place changed.
func (rt *Runtime) MoveFolder(ctx context.Context, to string) error {
	to, err := filepath.Abs(expandHome(to))
	if err != nil {
		return ui.UsageError{Msg: err.Error()}
	}
	if _, err := os.Lstat(to); err == nil {
		return ui.UsageError{Msg: "the new place already exists; choose a folder name that is not taken (MID-20261207-97)"}
	}
	rt.stopEngine()
	rt.mu.Lock()
	from := rt.cfg.Folder
	rt.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err == nil {
		err = os.Rename(from, to)
	}
	if err != nil {
		rt.startEngine()
		return ui.UsageError{Msg: "the folder could not be moved there (another disk needs a copy, which the program does not make): " + err.Error() + " (MID-20261207-08)"}
	}
	rt.mu.Lock()
	rt.cfg.Folder = to
	err = SaveConfig(rt.Dir, rt.cfg)
	rt.mu.Unlock()
	rt.Log.Info("SemOS folder moved", "from", from, "to", to, "loc", "MID-20261207-14")
	rt.startEngine()
	return err
}

// Reload reads the config and key again (after `login`) and restarts syncing.
func (rt *Runtime) Reload(ctx context.Context) error {
	rt.stopEngine()
	cfg, err := LoadConfig(rt.Dir)
	if err != nil {
		return err
	}
	rt.mu.Lock()
	rt.cfg = cfg
	rt.mu.Unlock()
	rt.startEngine()
	rt.Log.Info("config reloaded", "loc", "MID-20261207-30")
	return nil
}

var _ ui.Backend = (*Runtime)(nil)

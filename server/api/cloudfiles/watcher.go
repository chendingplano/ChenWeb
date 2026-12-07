package cloudfiles

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/fsnotify/fsnotify"
)

// The root watcher (openspec cloud-file-sync-service, design decision 4). It finds changes made
// directly on disk in user and shared roots, by Chat assistants or anything else, and records them
// through the recorder like any other write. fsnotify is not recursive, so every folder is watched
// on its own and new folders are added as they appear. A changed path is recorded once its size
// and modified time have stayed the same for stable_seconds. A reconcile scan at start and every
// server_scan_minutes compares disk with the index; it catches what the watch missed: changes made
// while the server was down, folders that could not be watched, and event overflows.

// Watcher watches the synced file roots of a Service.
type Watcher struct {
	s      *Service
	logger ApiTypes.JimoLogger
	// Stable, Tick and Scan override stable_seconds, the check interval of waiting paths and
	// server_scan_minutes; zero takes the setting (Tick: one second). Tests set them.
	Stable time.Duration
	Tick   time.Duration
	Scan   time.Duration

	fsw     *fsnotify.Watcher
	roots   map[int64]Root
	pending map[string]*pendingPath
	gone    map[string]*goneItem // indexed items gone from disk, waiting to be paired with a new one
	// scanned is closed after the first reconcile scan; tests wait on it.
	scanned chan struct{}
}

// pendingPath is a path that changed and waits for the stable wait to pass.
type pendingPath struct {
	root   Root
	exists bool
	isDir  bool
	size   int64
	mtime  time.Time
	since  time.Time // when the path was last seen changing
}

// NewWatcher makes a watcher for the service's user and shared roots.
func (s *Service) NewWatcher(logger ApiTypes.JimoLogger) *Watcher {
	return &Watcher{s: s, logger: logger, roots: map[int64]Root{}, pending: map[string]*pendingPath{}, gone: map[string]*goneItem{}, scanned: make(chan struct{})}
}

// RunWatcher watches the roots until ctx ends. It does nothing while the sync service is off.
func (s *Service) RunWatcher(ctx context.Context, logger ApiTypes.JimoLogger) {
	s.NewWatcher(logger).Run(ctx)
}

func (w *Watcher) stable() time.Duration {
	if w.Stable > 0 {
		return w.Stable
	}
	return time.Duration(w.s.Settings().Files.StableSeconds) * time.Second
}

func (w *Watcher) tick() time.Duration {
	if w.Tick > 0 {
		return w.Tick
	}
	return time.Second
}

func (w *Watcher) scanEvery() time.Duration {
	if w.Scan > 0 {
		return w.Scan
	}
	return time.Duration(w.s.Settings().Files.ServerScanMinutes) * time.Minute
}

// Run watches until ctx ends. Events, the stable-wait checks and the scans all run on this one
// goroutine, so the watcher's state needs no locking.
func (w *Watcher) Run(ctx context.Context) {
	if w.s.SyncData == nil || w.s.ready() != nil {
		return
	}
	fsw, err := fsnotify.NewWatcher()
	if err != nil {
		w.logger.Error("file root watcher could not start; only the reconcile scan will find disk changes", "error", err, "loc", "MID-20261207-92")
		return
	}
	defer fsw.Close()
	w.fsw = fsw
	// Watches go in before the scan, so a change made during the scan is not missed.
	w.refreshRoots(ctx)
	w.reconcile(ctx)
	close(w.scanned)
	w.logger.Info("file root watcher started", "roots", len(w.roots))

	// A root added or changed on the File roots page is watched at once, not at the next scan.
	var notices <-chan Notice
	if w.s.Hub != nil {
		ch, stop := w.s.Hub.Subscribe()
		defer stop()
		notices = ch
	}
	tick := time.NewTicker(w.tick())
	defer tick.Stop()
	scan := time.NewTicker(w.scanEvery())
	defer scan.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case n := <-notices:
			if n.Kind == NoticeResync && n.RootID != 0 && n.UserID == "" {
				for _, r := range w.refreshRoots(ctx) {
					w.reconcileRoot(ctx, r)
				}
			}
		case ev, ok := <-fsw.Events:
			if !ok {
				return
			}
			w.note(ev)
		case err, ok := <-fsw.Errors:
			if !ok {
				return
			}
			if errors.Is(err, fsnotify.ErrEventOverflow) {
				w.logger.Error("file root watcher missed events; scanning the roots", "error", err, "loc", "MID-20261207-34")
				w.reconcile(ctx)
			} else {
				w.logger.Error("file root watcher reported an error", "error", err, "loc", "MID-20261207-37")
			}
		case <-tick.C:
			w.settle(ctx, time.Now())
		case <-scan.C:
			w.refreshRoots(ctx)
			w.reconcile(ctx)
		}
	}
}

// refreshRoots watches roots that are new and forgets roots that were removed or are no longer
// synced. It returns the roots it started watching, new ones and those whose folder changed.
func (w *Watcher) refreshRoots(ctx context.Context) []Root {
	roots, err := w.s.Store.ListRoots(ctx)
	if err != nil {
		w.logger.Error("file roots could not be listed for the watcher", "error", err, "loc", "MID-20261207-53")
		return nil
	}
	var added []Root
	seen := map[int64]bool{}
	for _, r := range roots {
		if !w.s.syncs(r) {
			continue
		}
		seen[r.ID] = true
		if old, ok := w.roots[r.ID]; ok && old.Folder == r.Folder {
			continue
		} else if ok {
			w.unwatch(old)
		}
		w.roots[r.ID] = r
		w.watchTree(r, r.Folder)
		added = append(added, r)
	}
	for id, r := range w.roots {
		if !seen[id] {
			w.unwatch(r)
			delete(w.roots, id)
		}
	}
	return added
}

// unwatch removes the watches of a root's folders.
func (w *Watcher) unwatch(r Root) {
	if w.fsw == nil {
		return
	}
	for _, p := range w.fsw.WatchList() {
		if p == r.Folder || strings.HasPrefix(p, r.Folder+string(filepath.Separator)) {
			_ = w.fsw.Remove(p)
		}
	}
	for p, pp := range w.pending {
		if pp.root.ID == r.ID {
			delete(w.pending, p)
		}
	}
}

// watchTree watches a folder and every folder below it, skipping ignored names and links. A
// folder that cannot be watched (for example at the inotify limit) is logged once per call; the
// reconcile scan still covers it.
func (w *Watcher) watchTree(r Root, dir string) {
	if w.fsw == nil {
		return // scanning only
	}
	patterns := w.s.Settings().Files.Ignore
	failed, firstErr := 0, error(nil)
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil
		}
		if p != r.Folder && ignoredName(d.Name(), patterns) {
			return filepath.SkipDir
		}
		if aerr := w.fsw.Add(p); aerr != nil {
			failed++
			if firstErr == nil {
				firstErr = aerr
			}
		}
		return nil
	})
	if failed > 0 {
		w.logger.Error("folders could not be watched; the reconcile scan covers them", "root", r.ID, "folder", dir, "count", failed, "error", firstErr, "loc", "MID-20261207-23")
	}
}

// locate finds the root and the root path of a path on disk; ok is false outside the roots, at a
// root's own folder and for ignored paths.
func (w *Watcher) locate(disk string) (Root, string, bool) {
	for _, r := range w.roots {
		rel, err := filepath.Rel(r.Folder, disk)
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		rp := filepath.ToSlash(rel)
		if w.s.ignoredPath(rp) {
			return Root{}, "", false
		}
		return r, rp, true
	}
	return Root{}, "", false
}

// note puts a changed path on the waiting list. A new folder is watched at once, so that files
// made in it right away are not missed.
func (w *Watcher) note(ev fsnotify.Event) {
	if ev.Op == fsnotify.Chmod {
		return
	}
	r, _, ok := w.locate(ev.Name)
	if !ok {
		return
	}
	pp := statPending(r, ev.Name, time.Now())
	if ev.Has(fsnotify.Create) && pp.isDir {
		w.watchTree(r, ev.Name)
	}
	w.pending[ev.Name] = pp
}

func statPending(r Root, disk string, now time.Time) *pendingPath {
	pp := &pendingPath{root: r, since: now}
	if info, err := os.Lstat(disk); err == nil && info.Mode()&os.ModeSymlink == 0 {
		pp.exists, pp.isDir, pp.size, pp.mtime = true, info.IsDir(), info.Size(), info.ModTime()
	}
	return pp
}

// settle records every waiting path whose size and modified time have not changed for the
// stable wait; a path that changed again starts its wait over.
func (w *Watcher) settle(ctx context.Context, now time.Time) {
	stable := w.stable()
	for disk, pp := range w.pending {
		cur := statPending(pp.root, disk, now)
		if cur.exists != pp.exists || cur.isDir != pp.isDir || cur.size != pp.size || !cur.mtime.Equal(pp.mtime) {
			w.pending[disk] = cur
			continue
		}
		// A gone path needs no wait of its own: it waits on the gone list, where a new path with
		// the same content can still pair with it.
		if cur.exists && now.Sub(pp.since) < stable {
			continue
		}
		delete(w.pending, disk)
		r, rp, ok := w.locate(disk)
		if !ok || r.ID != pp.root.ID {
			continue
		}
		switch {
		case !cur.exists:
			// When a whole folder went, its contents' events come too, in no set order: record
			// the highest folder that is gone, which covers everything below it.
			top := rp
			for p := parentRel(top); p != "" && (r.Kind != "user" || userRelative(r, p) != ""); p = parentRel(p) {
				if exists, _, _ := statItem(diskPath(r.Folder, p)); exists {
					break
				}
				top = p
			}
			w.noteGone(ctx, r, top, now, false)
		case cur.isDir:
			w.watchTree(r, disk)
			w.syncTree(ctx, r, rp, disk, nil)
		default:
			w.syncEntry(ctx, r, rp, disk, false, nil)
		}
	}
	w.flushGone(ctx, now, false)
}

// ownerOf names the user a change in a root belongs to: in a user root, the owner of the folder;
// in a shared root nobody, since a disk write does not say who made it.
func ownerOf(r Root, rootPath string) string {
	if r.Kind != "user" {
		return ""
	}
	if i := strings.IndexByte(rootPath, '/'); i >= 0 {
		return rootPath[:i]
	}
	return rootPath
}

// syncEntry records one file or folder as it is on disk. index, when given, is the root's index
// by path: an entry whose kind, size, modified time and name verdict match it is skipped without
// reading the file. Before a changed file is recorded, its content is kept as a version (capture),
// so the next untracked change cannot lose it.
func (w *Watcher) syncEntry(ctx context.Context, r Root, rp, disk string, isDir bool, index map[string]FileRec) {
	s := w.s
	if r.Kind == "user" && userRelative(r, rp) == "" {
		return // a user's own folder is the top of their Cloud Files, not an item in it
	}
	var rec FileRec
	var found bool
	if index != nil {
		rec, found = index[rp]
	} else {
		var err error
		if rec, found, err = s.SyncData.GetFile(ctx, r.ID, rp); err != nil {
			s.syncLogError("sync index could not be read", "MID-20261207-39", "root", r.ID, "path", rp, "error", err)
			return
		}
	}
	if !found && w.pairNew(ctx, r, rp, disk, isDir) {
		return // a rename or move found on disk; recorded with its old path
	}
	reason := s.notAllowedReason(r, rp)
	if found && rec.IsFolder == isDir && rec.NotAllowedReason == reason {
		if isDir {
			return
		}
		if info, err := os.Stat(disk); err == nil && info.Size() == rec.Size && info.ModTime().Truncate(time.Microsecond).Equal(rec.ModifiedAt.Truncate(time.Microsecond)) {
			return
		}
	}
	unlock := s.lock(disk)
	defer unlock()
	if !isDir {
		if err := s.capture(ctx, &target{Root: r, RootPath: rp, Disk: disk}); err != nil {
			s.syncLogError("the file's content could not be kept as a version before recording it", "MID-20261207-59", "root", r.ID, "path", rp, "error", err.Msg)
		}
	}
	s.recordPut(ctx, r, rp, isDir, disk, ownerOf(r, rp), SourceWatcher)
}

// syncTree records a folder on disk and everything below it, skipping ignored names and links.
func (w *Watcher) syncTree(ctx context.Context, r Root, rp, disk string, index map[string]FileRec) map[string]bool {
	patterns := w.s.Settings().Files.Ignore
	onDisk := map[string]bool{}
	_ = filepath.WalkDir(disk, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		rel, rerr := filepath.Rel(disk, p)
		if rerr != nil {
			return nil
		}
		if rel != "." && ignoredName(d.Name(), patterns) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		sub := rp
		if rel != "." {
			sub = joinRel(rp, filepath.ToSlash(rel))
		}
		if sub == "" {
			return nil // the root's own folder
		}
		onDisk[sub] = true
		w.syncEntry(ctx, r, sub, p, d.IsDir(), index)
		return nil
	})
	return onDisk
}

// reconcile compares every watched root on disk with the index: new and changed entries are
// recorded, entries gone from disk are recorded as deleted.
func (w *Watcher) reconcile(ctx context.Context) {
	for _, r := range w.roots {
		w.reconcileRoot(ctx, r)
	}
}

// reconcileRoot is the reconcile scan of one root.
func (w *Watcher) reconcileRoot(ctx context.Context, r Root) {
	index, err := w.loadIndex(ctx, r.ID)
	if err != nil {
		w.logger.Error("sync index could not be read for the reconcile scan", "root", r.ID, "error", err, "loc", "MID-20261207-09")
		return
	}
	if _, serr := os.Stat(r.Folder); serr != nil {
		w.logger.Error("file root folder cannot be read; scan skipped", "root", r.ID, "folder", r.Folder, "error", serr, "loc", "MID-20261207-13")
		return
	}
	// What the index holds that is gone from disk waits to be paired with what the walk finds
	// new; a folder's entry covers everything below it.
	now := time.Now()
	gone := make([]string, 0)
	for p := range index {
		if _, err := os.Lstat(diskPath(r.Folder, p)); errors.Is(err, fs.ErrNotExist) {
			gone = append(gone, p)
		}
	}
	sort.Strings(gone)
	last := ""
	for _, p := range gone {
		if last != "" && strings.HasPrefix(p, last+"/") {
			continue
		}
		last = p
		w.noteGone(ctx, r, p, now, true)
	}
	w.syncTree(ctx, r, "", r.Folder, index)
	w.flushGone(ctx, now, true)
}

// loadIndex reads a root's whole index, page by page.
func (w *Watcher) loadIndex(ctx context.Context, rootID int64) (map[string]FileRec, error) {
	const page = 1000
	out := map[string]FileRec{}
	after := ""
	for {
		recs, err := w.s.SyncData.ListFiles(ctx, rootID, "", after, page)
		if err != nil {
			return nil, err
		}
		for _, f := range recs {
			out[f.Path] = f
		}
		if len(recs) < page {
			return out, nil
		}
		after = recs[len(recs)-1].Path
	}
}

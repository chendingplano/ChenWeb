package engine

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/chendingplano/deepdoc/server/api/cloudfiles/syncrules"
	"github.com/chendingplano/deepdoc/server/syncdriver/client"
	"github.com/chendingplano/deepdoc/server/syncdriver/localfs"
	"github.com/chendingplano/deepdoc/server/syncdriver/state"
)

// errPostponed means the path was put back on the waiting list for later (a file still being
// written, a deletion waiting for a rename partner); it is not a failure.
var errPostponed = errors.New("postponed")

// settle is how long a noted path waits before it is looked at, so the two halves of a rename
// (old path gone, new path there) are seen together.
const settle = time.Second

// goneItem is a synced path found missing on disk, waiting one stable wait for a rename partner.
type goneItem struct {
	since  time.Time
	entry  state.Entry
	noMove bool // a move was tried and refused: send the deletion
}

// localInfo is a path on disk as Lstat sees it.
type localInfo struct {
	exists   bool
	isDir    bool
	special  bool // a symbolic link or another non-regular file: never followed or sent
	size     int64
	mtime    int64
	readOnly bool
}

func infoOf(fi fs.FileInfo) localInfo {
	m := fi.Mode()
	return localInfo{exists: true, isDir: fi.IsDir(), special: !fi.IsDir() && !m.IsRegular(), size: fi.Size(),
		mtime: fi.ModTime().UnixNano(), readOnly: localfs.IsReadOnly(fi)}
}

func lstat(p string) (localInfo, error) {
	fi, err := os.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return localInfo{}, nil
	}
	if err != nil {
		return localInfo{}, err
	}
	return infoOf(fi), nil
}

// again puts the path being reconciled back on the waiting list and returns errPostponed, so the
// caller does not clear it.
func (e *Engine) again(ctx context.Context, k state.Key, at time.Time) error {
	if min := e.now().Add(settle); at.Before(min) {
		at = min
	}
	if err := e.o.DB.PostponeDirty(ctx, k, at); err != nil {
		return err
	}
	return errPostponed
}

// reconcile brings one path in step: it reads the record, the disk and the server and applies the
// three-fingerprint rule.
func (e *Engine) reconcile(ctx context.Context, k state.Key) error {
	rel, r, ok := e.relFor(k)
	if !ok {
		return nil
	}
	loc, err := lstat(e.abs(rel))
	if err != nil {
		return err
	}
	if loc.special {
		e.noticeOnce(ctx, k, "special", "warn", NoticeSpecial, rel, nil)
		return nil
	}
	rec, has, err := e.o.DB.Entry(ctx, k)
	if err != nil {
		return err
	}
	remote, err := e.o.API.Stat(ctx, r.loc(k.Path))
	if err != nil {
		return err
	}
	switch {
	case loc.exists && loc.isDir:
		return e.reconcileDir(ctx, k, r, rel, rec, has, remote)
	case loc.exists:
		return e.reconcileFile(ctx, k, r, rel, loc, rec, has, remote)
	default:
		return e.reconcileAbsent(ctx, k, r, rel, rec, has, remote)
	}
}

// reconcileFile applies the three-fingerprint rule to a file on disk.
func (e *Engine) reconcileFile(ctx context.Context, k state.Key, r *Root, rel string, loc localInfo, rec state.Entry, has bool, remote *client.TreeEntry) error {
	delete(e.gone, k)
	base := ""
	if has && !rec.IsDir {
		base = rec.Fingerprint
	}
	var lfp string
	if base != "" && loc.size == rec.Size && loc.mtime == rec.MtimeNS {
		lfp = base // unchanged since the last sync: no need to read it
	} else {
		if until := time.Unix(0, loc.mtime).Add(e.stable()); e.now().Before(until) {
			return e.again(ctx, k, until)
		}
		fp, size, mtime, err := localfs.Fingerprint(e.abs(rel))
		if errors.Is(err, fs.ErrNotExist) {
			return e.again(ctx, k, e.now())
		}
		if err != nil {
			return err
		}
		if size != loc.size || mtime != loc.mtime {
			return e.again(ctx, k, e.now().Add(e.stable()))
		}
		lfp = fp
	}
	rfp := ""
	if remote != nil && !remote.IsFolder {
		rfp = remote.Fingerprint
	}
	switch {
	case remote != nil && remote.IsFolder:
		e.noticeOnce(ctx, k, "clash", "warn", NoticeTypeClash, rel, nil)
		return nil
	case lfp == rfp:
		return e.record(ctx, k, r, rel, lfp, loc)
	case base != "" && lfp == base:
		if remote == nil {
			return e.trashLocal(ctx, k, rel)
		}
		return e.download(ctx, k, r, rel, remote, lfp)
	case base != "" && rfp == base:
		return e.send(ctx, k, r, rel, base, lfp, loc)
	case remote == nil:
		if base == "" {
			if moved, err := e.tryMoveFile(ctx, k, r, rel, lfp, loc); moved || err != nil {
				return err
			}
		}
		// New here, or changed here and deleted on the server: keep the edit as a new file.
		return e.send(ctx, k, r, rel, "", lfp, loc)
	default:
		return e.conflict(ctx, k, r, rel, "both")
	}
}

// record stores a file as in step and keeps its read-only mark right.
func (e *Engine) record(ctx context.Context, k state.Key, r *Root, rel, fp string, loc localInfo) error {
	if want := r.ReadOnly || e.lockedByOther(k); want && !loc.readOnly {
		if err := localfs.SetReadOnly(e.abs(rel), true); err != nil {
			e.o.Log.Warn("file not made read-only", "path", rel, "error", err, "loc", "MID-20261207-66")
		}
	}
	delete(e.refused, k)
	return e.o.DB.PutEntry(ctx, state.Entry{Key: k, Fingerprint: fp, Size: loc.size, MtimeNS: loc.mtime, SyncedAt: e.now()})
}

// reconcileDir handles a folder on disk.
func (e *Engine) reconcileDir(ctx context.Context, k state.Key, r *Root, rel string, rec state.Entry, has bool, remote *client.TreeEntry) error {
	delete(e.gone, k)
	switch {
	case remote != nil && remote.IsFolder:
		e.made[k] = true
		if has && rec.IsDir {
			return nil
		}
		return e.o.DB.PutEntry(ctx, state.Entry{Key: k, IsDir: true, SyncedAt: e.now()})
	case remote != nil:
		e.noticeOnce(ctx, k, "clash", "warn", NoticeTypeClash, rel, nil)
		return nil
	case has && rec.IsDir:
		return e.remoteFolderGone(ctx, k, r, rel)
	}
	if moved, err := e.tryMoveFolder(ctx, k, r, rel); moved || err != nil {
		return err
	}
	if r.ReadOnly {
		e.noticeOnce(ctx, k, "view-only", "warn", NoticeViewOnly, rel, nil)
		return nil
	}
	if nerr := e.checkName(k); nerr != nil {
		e.refuse(ctx, k, "name", rel, nerr)
		return nil
	}
	if err := e.makeFolder(ctx, k, r); err != nil {
		return err
	}
	e.activity(ctx, "folder", rel, "")
	e.o.Log.Info("folder made on the server", "path", rel, "loc", "MID-20261207-04")
	// Its contents are looked at next (the watcher reports them too).
	list, err := os.ReadDir(e.abs(rel))
	if err != nil {
		return err
	}
	for _, d := range list {
		e.NoteLocal(ctx, rel+"/"+d.Name())
	}
	return nil
}

// remoteFolderGone handles a folder deleted on the server that is still on disk: unchanged files
// go to the trash, edited or new ones are sent again, and the folder goes once it is empty.
func (e *Engine) remoteFolderGone(ctx context.Context, k state.Key, r *Root, rel string) error {
	list, err := os.ReadDir(e.abs(rel))
	if err != nil {
		return err
	}
	waiting := false
	for _, d := range list {
		ck, _, ok := e.keyFor(rel + "/" + d.Name())
		if !ok {
			continue
		}
		err := e.reconcile(ctx, ck)
		if errors.Is(err, errPostponed) {
			waiting = true
			continue
		}
		if err != nil {
			return err
		}
	}
	if waiting {
		return e.again(ctx, k, e.now().Add(e.stable()))
	}
	left, err := os.ReadDir(e.abs(rel))
	if err != nil {
		return err
	}
	kept := 0
	for _, d := range left {
		if _, _, ok := e.keyFor(rel + "/" + d.Name()); ok {
			kept++
		}
	}
	if kept > 0 {
		// Something in it was sent again, so the folder is back on the server.
		return e.makeFolder(ctx, k, r)
	}
	return e.trashLocal(ctx, k, rel)
}

// reconcileAbsent handles a path that is not on disk.
func (e *Engine) reconcileAbsent(ctx context.Context, k state.Key, r *Root, rel string, rec state.Entry, has bool, remote *client.TreeEntry) error {
	delete(e.refused, k)
	if !has {
		if remote == nil {
			return nil
		}
		return e.fetch(ctx, k, r, rel, remote)
	}
	if remote == nil {
		delete(e.gone, k)
		return e.o.DB.DeleteTree(ctx, k)
	}
	if remote.IsFolder != rec.IsDir || (!rec.IsDir && remote.Fingerprint != rec.Fingerprint) {
		// Deleted here but changed on the server: bring the server's version back.
		delete(e.gone, k)
		if rec.IsDir != remote.IsFolder {
			if err := e.o.DB.DeleteTree(ctx, k); err != nil {
				return err
			}
		}
		return e.fetch(ctx, k, r, rel, remote)
	}
	g, waiting := e.gone[k]
	if !waiting {
		g = goneItem{since: e.now(), entry: rec}
		e.gone[k] = g
	}
	if until := g.since.Add(e.stable()); !g.noMove && e.now().Before(until) {
		return e.again(ctx, k, until)
	}
	delete(e.gone, k)
	if r.ReadOnly {
		e.notice(ctx, "warn", NoticeViewOnlyRestored, rel, nil)
		return e.fetch(ctx, k, r, rel, remote)
	}
	if rec.IsDir {
		return e.deleteFolder(ctx, k, r, rel)
	}
	return e.deleteFile(ctx, k, r, rel, rec)
}

// fetch brings a server file or folder that is missing on disk.
func (e *Engine) fetch(ctx context.Context, k state.Key, r *Root, rel string, remote *client.TreeEntry) error {
	if remote.IsFolder {
		if err := os.MkdirAll(e.abs(rel), 0o755); err != nil {
			return err
		}
		e.made[k] = true
		return e.o.DB.PutEntry(ctx, state.Entry{Key: k, IsDir: true, SyncedAt: e.now()})
	}
	return e.download(ctx, k, r, rel, remote, "")
}

// deleteFile sends a local deletion with the fingerprint last seen. If the server's copy changed
// meanwhile, or someone holds a lock, the server's version comes back instead.
func (e *Engine) deleteFile(ctx context.Context, k state.Key, r *Root, rel string, rec state.Entry) error {
	err := e.o.API.Delete(ctx, r.loc(k.Path), rec.Fingerprint)
	switch st := client.StatusOf(err); {
	case err == nil, st == 404:
	case st == 409 || st == 423:
		e.o.Log.Info("deletion refused; the server's version comes back", "path", rel, "code", client.CodeOf(err), "loc", "MID-20261207-19")
		e.notice(ctx, "warn", NoticeDeleteRefused, rel, map[string]string{"code": client.CodeOf(err)})
		remote, serr := e.o.API.Stat(ctx, r.loc(k.Path))
		if serr != nil || remote == nil {
			return serr
		}
		return e.fetch(ctx, k, r, rel, remote)
	default:
		return err
	}
	if err := e.o.DB.DeleteEntry(ctx, k); err != nil {
		return err
	}
	e.activity(ctx, "deleted", rel, "")
	e.o.Log.Info("file deleted on the server", "path", rel, "loc", "MID-20261207-33")
	return nil
}

// deleteFolder sends a local folder deletion: its files first, each with its fingerprint, then the
// folder, but only when nothing in it changed on the server.
func (e *Engine) deleteFolder(ctx context.Context, k state.Key, r *Root, rel string) error {
	list, err := e.o.DB.Entries(ctx, k.Space, k.Root, k.Path)
	if err != nil {
		return err
	}
	known := map[string]bool{}
	kept := false
	for i := len(list) - 1; i >= 0; i-- {
		c := list[i]
		known[c.Path] = c.IsDir
		if c.Path == k.Path || c.IsDir {
			continue
		}
		crel, _, ok := e.relFor(c.Key)
		if !ok {
			continue
		}
		if l, _ := lstat(e.abs(crel)); l.exists {
			kept = true
			_ = e.o.DB.MarkDirty(ctx, c.Key)
			continue
		}
		err := e.o.API.Delete(ctx, r.loc(c.Path), c.Fingerprint)
		switch st := client.StatusOf(err); {
		case err == nil, st == 404:
			if err := e.o.DB.DeleteEntry(ctx, c.Key); err != nil {
				return err
			}
		case st == 409 || st == 423:
			kept = true
			_ = e.o.DB.MarkDirty(ctx, c.Key)
		default:
			return err
		}
	}
	if !kept {
		t, err := e.o.API.Tree(ctx, r.loc(k.Path), "")
		if err != nil && client.StatusOf(err) != 404 {
			return err
		}
		if err == nil {
			for _, en := range t.Entries {
				if en.Path == k.Path {
					continue
				}
				if isDir, ok := known[en.Path]; !ok || !isDir || !en.IsFolder {
					kept = true // new on the server: it comes to this computer instead
					_ = e.o.DB.MarkDirty(ctx, state.Key{Space: k.Space, Root: k.Root, Path: en.Path})
				}
			}
		}
	}
	if kept {
		e.o.Log.Info("folder kept on the server; something in it changed there", "path", rel, "loc", "MID-20261207-92")
		return nil
	}
	if err := e.o.API.Delete(ctx, r.loc(k.Path), ""); err != nil && client.StatusOf(err) != 404 {
		return err
	}
	if err := e.o.DB.DeleteTree(ctx, k); err != nil {
		return err
	}
	e.activity(ctx, "deleted", rel, "")
	e.o.Log.Info("folder deleted on the server", "path", rel, "loc", "MID-20261207-02")
	return nil
}

// trashLocal moves a path to the computer's trash and forgets it.
func (e *Engine) trashLocal(ctx context.Context, k state.Key, rel string) error {
	p := e.abs(rel)
	makeTreeWritable(p)
	if _, err := e.o.Trash(p, e.o.TrashDir); err != nil {
		return err
	}
	if err := e.o.DB.DeleteTree(ctx, k); err != nil {
		return err
	}
	e.activity(ctx, "trashed", rel, "")
	e.o.Log.Info("deleted on the server; moved to the trash here", "path", rel, "loc", "MID-20261207-17")
	return nil
}

// checkName applies the server's naming rules to the last part of a path and to its length.
func (e *Engine) checkName(k state.Key) *syncrules.NameError {
	st := e.settings
	if nerr := syncrules.ValidateName(path.Base(k.Path), st.NameMaxChars); nerr != nil {
		return nerr
	}
	return syncrules.ValidatePathLength(k.Path, st.PathMaxChars)
}

// send uploads a file unless it may not be sent; refusals become notices, and a refusal because
// the server's copy changed or is locked becomes a conflict copy.
func (e *Engine) send(ctx context.Context, k state.Key, r *Root, rel, base, lfp string, loc localInfo) error {
	if r.ReadOnly {
		e.noticeOnce(ctx, k, "view-only:"+lfp, "warn", NoticeViewOnly, rel, nil)
		return nil
	}
	if nerr := e.checkName(k); nerr != nil {
		e.refuse(ctx, k, lfp, rel, nerr)
		return nil
	}
	err := e.upload(ctx, k, r, rel, base, lfp, loc)
	switch st := client.StatusOf(err); {
	case err == nil:
		delete(e.refused, k)
		return nil
	case errors.Is(err, errPostponed):
		return err
	case st == 409 || st == 423:
		e.o.Log.Info("upload refused; keeping a conflict copy", "path", rel, "code", client.CodeOf(err), "loc", "MID-20261207-49")
		return e.conflict(ctx, k, r, rel, client.CodeOf(err))
	case st == 400 || st == 403 || st == 413:
		var ae *client.APIError
		errors.As(err, &ae)
		e.o.Log.Warn("upload refused", "path", rel, "code", client.CodeOf(err), "loc", "MID-20261207-54")
		params := map[string]string{"code": client.CodeOf(err)}
		if ae != nil {
			params["message"] = ae.Msg
			for pk, pv := range ae.Params {
				params[pk] = pv
			}
		}
		e.noticeOnce(ctx, k, lfp, "warn", NoticeRefused, rel, params)
		e.activity(ctx, "refused", rel, client.CodeOf(err))
		return nil
	default:
		return err
	}
}

// refuse records a name the rules do not allow, once per content.
func (e *Engine) refuse(ctx context.Context, k state.Key, tag, rel string, nerr *syncrules.NameError) {
	if e.refused[k] == tag {
		return
	}
	params := map[string]string{"code": nerr.Code, "message": nerr.Msg}
	for i := 0; i+1 < len(nerr.Params); i += 2 {
		params[nerr.Params[i]] = nerr.Params[i+1]
	}
	e.o.Log.Warn("not sent: the name is not allowed", "path", rel, "code", nerr.Code, "loc", "MID-20261207-79")
	e.noticeOnce(ctx, k, tag, "warn", NoticeRefused, rel, params)
	e.activity(ctx, "refused", rel, nerr.Code)
}

// tryMoveFile looks for a synced file of the same content that disappeared in the same root and,
// if there is one, sends the change as a move.
func (e *Engine) tryMoveFile(ctx context.Context, k state.Key, r *Root, rel, lfp string, loc localInfo) (bool, error) {
	if r.ReadOnly || e.checkName(k) != nil {
		return false, nil
	}
	var from *state.Key
	for gk, g := range e.gone {
		if g.noMove || g.entry.IsDir || g.entry.Fingerprint != lfp || !r.owns(gk) {
			continue
		}
		if from == nil || gk.Path < from.Path {
			c := gk
			from = &c
		}
	}
	if from == nil {
		return false, nil
	}
	if err := e.makeParents(ctx, k, r); err != nil {
		return true, err
	}
	if _, err := e.o.API.Move(ctx, k.Space, k.Root, from.Path, k.Path, lfp); err != nil {
		if isNetwork(err) || client.StatusOf(err) == 401 {
			return true, err
		}
		e.o.Log.Info("move refused; sending a new file and a deletion", "from", from.Path, "to", rel, "code", client.CodeOf(err), "loc", "MID-20261207-10")
		g := e.gone[*from]
		g.noMove = true
		e.gone[*from] = g
		return false, nil
	}
	if err := e.finishMove(ctx, *from, k); err != nil {
		return true, err
	}
	if err := e.o.DB.PutEntry(ctx, state.Entry{Key: k, Fingerprint: lfp, Size: loc.size, MtimeNS: loc.mtime, SyncedAt: e.now()}); err != nil {
		return true, err
	}
	return true, nil
}

// tryMoveFolder looks for a synced folder that disappeared in the same root and held the same
// files (same names, sizes and modified times) and, if there is one, sends a move.
func (e *Engine) tryMoveFolder(ctx context.Context, k state.Key, r *Root, rel string) (bool, error) {
	if r.ReadOnly || e.checkName(k) != nil {
		return false, nil
	}
	var cands []state.Key
	for gk, g := range e.gone {
		if !g.noMove && g.entry.IsDir && r.owns(gk) {
			cands = append(cands, gk)
		}
	}
	if len(cands) == 0 {
		return false, nil
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].Path < cands[j].Path })
	local, err := e.walkLocal(e.abs(rel))
	if err != nil {
		return false, err
	}
	for _, gk := range cands {
		recs, err := e.o.DB.Entries(ctx, gk.Space, gk.Root, gk.Path)
		if err != nil {
			return false, err
		}
		if !sameContents(gk.Path, recs, local) {
			continue
		}
		if err := e.makeParents(ctx, k, r); err != nil {
			return true, err
		}
		if _, err := e.o.API.Move(ctx, k.Space, k.Root, gk.Path, k.Path, ""); err != nil {
			if isNetwork(err) || client.StatusOf(err) == 401 {
				return true, err
			}
			e.o.Log.Info("folder move refused; sending new files and a deletion", "from", gk.Path, "to", rel, "code", client.CodeOf(err), "loc", "MID-20261207-60")
			g := e.gone[gk]
			g.noMove = true
			e.gone[gk] = g
			return false, nil
		}
		e.made[k] = true
		return true, e.finishMove(ctx, gk, k)
	}
	return false, nil
}

// sameContents reports whether the records below a folder match a local folder's contents.
func sameContents(base string, recs []state.Entry, local map[string]localInfo) bool {
	n := 0
	for _, c := range recs {
		if c.Path == base {
			continue
		}
		n++
		l, ok := local[strings.TrimPrefix(c.Path, base+"/")]
		if !ok || l.isDir != c.IsDir || (!c.IsDir && (l.size != c.Size || l.mtime != c.MtimeNS)) {
			return false
		}
	}
	return n == len(local)
}

// finishMove updates the record after the server accepted a move.
func (e *Engine) finishMove(ctx context.Context, from, to state.Key) error {
	if err := e.o.DB.MoveTree(ctx, from, to.Path); err != nil {
		return err
	}
	for gk := range e.gone {
		if gk.Space == from.Space && gk.Root == from.Root && (gk.Path == from.Path || strings.HasPrefix(gk.Path, from.Path+"/")) {
			delete(e.gone, gk)
		}
	}
	_ = e.o.DB.ClearDirtyTree(ctx, from)
	fromRel, _, _ := e.relFor(from)
	toRel, _, _ := e.relFor(to)
	e.activity(ctx, "moved", toRel, fromRel)
	e.o.Log.Info("move sent", "from", fromRel, "to", toRel, "loc", "MID-20261207-02")
	return nil
}

package engine

import (
	"context"
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"strconv"

	"github.com/chendingplano/deepdoc/server/syncdriver/client"
	"github.com/chendingplano/deepdoc/server/syncdriver/localfs"
	"github.com/chendingplano/deepdoc/server/syncdriver/state"
)

// Notice codes. A notice's text is JSON {code, params}; the activity window and the terminal
// turn the code into English or Chinese.
const (
	NoticeConflict         = "conflict"           // params: copy, reason
	NoticeRefused          = "refused"            // params: code, message and the rule's parameters
	NoticeSpecial          = "special_file"       // a link or other non-regular file, not synced
	NoticeTypeClash        = "type_clash"         // a file here is a folder on the server or the reverse
	NoticeViewOnly         = "view_only"          // a change in a view-only folder, not sent
	NoticeViewOnlyRestored = "view_only_restored" // a deletion in a view-only folder, undone
	NoticeDeleteRefused    = "delete_refused"     // params: code; the server's version came back
	NoticeRootMissing      = "folder_missing"     // a synced folder is missing on disk
	NoticeRecovered        = "recovered"          // params: folder, count, to
	NoticeFolderRemoved    = "folder_removed"     // params: folder, lost ("1" when access ended)
	NoticeLockEnding       = "lock_ending"        // params: ends
)

// noticeText encodes a notice for the record.
func noticeText(code string, params map[string]string) string {
	b, _ := json.Marshal(struct {
		Code   string            `json:"code"`
		Params map[string]string `json:"params,omitempty"`
	}{code, params})
	return string(b)
}

func (e *Engine) notice(ctx context.Context, level, code, rel string, params map[string]string) {
	if err := e.o.DB.AddNotice(ctx, level, noticeText(code, params), rel); err != nil {
		e.o.Log.Error("notice not recorded", "code", code, "path", rel, "error", err, "loc", "MID-20261207-43")
	}
}

// noticeOnce records a notice unless the same one (by tag) was recorded for this path in this run.
func (e *Engine) noticeOnce(ctx context.Context, k state.Key, tag, level, code, rel string, params map[string]string) {
	if e.refused[k] == tag {
		return
	}
	e.refused[k] = tag
	e.notice(ctx, level, code, rel, params)
}

func (e *Engine) activity(ctx context.Context, kind, rel, detail string) {
	if err := e.o.DB.AddActivity(ctx, kind, rel, detail); err != nil {
		e.o.Log.Error("activity not recorded", "kind", kind, "path", rel, "error", err, "loc", "MID-20261207-58")
	}
}

func rootID(r Root) string { return r.Space + ":" + strconv.FormatInt(r.RootID, 10) + ":" + r.Base }

// syncRootsChange follows a change of the shared folders or of the user's choices. A folder
// turned off first sends its pending changes; a folder no longer shared keeps its unsent files in
// cloud_files/Recovered/. Both then leave the computer through the trash. New folders are fetched
// by the next full comparison.
func (e *Engine) syncRootsChange(ctx context.Context) error {
	list, err := e.o.API.SharedFolders(ctx)
	if err != nil {
		return err
	}
	next := rootsFrom(list)
	old := e.Roots()
	nextByID := map[string]Root{}
	for _, r := range next {
		nextByID[rootID(r)] = r
	}
	stillShared := map[string]bool{}
	for _, f := range list {
		stillShared[rootID(Root{Space: client.SpaceShared, RootID: f.RootID, Base: f.Path})] = true
	}
	added := len(next) > len(old)
	for _, r := range old {
		id := rootID(r)
		if n, ok := nextByID[id]; ok {
			if n.Local != r.Local {
				// Renamed because of a name clash: move the local copy along.
				if err := os.Rename(e.abs(r.Local), e.abs(n.Local)); err != nil && !os.IsNotExist(err) {
					return err
				}
			}
			continue
		}
		lost := !stillShared[id]
		if !lost && !r.ReadOnly {
			if _, err := e.compareRoot(ctx, &r); err != nil {
				return err
			}
			if err := e.ProcessDirty(ctx, true); err != nil {
				return err
			}
		}
		if err := e.retireRoot(ctx, r, lost); err != nil {
			return err
		}
	}
	for _, n := range next {
		found := false
		for _, r := range old {
			if rootID(r) != rootID(n) {
				continue
			}
			found = true
			if r.ReadOnly != n.ReadOnly {
				defer e.markRoot(ctx, n)
			}
		}
		if !found {
			added = true
		}
	}
	e.mu.Lock()
	e.shared, e.roots = list, next
	e.mu.Unlock()
	if added {
		signal(e.wantFull)
	}
	return nil
}

// retireRoot takes a synced place off the computer. Files that were never sent, or changed since,
// go to cloud_files/Recovered/<folder>/ and are sent there; the rest goes to the trash.
func (e *Engine) retireRoot(ctx context.Context, r Root, lost bool) error {
	top := e.abs(r.Local)
	list, err := e.o.DB.Entries(ctx, r.Space, r.RootID, r.Base)
	if err != nil {
		return err
	}
	recs := map[string]state.Entry{}
	for _, en := range list {
		recs[r.sub(en.Key)] = en
	}
	recovered := 0
	to := path.Join("cloud_files", "Recovered", r.Name)
	if _, err := os.Stat(top); err == nil {
		local, err := e.walkLocal(top)
		if err != nil {
			return err
		}
		for sub, l := range local {
			if l.isDir || l.special {
				continue
			}
			if rec, ok := recs[sub]; ok && !rec.IsDir && rec.Size == l.size && rec.MtimeNS == l.mtime {
				continue
			}
			dst := uniquePath(e.abs(path.Join(to, sub)))
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return err
			}
			src := filepath.Join(top, filepath.FromSlash(sub))
			localfs.MakeWritable(src)
			if err := os.Rename(src, dst); err != nil {
				return err
			}
			rel, _ := filepath.Rel(e.o.Folder, dst)
			e.activity(ctx, "recovered", filepath.ToSlash(rel), r.Local+"/"+sub)
			recovered++
		}
		makeTreeWritable(top)
		if _, err := e.o.Trash(top, e.o.TrashDir); err != nil {
			return err
		}
	}
	k := r.key("")
	if err := e.o.DB.DeleteTree(ctx, k); err != nil {
		return err
	}
	if err := e.o.DB.ClearDirtyTree(ctx, k); err != nil {
		return err
	}
	for gk := range e.gone {
		if r.owns(gk) {
			delete(e.gone, gk)
		}
	}
	lostFlag := ""
	if lost {
		lostFlag = "1"
	}
	e.notice(ctx, "info", NoticeFolderRemoved, r.Local, map[string]string{"folder": r.Name, "lost": lostFlag})
	if recovered > 0 {
		e.notice(ctx, "warn", NoticeRecovered, to, map[string]string{"folder": r.Name, "count": strconv.Itoa(recovered), "to": to})
		// Recovered files are synced as new Cloud Files once the places are rebuilt.
		defer signal(e.wantFull)
	}
	e.o.Log.Info("synced folder removed from this computer", "folder", r.Local, "lost", lost, "recovered", recovered, "loc", "MID-20261207-98")
	return nil
}

// markRoot sets the read-only marks of a place's files after its level changed.
func (e *Engine) markRoot(ctx context.Context, r Root) {
	list, err := e.o.DB.Entries(ctx, r.Space, r.RootID, r.Base)
	if err != nil {
		return
	}
	for _, en := range list {
		if !en.IsDir {
			e.setReadOnlyFor(en.Key, r.ReadOnly || e.lockedByOther(en.Key))
		}
	}
}

// lockedByOther reports whether someone else holds a lock on the file.
func (e *Engine) lockedByOther(k state.Key) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	_, ok := e.others[k]
	return ok
}

// Locks returns the active locks on synced files: other people's and this user's.
func (e *Engine) Locks() []client.Lock {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]client.Lock, 0, len(e.others)+len(e.mine))
	for _, l := range e.mine {
		out = append(out, l)
	}
	for _, l := range e.others {
		out = append(out, l)
	}
	return out
}

// setReadOnlyFor gives or takes write permission on a synced file; a file in a view-only place
// stays read-only.
func (e *Engine) setReadOnlyFor(k state.Key, readOnly bool) {
	rel, r, ok := e.relFor(k)
	if !ok {
		return
	}
	readOnly = readOnly || r.ReadOnly
	l, err := lstat(e.abs(rel))
	if err != nil || !l.exists || l.isDir || l.special || l.readOnly == readOnly {
		return
	}
	if err := localfs.SetReadOnly(e.abs(rel), readOnly); err != nil {
		e.o.Log.Warn("read-only mark not changed", "path", rel, "error", err, "loc", "MID-20261207-50")
		return
	}
	// Changing the permission does not change the content or the modified time, so the record holds.
}

// refreshLocks reads the locks and makes files locked by others read-only, and writable again
// when their locks end.
func (e *Engine) refreshLocks(ctx context.Context) error {
	list, err := e.o.API.Locks(ctx)
	if err != nil {
		return err
	}
	others := map[state.Key]client.Lock{}
	mine := map[state.Key]client.Lock{}
	for _, l := range list {
		k := state.Key{Space: l.Space, Root: l.Root, Path: l.Path}
		if l.Mine {
			mine[k] = l
		} else {
			others[k] = l
		}
	}
	e.mu.Lock()
	before := e.others
	e.others, e.mine = others, mine
	e.mu.Unlock()
	for k := range before {
		if _, still := others[k]; !still {
			e.setReadOnlyFor(k, false)
		}
	}
	for k := range others {
		if _, was := before[k]; !was {
			e.setReadOnlyFor(k, true)
		}
	}
	return nil
}

// lockNotice handles a lock event: the holder is told when a lock is about to end; every event
// is logged, and the locks are read again after it.
func (e *Engine) lockNotice(ctx context.Context, le client.LockEvent) {
	k := state.Key{Space: le.Space, Root: le.Root, Path: le.Path}
	rel, _, ok := e.relFor(k)
	if !ok {
		rel = le.Path
	}
	e.o.Log.Info("lock event", "path", rel, "detail", le.Detail, "loc", "MID-20261207-98")
	if le.Detail != "ending" {
		return
	}
	params := map[string]string{}
	e.mu.Lock()
	if l, mine := e.mine[k]; mine {
		params["ends"] = l.ExpiresAt.Format("2006-01-02T15:04:05Z07:00")
	}
	e.mu.Unlock()
	e.notice(ctx, "info", NoticeLockEnding, rel, params)
}

// ApplyFolderChoices reads the shared folders and follows changed choices now; Run does the same
// on a resync event.
func (e *Engine) ApplyFolderChoices(ctx context.Context) error { return e.syncRootsChange(ctx) }

// ReadLocks reads the locks now and updates the read-only marks; Run does the same on lock events.
func (e *Engine) ReadLocks(ctx context.Context) error { return e.refreshLocks(ctx) }

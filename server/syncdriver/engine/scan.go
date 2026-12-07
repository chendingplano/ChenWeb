package engine

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/chendingplano/deepdoc/server/api/cloudfiles/syncrules"
	"github.com/chendingplano/deepdoc/server/syncdriver/client"
	"github.com/chendingplano/deepdoc/server/syncdriver/state"
)

// retryWait is how long a path that failed waits: 5 s doubling to an hour.
func retryWait(attempts int) time.Duration {
	d := 5 * time.Second
	for i := 0; i < attempts && d < time.Hour; i++ {
		d *= 2
	}
	return min(d, time.Hour)
}

// ProcessDirty reconciles the waiting paths that are due. With all it continues until none is
// due; otherwise it does one batch. Shallow paths go first, so a folder is made or moved before
// its contents are looked at.
func (e *Engine) ProcessDirty(ctx context.Context, all bool) error {
	for {
		batch, err := e.o.DB.DirtyDue(ctx, e.now(), 200)
		if err != nil || len(batch) == 0 {
			return err
		}
		for _, d := range batch {
			e.noteGone(ctx, d.Key)
		}
		sort.SliceStable(batch, func(i, j int) bool {
			di, dj := strings.Count(batch[i].Path, "/"), strings.Count(batch[j].Path, "/")
			if di != dj {
				return di < dj
			}
			return batch[i].Path < batch[j].Path
		})
		for _, d := range batch {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if e.Paused() {
				return nil
			}
			err := e.reconcile(ctx, d.Key)
			switch {
			case err == nil:
				if err := e.o.DB.ClearDirty(ctx, d.Key); err != nil {
					return err
				}
			case errors.Is(err, errPostponed):
			case isNetwork(err) || client.StatusOf(err) == 401 || errors.Is(err, context.Canceled):
				return err
			default:
				wait := retryWait(d.Attempts)
				e.o.Log.Warn("path not synced; trying again later", "path", d.Path, "error", err, "code", client.CodeOf(err),
					"attempts", d.Attempts+1, "wait", wait.String(), "loc", "MID-20261207-65")
				if err := e.o.DB.DeferDirty(ctx, d.Key, e.now().Add(wait), err.Error()); err != nil {
					return err
				}
			}
		}
		if !all {
			return nil
		}
	}
}

// noteGone registers a synced path missing on disk before anything in the batch is decided, so
// the new half of a rename finds it.
func (e *Engine) noteGone(ctx context.Context, k state.Key) {
	if _, ok := e.gone[k]; ok {
		return
	}
	rel, _, ok := e.relFor(k)
	if !ok {
		return
	}
	if l, err := lstat(e.abs(rel)); err != nil || l.exists {
		return
	}
	if rec, has, err := e.o.DB.Entry(ctx, k); err == nil && has {
		e.gone[k] = goneItem{since: e.now(), entry: rec}
	}
}

// FullCompare lists every synced place on the server and on disk, queues every path that differs
// from the record and reconciles them. It sets the change cursor when there is none yet or after
// the server said the cursor was too old.
func (e *Engine) FullCompare(ctx context.Context) error {
	cursor, err := e.o.DB.Cursor(ctx)
	if err != nil {
		return err
	}
	first := int64(-1)
	for _, r := range e.Roots() {
		c, err := e.compareRoot(ctx, &r)
		if err != nil {
			return err
		}
		if c >= 0 && (first < 0 || c < first) {
			first = c
		}
	}
	if (cursor == 0 || e.needCursor) && first >= 0 {
		if err := e.o.DB.SetCursor(ctx, first); err != nil {
			return err
		}
		e.needCursor = false
	}
	e.o.Log.Debug("full comparison done", "loc", "MID-20261207-19")
	return e.ProcessDirty(ctx, true)
}

// compareRoot compares one synced place and returns the server's cursor when its listing began
// (-1 when the place was skipped).
func (e *Engine) compareRoot(ctx context.Context, r *Root) (int64, error) {
	top := e.abs(r.Local)
	list, err := e.o.DB.Entries(ctx, r.Space, r.RootID, r.Base)
	if err != nil {
		return -1, err
	}
	recs := map[string]state.Entry{}
	for _, en := range list {
		if sub := r.sub(en.Key); sub != "" {
			recs[sub] = en
		}
	}
	if fi, err := os.Stat(top); err != nil || !fi.IsDir() {
		if len(recs) > 0 {
			// Never read a missing folder as "the user deleted everything".
			e.noticeOnce(ctx, r.key(""), "root-missing", "error", NoticeRootMissing, r.Local, nil)
			e.o.Log.Warn("synced folder missing; nothing is deleted on the server", "folder", r.Local, "loc", "MID-20261207-41")
			return -1, nil
		}
		if err := os.MkdirAll(top, 0o755); err != nil {
			return -1, err
		}
	}
	delete(e.refused, r.key(""))
	remote := map[string]client.TreeEntry{}
	cursor := int64(-1)
	after := ""
	for {
		t, err := e.o.API.Tree(ctx, r.loc(r.Base), after)
		if err != nil {
			if st := client.StatusOf(err); r.Space == client.SpaceShared && (st == 403 || st == 404) {
				signal(e.wantRoots) // access ended: the folder choices say what to do
				return -1, nil
			}
			return -1, err
		}
		if cursor < 0 {
			cursor = t.Cursor
		}
		for _, en := range t.Entries {
			if sub := r.sub(state.Key{Space: r.Space, Root: r.RootID, Path: en.Path}); sub != "" && en.Path != r.Base {
				remote[sub] = en
			}
		}
		if t.Next == "" {
			break
		}
		after = t.Next
	}
	local, err := e.walkLocal(top)
	if err != nil {
		return -1, err
	}
	subs := map[string]bool{}
	for s := range recs {
		subs[s] = true
	}
	for s := range remote {
		subs[s] = true
	}
	for s := range local {
		subs[s] = true
	}
	for sub := range subs {
		k := r.key(sub)
		l, lok := local[sub]
		rm, rok := remote[sub]
		rec, hok := recs[sub]
		switch {
		case l.special:
			e.noticeOnce(ctx, k, "special", "warn", NoticeSpecial, r.Local+"/"+sub, nil)
			continue
		case lok && rok && hok && l.isDir && rm.IsFolder && rec.IsDir:
			continue
		case lok && rok && hok && !l.isDir && !rm.IsFolder && !rec.IsDir && l.size == rec.Size && l.mtime == rec.MtimeNS && rm.Fingerprint == rec.Fingerprint:
			if !l.readOnly && (r.ReadOnly || e.lockedByOther(k)) {
				_ = e.record(ctx, k, r, r.Local+"/"+sub, rec.Fingerprint, l)
			}
			continue
		case lok && rok && !hok && l.isDir && rm.IsFolder:
			if err := e.o.DB.PutEntry(ctx, state.Entry{Key: k, IsDir: true, SyncedAt: e.now()}); err != nil {
				return -1, err
			}
			continue
		case !lok && !rok:
			if err := e.o.DB.DeleteEntry(ctx, k); err != nil {
				return -1, err
			}
			continue
		}
		if err := e.o.DB.MarkDirty(ctx, k); err != nil {
			return -1, err
		}
	}
	return cursor, nil
}

// walkLocal lists a folder's contents without following links or entering ignored folders.
// Keys are slash-separated paths below dir.
func (e *Engine) walkLocal(dir string) (map[string]localInfo, error) {
	out := map[string]localInfo{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == dir {
				return err
			}
			e.o.Log.Warn("folder not readable; skipped", "path", p, "error", err, "loc", "MID-20261207-31")
			return nil
		}
		if p == dir {
			return nil
		}
		if syncrules.IgnoredName(d.Name(), e.settings.Ignore) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		out[filepath.ToSlash(rel)] = infoOf(fi)
		return nil
	})
	return out, err
}

// PullChanges reads the change feed from the cursor and queues what changed. The cursor moves
// only after a page is applied or queued, so a crash reads the page again.
func (e *Engine) PullChanges(ctx context.Context) error {
	cursor, err := e.o.DB.Cursor(ctx)
	if err != nil {
		return err
	}
	if cursor == 0 {
		return e.FullCompare(ctx)
	}
	for {
		page, err := e.o.API.Changes(ctx, cursor)
		if client.StatusOf(err) == 410 {
			e.o.Log.Info("change cursor too old; comparing everything", "cursor", cursor, "loc", "MID-20261207-67")
			e.needCursor = true
			return e.FullCompare(ctx)
		}
		if err != nil {
			return err
		}
		for _, c := range page.Changes {
			if err := e.applyChange(ctx, c); err != nil {
				return err
			}
		}
		if page.Cursor > cursor {
			if err := e.o.DB.SetCursor(ctx, page.Cursor); err != nil {
				return err
			}
			cursor = page.Cursor
		}
		if !page.More || len(page.Changes) == 0 {
			break
		}
	}
	return e.ProcessDirty(ctx, true)
}

// applyChange queues the paths one change touched, skipping what the record already has (such as
// this device's own changes).
func (e *Engine) applyChange(ctx context.Context, c client.Change) error {
	k := state.Key{Space: c.Space, Root: c.Root, Path: c.Path}
	rec, has, err := e.o.DB.Entry(ctx, k)
	if err != nil {
		return err
	}
	switch c.Kind {
	case "move":
		old := state.Key{Space: c.Space, Root: c.Root, Path: c.OldPath}
		_, hasOld, err := e.o.DB.Entry(ctx, old)
		if err != nil {
			return err
		}
		if !hasOld && has && (c.IsFolder && rec.IsDir || rec.Fingerprint == c.Fingerprint) {
			return nil
		}
		if moved, err := e.applyRemoteMove(ctx, old, k); moved || err != nil {
			return err
		}
		if err := e.mark(ctx, old); err != nil {
			return err
		}
	case "delete":
		if !has {
			return nil
		}
	default:
		if has && (c.IsFolder && rec.IsDir || !c.IsFolder && !rec.IsDir && rec.Fingerprint == c.Fingerprint) {
			return nil
		}
	}
	return e.mark(ctx, k)
}

func (e *Engine) mark(ctx context.Context, k state.Key) error {
	if _, _, ok := e.relFor(k); !ok {
		return nil
	}
	return e.o.DB.MarkDirty(ctx, k)
}

// applyRemoteMove repeats a move made elsewhere by renaming the local copy, when it is unchanged
// and the new place is free, so nothing is downloaded again.
func (e *Engine) applyRemoteMove(ctx context.Context, from, to state.Key) (bool, error) {
	fromRel, _, ok1 := e.relFor(from)
	toRel, _, ok2 := e.relFor(to)
	if !ok1 || !ok2 {
		return false, nil
	}
	rec, has, err := e.o.DB.Entry(ctx, from)
	if err != nil || !has {
		return false, err
	}
	l, err := lstat(e.abs(fromRel))
	if err != nil || !l.exists || l.isDir != rec.IsDir || (!rec.IsDir && (l.size != rec.Size || l.mtime != rec.MtimeNS)) {
		return false, err
	}
	if n, err := lstat(e.abs(toRel)); err != nil || n.exists {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(e.abs(toRel)), 0o755); err != nil {
		return false, err
	}
	if err := os.Rename(e.abs(fromRel), e.abs(toRel)); err != nil {
		return false, nil
	}
	if err := e.o.DB.MoveTree(ctx, from, to.Path); err != nil {
		return true, err
	}
	e.activity(ctx, "moved", toRel, fromRel)
	e.o.Log.Info("moved here as on the server", "from", fromRel, "to", toRel, "loc", "MID-20261207-64")
	return true, e.o.DB.MarkDirty(ctx, to)
}

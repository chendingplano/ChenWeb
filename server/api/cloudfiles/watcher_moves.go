package cloudfiles

import (
	"context"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Renames and moves on the server's disk (openspec cloud-file-sync-service, design 11c). An
// assistant's `mv` reaches the watcher as one path gone and another appearing. A gone item that was
// in the index waits one more stable wait before it is recorded as deleted; if an item with the
// same content appears in the same root meanwhile, the pair is recorded as a rename or move, and
// versions, drafts, grants and locks follow it, as they do for a rename in the Explorer. The
// reconcile scan pairs what it finds gone with what it finds new the same way.

// goneItem is an indexed item found gone from disk, waiting to be paired with a new one.
type goneItem struct {
	root  Root
	path  string
	since time.Time
	scan  bool // found by a reconcile scan, which records it as deleted when the scan ends
	rec   FileRec
	files map[string]string // for a folder: path below it → fingerprint of each file
}

func goneKey(rootID int64, p string) string { return strconv.FormatInt(rootID, 10) + "\x00" + p }

// noteGone puts an item found gone on the waiting list, if the index knew it; otherwise it is
// recorded at once (recordDelete records nothing for an unknown path, but ends its locks).
func (w *Watcher) noteGone(ctx context.Context, r Root, rp string, now time.Time, scan bool) {
	rec, found, err := w.s.SyncData.GetFile(ctx, r.ID, rp)
	if err != nil || !found || rec.NotAllowedReason != "" {
		w.s.recordDelete(ctx, r, rp, ownerOf(r, rp), SourceWatcher)
		return
	}
	g := &goneItem{root: r, path: rp, since: now, scan: scan, rec: rec}
	if rec.IsFolder {
		if g.files, err = w.indexedFiles(ctx, r.ID, rp); err != nil {
			w.s.recordDelete(ctx, r, rp, ownerOf(r, rp), SourceWatcher)
			return
		}
	}
	w.gone[goneKey(r.ID, rp)] = g
}

// flushGone records as deleted every gone item that has waited a stable wait without a partner,
// and, with scanEnded, those the reconcile scan found.
func (w *Watcher) flushGone(ctx context.Context, now time.Time, scanEnded bool) {
	for k, g := range w.gone {
		if (scanEnded && g.scan) || now.Sub(g.since) >= w.stable() {
			delete(w.gone, k)
			if exists, _, _ := statItem(diskPath(g.root.Folder, g.path)); exists {
				continue // back again, as when a program saves by deleting and rewriting; its change is recorded as such
			}
			w.s.recordDelete(ctx, g.root, g.path, ownerOf(g.root, g.path), SourceWatcher)
		}
	}
}

// pairNew looks for a waiting gone item with the same content as a new item in the root, and
// records the pair as a rename or move. It reports whether it did.
func (w *Watcher) pairNew(ctx context.Context, r Root, rp, disk string, isDir bool) bool {
	if len(w.gone) == 0 {
		return false
	}
	var fp string
	var size int64
	var files map[string]string
	var err error
	if isDir {
		if files, err = diskFiles(disk, w.s.Settings().Files.Ignore); err != nil {
			return false
		}
	} else if fp, size, err = fingerprintFile(disk); err != nil {
		return false
	}
	var best *goneItem
	for _, g := range w.gone {
		if g.root.ID != r.ID || g.rec.IsFolder != isDir || isWithin(rp, g.path) {
			continue
		}
		if isDir && !maps.Equal(g.files, files) || !isDir && (g.rec.Fingerprint != fp || g.rec.Size != size) {
			continue
		}
		// Of several candidates, prefer the one in the same folder (a rename), then the same name.
		if best == nil || parentRel(g.path) == parentRel(rp) || baseRel(g.path) == baseRel(rp) && parentRel(best.path) != parentRel(rp) {
			best = g
		}
	}
	if best == nil {
		return false
	}
	delete(w.gone, goneKey(r.ID, best.path))
	w.s.moveFoundOnDisk(ctx, r, best.path, rp, isDir, disk)
	return true
}

// moveFoundOnDisk records a rename or move the watcher found, and moves what belongs to the item.
func (s *Service) moveFoundOnDisk(ctx context.Context, r Root, from, to string, isDir bool, disk string) {
	if r.Kind == "shared" && isDir {
		s.stopWalls(filepath.Join(r.Folder, filepath.FromSlash(from)))
	}
	s.recordMove(ctx, r, from, to, isDir, disk, ownerOf(r, to), SourceWatcher)
	s.moveLocks(ctx, r, from, to)
	if err := s.Store.MovePaths(ctx, r.ID, from, to); err != nil {
		s.syncLogError("versions, drafts and grants did not follow a rename found on disk", "MID-20261207-11", "root", r.ID, "from", from, "to", to, "error", err)
	}
	if s.Logger != nil {
		s.Logger.Info("rename found on disk", "root", r.ID, "from", from, "to", to, "loc", "MID-20261207-14")
	}
}

// indexedFiles lists the files the index holds below a folder, with their fingerprints.
func (w *Watcher) indexedFiles(ctx context.Context, rootID int64, folder string) (map[string]string, error) {
	const page = 1000
	out := map[string]string{}
	after := ""
	for {
		recs, err := w.s.SyncData.ListFiles(ctx, rootID, folder, after, page)
		if err != nil {
			return nil, err
		}
		for _, f := range recs {
			if !f.IsFolder && strings.HasPrefix(f.Path, folder+"/") {
				out[strings.TrimPrefix(f.Path, folder+"/")] = f.Fingerprint
			}
		}
		if len(recs) < page {
			return out, nil
		}
		after = recs[len(recs)-1].Path
	}
}

// diskFiles lists the files below a folder on disk, with their fingerprints, skipping ignored
// names and links, as the index does.
func diskFiles(folder string, ignore []string) (map[string]string, error) {
	out := map[string]string{}
	err := filepath.WalkDir(folder, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == folder || d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if ignoredName(d.Name(), ignore) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		fp, _, ferr := fingerprintFile(p)
		if ferr != nil {
			return ferr
		}
		rel, _ := filepath.Rel(folder, p)
		out[filepath.ToSlash(rel)] = fp
		return nil
	})
	return out, err
}

package cloudfiles

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/chendingplano/shared/go/api/ApiTypes"
)

// Cleanup removes trash items older than trash_days (with their versions and drafts, unless an
// item exists again at that path), prunes versions, and deletes stored content no version uses.
func (s *Service) Cleanup(ctx context.Context, logger ApiTypes.JimoLogger) {
	if s.ready() != nil {
		return
	}
	cfg := s.Settings().Files
	now := s.now()
	expired, err := s.Store.ExpiredTrash(ctx, now.AddDate(0, 0, -cfg.TrashDays))
	if err != nil {
		logger.Error("file trash cleanup: list failed", "error", err, "loc", "MID-20261130-23")
		return
	}
	for _, item := range expired {
		root, ok, rerr := s.Store.GetRoot(ctx, item.RootID)
		if rerr != nil {
			continue
		}
		if ok {
			if exists, _, _ := statItem(diskPath(root.Folder, item.Path)); !exists {
				if derr := s.Store.DeletePathRecords(ctx, item.RootID, item.Path); derr != nil {
					logger.Error("file trash cleanup: records not removed", "root", item.RootID, "path", item.Path, "error", derr, "loc", "MID-20261130-34")
					continue
				}
			}
		}
		if ok && (root.Kind == "workspace" || root.Kind == "host") {
			_ = s.Store.PurgeWorkspace(ctx, item.RootID, item.Path)
		}
		if rmErr := os.RemoveAll(s.trashDir(item.RootID, item.ID)); rmErr != nil {
			logger.Error("file trash cleanup: content not removed", "trash_id", item.ID, "error", rmErr, "loc", "MID-20261130-43")
			continue
		}
		if derr := s.Store.DeleteTrash(ctx, item.ID); derr != nil {
			logger.Error("file trash cleanup: record not removed", "trash_id", item.ID, "error", derr, "loc", "MID-20261130-47")
			continue
		}
		logger.Info("file trash item removed for good", "trash_id", item.ID, "root", item.RootID, "path", item.Path)
		if ok && s.syncs(root) {
			s.event(ctx, origin{Source: SourceServer}, root, item.Path, EventPurge, "Removed for good from the trash after "+strconv.Itoa(cfg.TrashDays)+" days")
		}
	}
	s.MeasureWorkspaces(ctx, logger)
	s.pruneSync(ctx, logger, now, cfg.HistoryDays)
	if n := s.cleanUploads(now); n > 0 {
		logger.Info("stale sync uploads removed", "files", n)
	}
	pruned, err := s.Store.PruneVersions(ctx, now.AddDate(0, 0, -cfg.VersionDays), cfg.VersionMax)
	if err != nil {
		logger.Error("file version pruning failed", "error", err, "loc", "MID-20261130-62")
		return
	}
	if len(pruned) > 0 {
		logger.Info("file versions pruned", "count", len(pruned))
	}
	s.logPrunedVersions(ctx, pruned, cfg.VersionDays, cfg.VersionMax)
	roots, err := s.Store.ListRoots(ctx)
	if err != nil {
		return
	}
	for _, root := range roots {
		used, ferr := s.Store.Fingerprints(ctx, root.ID)
		if ferr != nil {
			continue
		}
		removed := 0
		_ = filepath.WalkDir(s.versionsDir(root.ID), func(p string, d os.DirEntry, werr error) error {
			if werr != nil || d.IsDir() {
				return nil
			}
			name := d.Name()
			old := false
			if info, ierr := d.Info(); ierr == nil {
				old = now.Sub(info.ModTime()) > time.Hour
			}
			// Content just written may belong to a version being recorded; leave it for an hour.
			if !used[name] && old {
				if os.Remove(p) == nil {
					removed++
				}
			}
			return nil
		})
		if removed > 0 {
			logger.Info("unused file version content removed", "root", root.ID, "count", removed)
		}
	}
}

// RunCleanup runs Cleanup every interval until ctx ends.
func (s *Service) RunCleanup(ctx context.Context, logger ApiTypes.JimoLogger, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	s.Cleanup(ctx, logger)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.Cleanup(ctx, logger)
		}
	}
}

// logPrunedVersions logs, per file in a synced root, how many of its older versions were removed.
func (s *Service) logPrunedVersions(ctx context.Context, pruned []Version, days, max int) {
	if s.SyncData == nil {
		return
	}
	type fileKey struct {
		root int64
		path string
	}
	counts := map[fileKey]int{}
	order := []fileKey{}
	for _, v := range pruned {
		k := fileKey{v.RootID, v.Path}
		if counts[k] == 0 {
			order = append(order, k)
		}
		counts[k]++
	}
	roots := map[int64]*Root{}
	for _, k := range order {
		if _, seen := roots[k.root]; !seen {
			roots[k.root] = nil
			if r, ok, _ := s.Store.GetRoot(ctx, k.root); ok {
				roots[k.root] = &r
			}
		}
		if r := roots[k.root]; r != nil && s.syncs(*r) {
			s.event(ctx, origin{Source: SourceServer}, *r, k.path, EventPurge, strconv.Itoa(counts[k])+
				" older versions removed (kept "+strconv.Itoa(days)+" days, at most "+strconv.Itoa(max)+")")
		}
	}
}

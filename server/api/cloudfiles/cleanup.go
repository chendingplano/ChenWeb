package cloudfiles

import (
	"context"
	"os"
	"path/filepath"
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
		logger.Error("file trash cleanup: list failed", "error", err, "loc", "MID-20261130-22")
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
					logger.Error("file trash cleanup: records not removed", "root", item.RootID, "path", item.Path, "error", derr, "loc", "MID-20261130-33")
					continue
				}
			}
		}
		if ok && (root.Kind == "workspace" || root.Kind == "host") {
			_ = s.Store.PurgeWorkspace(ctx, item.RootID, item.Path)
		}
		if rmErr := os.RemoveAll(s.trashDir(item.RootID, item.ID)); rmErr != nil {
			logger.Error("file trash cleanup: content not removed", "trash_id", item.ID, "error", rmErr, "loc", "MID-20261130-42")
			continue
		}
		if derr := s.Store.DeleteTrash(ctx, item.ID); derr != nil {
			logger.Error("file trash cleanup: record not removed", "trash_id", item.ID, "error", derr, "loc", "MID-20261130-46")
			continue
		}
		logger.Info("file trash item removed for good", "trash_id", item.ID, "root", item.RootID, "path", item.Path)
	}
	s.MeasureWorkspaces(ctx, logger)
	s.pruneSync(ctx, logger, now, cfg.HistoryDays)
	if n := s.cleanUploads(now); n > 0 {
		logger.Info("stale sync uploads removed", "files", n)
	}
	pruned, err := s.Store.PruneVersions(ctx, now.AddDate(0, 0, -cfg.VersionDays), cfg.VersionMax)
	if err != nil {
		logger.Error("file version pruning failed", "error", err, "loc", "MID-20261130-58")
		return
	}
	if pruned > 0 {
		logger.Info("file versions pruned", "count", pruned)
	}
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

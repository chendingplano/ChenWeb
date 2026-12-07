package cloudfiles

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	appconfig "github.com/chendingplano/deepdoc/server/cmd/config"
)

// Moves, deletes, folders, downloads, shared-folder choices and settings for devices (openspec
// cloud-file-sync-service). Every call applies the Explorer's rules; a move or delete of a file
// also carries the fingerprint the device last saw, so a stale request cannot discard a newer change.

// fingerprintCheck refuses a file whose content is no longer the one the device saw. Folders have
// no fingerprint and pass.
func fingerprintCheck(t *target, seen string) *apiError {
	if t.IsDir {
		return nil
	}
	current, _, err := fingerprintFile(t.Disk)
	if err != nil {
		return fail(500, "internal", "The file could not be read", "MID-20261207-25")
	}
	if current != seen {
		return fail(http.StatusConflict, "changed_meanwhile", "The server's copy changed since the device last synced it", "MID-20261207-28", "fingerprint", current)
	}
	return nil
}

// SyncMove moves or renames an item inside one space. Versions, drafts and grants follow it.
func (s *Service) SyncMove(ctx context.Context, c Caller, deviceID int64, space string, rootID int64, from, to, seen string) (*PutResult, *apiError) {
	res, err := s.syncMove(ctx, c, space, rootID, from, to, seen)
	if err != nil {
		s.putRefused(ctx, c, deviceID, Location{Space: space, RootID: rootID, Path: from}, err)
	}
	return res, err
}

func (s *Service) syncMove(ctx context.Context, c Caller, space string, rootID int64, from, to, seen string) (*PutResult, *apiError) {
	if err := s.syncReady(); err != nil {
		return nil, err
	}
	loc := Location{Space: space, RootID: rootID, Path: from}
	if err := syncSpace(loc); err != nil {
		return nil, err
	}
	t, err := s.resolve(ctx, c, loc)
	if err != nil {
		return nil, err
	}
	if err := need(t, LevelView); err != nil {
		return nil, err
	}
	if err := needExisting(t); err != nil {
		return nil, err
	}
	if t.Rel == "" {
		return nil, badRequest("top_fixed", "The top folder cannot be moved", "MID-20261207-61")
	}
	if changeLevel(c, t) < LevelEdit {
		return nil, fail(http.StatusForbidden, "not_allowed", "You may not move this item", "MID-20261207-64")
	}
	toRel, perr := CleanRelPath(to)
	if perr != nil {
		return nil, perr
	}
	if toRel == "" {
		return nil, badRequest("path_invalid", "Give the new path", "MID-20261207-71")
	}
	if toRel == t.Rel {
		return &PutResult{Location: t.Loc}, nil
	}
	if t.IsDir && isWithin(toRel, t.Rel) {
		return nil, badRequest("move_into_itself", "A folder cannot be moved into itself", "MID-20261207-77")
	}
	folder, err := s.folderTarget(ctx, c, Location{Space: space, RootID: rootID, Path: parentRel(toRel)})
	if err != nil {
		return nil, err
	}
	name := baseRel(toRel)
	if childLevel(c, folder, name, t.IsDir) < LevelEdit {
		return nil, fail(http.StatusForbidden, "not_allowed", "You may not put items here", "MID-20261207-85")
	}
	except := ""
	if parentRel(toRel) == parentRel(t.Rel) {
		except = baseRel(t.Rel) // a change of capitals only
	}
	if err := s.checkNewName(folder, name, except); err != nil {
		return nil, err
	}
	if t.IsDir {
		if err := ValidatePathLength(toRel+"/"+strings.Repeat("x", max(0, longestBelow(t.Disk)-1)), s.Settings().Files.PathMaxChars); err != nil {
			return nil, err
		}
	}
	newDisk := filepath.Join(folder.Disk, name)
	newRootPath := joinRel(folder.RootPath, name)
	unlock := s.lock(t.Disk)
	defer unlock()
	if err := fingerprintCheck(t, seen); err != nil {
		return nil, err
	}
	if err := s.checkWritable(ctx, c, t); err != nil {
		return nil, err
	}
	if rerr := os.Rename(t.Disk, newDisk); rerr != nil {
		return nil, fail(500, "internal", "The item could not be moved", "MID-20261207-10")
	}
	if t.Loc.Space == "shared" && t.IsDir {
		s.stopWalls(t.Disk)
	}
	s.recordMove(ctx, t.Root, t.RootPath, newRootPath, t.IsDir, newDisk, c.UserID, SourceDevice)
	if merr := s.Store.MovePaths(ctx, t.Root.ID, t.RootPath, newRootPath); merr != nil {
		return nil, fail(500, "internal", "The item was moved, but its history could not be moved", "MID-20261207-17")
	}
	res := &PutResult{Location: Location{Space: space, RootID: t.Loc.RootID, Path: toRel}}
	if !t.IsDir {
		res.Fingerprint = seen
		if info, serr := os.Stat(newDisk); serr == nil {
			res.Size = info.Size()
		}
	}
	return res, nil
}

// SyncDelete moves an item to the trash, refusing a file that changed since the device saw it.
func (s *Service) SyncDelete(ctx context.Context, c Caller, deviceID int64, loc Location, seen string) *apiError {
	err := s.syncDelete(ctx, c, loc, seen)
	if err != nil {
		s.putRefused(ctx, c, deviceID, loc, err)
	}
	return err
}

func (s *Service) syncDelete(ctx context.Context, c Caller, loc Location, seen string) *apiError {
	if err := s.syncReady(); err != nil {
		return err
	}
	if err := syncSpace(loc); err != nil {
		return err
	}
	return s.deleteChecked(ctx, c, loc, func(t *target) *apiError {
		if err := fingerprintCheck(t, seen); err != nil {
			return err
		}
		return s.checkWritable(ctx, c, t)
	})
}

// SyncFolder makes a folder; one that is already there is fine.
func (s *Service) SyncFolder(ctx context.Context, c Caller, loc Location) (*PutResult, *apiError) {
	if err := s.syncReady(); err != nil {
		return nil, err
	}
	if err := syncSpace(loc); err != nil {
		return nil, err
	}
	t, err := s.resolve(ctx, c, loc)
	if err != nil {
		return nil, err
	}
	if t.Rel == "" {
		return nil, badRequest("top_fixed", "The top folder is always there", "MID-20261207-66")
	}
	if t.Exists && t.IsDir && t.Level >= LevelView {
		return &PutResult{Location: t.Loc}, nil
	}
	if _, err := s.MakeFolder(ctx, c, Location{Space: loc.Space, RootID: loc.RootID, Path: parentRel(t.Rel)}, baseRel(t.Rel)); err != nil {
		return nil, err
	}
	return &PutResult{Location: t.Loc}, nil
}

// SyncDownload finds a file for a device to fetch and its fingerprint. Files whose names are not
// allowed or are ignored are not offered.
func (s *Service) SyncDownload(ctx context.Context, c Caller, loc Location) (string, os.FileInfo, string, *apiError) {
	if err := s.syncReady(); err != nil {
		return "", nil, "", err
	}
	if err := syncSpace(loc); err != nil {
		return "", nil, "", err
	}
	t, err := s.resolve(ctx, c, loc)
	if err != nil {
		return "", nil, "", err
	}
	if err := need(t, LevelView); err != nil {
		return "", nil, "", err
	}
	if err := needExisting(t); err != nil {
		return "", nil, "", err
	}
	if t.IsDir {
		return "", nil, "", badRequest("not_file", "This item is a folder", "MID-20261207-97")
	}
	if s.ignoredPath(t.RootPath) || s.notAllowedReason(t.Root, t.RootPath) != "" {
		return "", nil, "", fail(http.StatusNotFound, "not_synced", "This file is not synced", "MID-20261207-00")
	}
	fp := ""
	if rec, found, rerr := s.SyncData.GetFile(ctx, t.Root.ID, t.RootPath); rerr == nil && found &&
		rec.Size == t.Info.Size() && rec.ModifiedAt.Equal(t.Info.ModTime()) {
		fp = rec.Fingerprint
	} else {
		var ferr error
		if fp, _, ferr = fingerprintFile(t.Disk); ferr != nil {
			return "", nil, "", fail(500, "internal", "The file could not be read", "MID-20261207-09")
		}
	}
	return t.Disk, t.Info, fp, nil
}

// noteFetch records that a device fetched a file.
func (s *Service) noteFetch(ctx context.Context, c Caller, deviceID int64, loc Location) {
	if t, err := s.resolve(ctx, c, loc); err == nil {
		s.event(ctx, origin{UserID: c.UserID, DeviceID: deviceID, Source: SourceDevice}, t.Root, t.RootPath, EventFetch, "")
	}
}

// SharedFolder is one shared folder or file the caller sees at the Shared Files top level, with
// whether it syncs to the caller's computers.
type SharedFolder struct {
	Entry
	Sync     bool `json:"sync"`
	ReadOnly bool `json:"read_only"`
}

// SharedFolders lists the caller's shared folders with their sync choice; a folder without a choice
// follows shared_sync_default.
func (s *Service) SharedFolders(ctx context.Context, c Caller) ([]SharedFolder, *apiError) {
	if err := s.syncReady(); err != nil {
		return nil, err
	}
	entries, err := s.SharedTop(ctx, c)
	if err != nil {
		return nil, err
	}
	choices, cerr := s.SyncData.ListFolderChoices(ctx, c.UserID)
	if cerr != nil {
		return nil, fail(500, "internal", "Your sync choices could not be read", "MID-20261207-42")
	}
	type place struct {
		root int64
		path string
	}
	chosen := map[place]bool{}
	for _, ch := range choices {
		chosen[place{ch.RootID, ch.Path}] = ch.Enabled
	}
	def := s.Settings().Files.SharedSyncDefault != appconfig.SharedSyncNot
	out := []SharedFolder{}
	for _, e := range entries {
		on, ok := chosen[place{e.RootID, e.Path}]
		if !ok {
			on = def
		}
		out = append(out, SharedFolder{Entry: e, Sync: on, ReadOnly: ParseLevel(e.Level) < LevelEdit})
	}
	return out, nil
}

// SetSharedFolder records whether a shared folder syncs to the caller's computers, and tells the
// caller's devices to compare again.
func (s *Service) SetSharedFolder(ctx context.Context, c Caller, rootID int64, p string, on bool) (*SharedFolder, *apiError) {
	list, err := s.SharedFolders(ctx, c)
	if err != nil {
		return nil, err
	}
	for _, f := range list {
		if f.RootID == rootID && f.Path == p {
			if serr := s.SyncData.SetFolderChoice(ctx, c.UserID, FolderChoice{RootID: rootID, Path: p, Enabled: on}, s.now()); serr != nil {
				return nil, fail(500, "internal", "Your sync choice could not be saved", "MID-20261207-74")
			}
			s.Hub.Publish(Notice{Kind: NoticeResync, UserID: c.UserID, RootID: rootID})
			f.Sync = on
			return &f, nil
		}
	}
	return nil, fail(http.StatusNotFound, "not_found", "This item does not exist or is not shared with you", "MID-20261207-81")
}

// DeviceSettings are the settings devices follow, from [cloud_files].
type DeviceSettings struct {
	StableSeconds      int      `json:"stable_seconds"`
	FullScanMinutes    int      `json:"full_scan_minutes"`
	LockDefaultMinutes int      `json:"lock_default_minutes"`
	LockMaxHours       int      `json:"lock_max_hours"`
	LockWarningMinutes int      `json:"lock_warning_minutes"`
	NameMaxChars       int      `json:"name_max_chars"`
	PathMaxChars       int      `json:"path_max_chars"`
	SharedSyncDefault  string   `json:"shared_sync_default"`
	Ignore             []string `json:"ignore"`
}

// SyncSettings returns the settings devices follow.
func (s *Service) SyncSettings() (*DeviceSettings, *apiError) {
	if err := s.syncReady(); err != nil {
		return nil, err
	}
	f := s.Settings().Files
	ignore := f.Ignore
	if ignore == nil {
		ignore = []string{}
	}
	return &DeviceSettings{StableSeconds: f.StableSeconds, FullScanMinutes: f.FullScanMinutes, LockDefaultMinutes: f.LockDefaultMinutes,
		LockMaxHours: f.LockMaxHours, LockWarningMinutes: f.LockWarningMinutes, NameMaxChars: f.NameMaxChars, PathMaxChars: f.PathMaxChars,
		SharedSyncDefault: f.SharedSyncDefault, Ignore: ignore}, nil
}

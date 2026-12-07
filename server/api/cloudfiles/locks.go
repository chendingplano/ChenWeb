package cloudfiles

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/chendingplano/shared/go/api/ApiTypes"
)

// Locks on shared files (openspec cloud-file-sync-service, file-locks). A lock reserves a file in a
// shared root for one user for a time; others may still read it, but every change by anyone else is
// refused with 423. Locks end by themselves; a sweep releases them and warns holders shortly before.

// SourceServer marks history events the server made by itself, such as an expired lock.
const SourceServer = "server"

// SourceAdmin marks history events an administrator made in that role, such as Force release.
const SourceAdmin = "admin"

const lockSweepEvery = time.Minute

// LockView is a lock as a user or device sees it.
type LockView struct {
	ID         int64     `json:"id"`
	Space      string    `json:"space"`
	Root       int64     `json:"root"`
	Path       string    `json:"path"`
	Holder     string    `json:"holder"`
	HolderName string    `json:"holder_name"`
	Mine       bool      `json:"mine"`
	ExpiresAt  time.Time `json:"expires_at"`
	CreatedAt  time.Time `json:"created_at"`
}

func (s *Service) lockView(ctx context.Context, c Caller, l Lock, space string, root int64, rel string) LockView {
	return LockView{ID: l.ID, Space: space, Root: root, Path: rel, Holder: l.UserID, HolderName: s.holderName(ctx, l.UserID),
		Mine: l.UserID == c.UserID, ExpiresAt: l.ExpiresAt, CreatedAt: l.CreatedAt}
}

func (s *Service) holderName(ctx context.Context, userID string) string {
	if name := s.names(ctx, []string{userID})[userID]; name != "" {
		return name
	}
	return userID
}

// lockedError is the refusal of a change to a file another user has locked.
func (s *Service) lockedError(ctx context.Context, l Lock) *apiError {
	holder := s.holderName(ctx, l.UserID)
	until := l.ExpiresAt.UTC().Format(time.RFC3339)
	return fail(http.StatusLocked, "locked", "“"+baseRel(l.Path)+"” is locked by "+holder+" until "+until, "MID-20261207-54",
		"name", baseRel(l.Path), "holder", holder, "until", until)
}

// checkWritable refuses a change to a file that another user has locked, or to a folder holding
// such a file.
func (s *Service) checkWritable(ctx context.Context, c Caller, t *target) *apiError {
	if s.SyncData == nil || t.Root.Kind != "shared" {
		return nil
	}
	if t.IsDir {
		locks, err := s.SyncData.LocksInRoots(ctx, []int64{t.Root.ID}, s.now())
		if err != nil {
			return fail(500, "internal", "The folder's locks could not be read", "MID-20261207-67")
		}
		for _, l := range locks {
			if l.UserID != c.UserID && isWithin(l.Path, t.RootPath) {
				return s.lockedError(ctx, l)
			}
		}
		return nil
	}
	l, found, err := s.SyncData.ActiveLock(ctx, t.Root.ID, t.RootPath, s.now())
	if err != nil {
		return fail(500, "internal", "The file's lock could not be read", "MID-20261207-78")
	}
	if found && l.UserID != c.UserID {
		return s.lockedError(ctx, l)
	}
	return nil
}

// moveLocks keeps locks on an item that was renamed or moved.
func (s *Service) moveLocks(ctx context.Context, root Root, from, to string) {
	if s.SyncData == nil || root.Kind != "shared" {
		return
	}
	if err := s.SyncData.MoveLock(ctx, root.ID, from, to); err != nil {
		s.syncLogError("locks did not follow a move", "MID-20261207-92", "root", root.ID, "from", from, "to", to, "error", err)
	}
}

// endLocks releases the locks on an item that was deleted, and below it.
func (s *Service) endLocks(ctx context.Context, root Root, rootPath, by string) {
	if s.SyncData == nil || root.Kind != "shared" {
		return
	}
	now := s.now()
	locks, err := s.SyncData.LocksInRoots(ctx, []int64{root.ID}, now)
	if err != nil {
		s.syncLogError("locks of a deleted item not read", "MID-20261207-04", "root", root.ID, "path", rootPath, "error", err)
		return
	}
	for _, l := range locks {
		if !isWithin(l.Path, rootPath) {
			continue
		}
		if err := s.SyncData.ReleaseLock(ctx, l.ID, by, now); err != nil {
			s.syncLogError("lock of a deleted item not released", "MID-20261207-12", "lock", l.ID, "error", err)
			continue
		}
		s.event(ctx, origin{UserID: l.UserID, Source: SourceServer}, root, l.Path, EventUnlock, "The file was deleted")
		s.Hub.Publish(Notice{Kind: NoticeLock, RootID: root.ID, Path: l.Path, Detail: "deleted"})
	}
}

// lockTarget resolves a file that can carry a lock: an existing file in a shared root.
func (s *Service) lockTarget(ctx context.Context, c Caller, loc Location) (*target, *apiError) {
	if err := s.syncReady(); err != nil {
		return nil, err
	}
	if loc.Space != "shared" {
		return nil, badRequest("lock_shared_only", "Only files in shared folders can be locked", "MID-20261207-26")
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
	if t.IsDir {
		return nil, badRequest("lock_file_only", "Only files can be locked, not folders", "MID-20261207-39")
	}
	return t, nil
}

// lockDuration turns the minutes asked for into a lock time: 0 means lock_default_minutes, and no
// lock is longer than lock_max_hours.
func (s *Service) lockDuration(minutes int) (time.Duration, *apiError) {
	f := s.Settings().Files
	if minutes == 0 {
		minutes = f.LockDefaultMinutes
	}
	if minutes <= 0 {
		return 0, badRequest("lock_time_invalid", "The lock time is not valid", "MID-20261207-52")
	}
	if minutes > f.LockMaxHours*60 {
		h := strconv.Itoa(f.LockMaxHours)
		return 0, badRequest("lock_too_long", "A lock lasts at most "+h+" hours", "MID-20261207-56", "max_hours", h)
	}
	return time.Duration(minutes) * time.Minute, nil
}

func (s *Service) lockEvent(ctx context.Context, c Caller, t *target, kind, detail string) {
	s.event(ctx, s.originFor(ctx, c.UserID, SourceExplorer), t.Root, t.RootPath, kind, "")
	s.Hub.Publish(Notice{Kind: NoticeLock, RootID: t.Root.ID, Path: t.RootPath, Detail: detail})
	if s.Logger != nil {
		s.Logger.Info("file lock change", "user", c.UserID, "root", t.Root.ID, "path", t.RootPath, "action", detail, "loc", "MID-20261207-65")
	}
}

// LockFile locks a shared file the caller may edit. Locking a file the caller already holds sets
// its end anew, as Extend does.
func (s *Service) LockFile(ctx context.Context, c Caller, loc Location, minutes int) (*LockView, *apiError) {
	t, err := s.lockTarget(ctx, c, loc)
	if err != nil {
		return nil, err
	}
	if t.Level < LevelEdit {
		return nil, fail(http.StatusForbidden, "not_allowed", "You may not lock this file: you may only view it", "MID-20261207-77")
	}
	d, err := s.lockDuration(minutes)
	if err != nil {
		return nil, err
	}
	unlock := s.lock(t.Disk)
	defer unlock()
	now := s.now()
	current, found, rerr := s.SyncData.ActiveLock(ctx, t.Root.ID, t.RootPath, now)
	if rerr != nil {
		return nil, fail(500, "internal", "The file's lock could not be read", "MID-20261207-88")
	}
	if found {
		if current.UserID != c.UserID {
			return nil, s.lockedError(ctx, current)
		}
		return s.extend(ctx, c, t, current, d)
	}
	l, ierr := s.SyncData.InsertLock(ctx, Lock{RootID: t.Root.ID, Path: t.RootPath, UserID: c.UserID, ExpiresAt: now.Add(d)})
	if errors.Is(ierr, ErrLockHeld) {
		// An ended lock the sweep has not released yet: release it and try once more.
		s.releaseExpired(ctx, t.Root.ID, t.RootPath)
		l, ierr = s.SyncData.InsertLock(ctx, Lock{RootID: t.Root.ID, Path: t.RootPath, UserID: c.UserID, ExpiresAt: now.Add(d)})
	}
	if ierr != nil {
		s.syncLogError("lock not saved", "MID-20261207-03", "root", t.Root.ID, "path", t.RootPath, "error", ierr)
		return nil, fail(500, "internal", "The lock could not be saved", "MID-20261207-04")
	}
	s.lockEvent(ctx, c, t, EventLock, "locked")
	v := s.lockView(ctx, c, l, t.Loc.Space, t.Loc.RootID, t.Rel)
	return &v, nil
}

func (s *Service) releaseExpired(ctx context.Context, rootID int64, rootPath string) {
	expired, _, err := s.SyncData.DueLocks(ctx, s.now(), 0)
	if err != nil {
		return
	}
	for _, l := range expired {
		if l.RootID == rootID && l.Path == rootPath {
			_ = s.SyncData.ReleaseLock(ctx, l.ID, "expired", s.now())
		}
	}
}

func (s *Service) extend(ctx context.Context, c Caller, t *target, l Lock, d time.Duration) (*LockView, *apiError) {
	l.ExpiresAt = s.now().Add(d)
	if err := s.SyncData.ExtendLock(ctx, l.ID, l.ExpiresAt); err != nil {
		return nil, fail(500, "internal", "The lock could not be extended", "MID-20261207-26")
	}
	s.lockEvent(ctx, c, t, EventExtend, "extended")
	v := s.lockView(ctx, c, l, t.Loc.Space, t.Loc.RootID, t.Rel)
	return &v, nil
}

// ExtendLock sets the end of the caller's lock to the chosen time from now.
func (s *Service) ExtendLock(ctx context.Context, c Caller, loc Location, minutes int) (*LockView, *apiError) {
	t, err := s.lockTarget(ctx, c, loc)
	if err != nil {
		return nil, err
	}
	d, err := s.lockDuration(minutes)
	if err != nil {
		return nil, err
	}
	unlock := s.lock(t.Disk)
	defer unlock()
	l, err := s.heldLock(ctx, c, t)
	if err != nil {
		return nil, err
	}
	return s.extend(ctx, c, t, l, d)
}

// heldLock returns the caller's active lock on a file.
func (s *Service) heldLock(ctx context.Context, c Caller, t *target) (Lock, *apiError) {
	l, found, err := s.SyncData.ActiveLock(ctx, t.Root.ID, t.RootPath, s.now())
	if err != nil {
		return Lock{}, fail(500, "internal", "The file's lock could not be read", "MID-20261207-56")
	}
	if !found {
		return Lock{}, fail(http.StatusNotFound, "not_locked", "This file is not locked", "MID-20261207-59")
	}
	if l.UserID != c.UserID {
		return Lock{}, s.lockedError(ctx, l)
	}
	return l, nil
}

// UnlockFile ends the caller's lock.
func (s *Service) UnlockFile(ctx context.Context, c Caller, loc Location) *apiError {
	t, err := s.lockTarget(ctx, c, loc)
	if err != nil {
		return err
	}
	unlock := s.lock(t.Disk)
	defer unlock()
	l, err := s.heldLock(ctx, c, t)
	if err != nil {
		return err
	}
	if rerr := s.SyncData.ReleaseLock(ctx, l.ID, c.UserID, s.now()); rerr != nil {
		return fail(500, "internal", "The lock could not be ended", "MID-20261207-80")
	}
	s.lockEvent(ctx, c, t, EventUnlock, "unlocked")
	return nil
}

// locksBelow returns the active locks in a shared root's folder, keyed by path in the root.
func (s *Service) locksBelow(ctx context.Context, t *target) map[string]Lock {
	out := map[string]Lock{}
	if s.SyncData == nil || t.Root.Kind != "shared" {
		return out
	}
	locks, err := s.SyncData.LocksInRoots(ctx, []int64{t.Root.ID}, s.now())
	if err != nil {
		s.syncLogError("locks not read for a listing", "MID-20261207-94", "root", t.Root.ID, "error", err)
		return out
	}
	for _, l := range locks {
		if isWithin(l.Path, t.RootPath) {
			out[l.Path] = l
		}
	}
	return out
}

// SyncLocks lists the active locks on files a device's user may see, so the driver can make other
// users' locked files read-only.
func (s *Service) SyncLocks(ctx context.Context, c Caller) ([]LockView, *apiError) {
	if err := s.syncReady(); err != nil {
		return nil, err
	}
	v, err := s.syncViewFor(ctx, c)
	if err != nil {
		return nil, err
	}
	locks, lerr := s.SyncData.LocksInRoots(ctx, v.rootIDs(), s.now())
	if lerr != nil {
		return nil, fail(500, "internal", "The locks could not be read", "MID-20261207-17")
	}
	out := []LockView{}
	for _, l := range locks {
		if space, root, rel, ok := v.locate(l.RootID, l.Path, false); ok {
			out = append(out, s.lockView(ctx, c, l, space, root, rel))
		}
	}
	return out, nil
}

// SweepLocks releases ended locks and warns holders whose lock ends within lock_warning_minutes.
func (s *Service) SweepLocks(ctx context.Context, logger ApiTypes.JimoLogger) {
	if s.SyncData == nil || s.ready() != nil {
		return
	}
	now := s.now()
	warn := time.Duration(s.Settings().Files.LockWarningMinutes) * time.Minute
	expired, warning, err := s.SyncData.DueLocks(ctx, now, warn)
	if err != nil {
		logger.Error("lock sweep: locks not read", "error", err, "loc", "MID-20261207-37")
		return
	}
	for _, l := range expired {
		if err := s.SyncData.ReleaseLock(ctx, l.ID, "expired", now); err != nil {
			logger.Error("lock sweep: lock not released", "lock", l.ID, "error", err, "loc", "MID-20261207-42")
			continue
		}
		if root, ok, _ := s.Store.GetRoot(ctx, l.RootID); ok {
			s.event(ctx, origin{UserID: l.UserID, Source: SourceServer}, root, l.Path, EventUnlock, "The lock ended")
		}
		s.Hub.Publish(Notice{Kind: NoticeLock, RootID: l.RootID, Path: l.Path, Detail: "expired"})
		logger.Info("file lock ended", "lock", l.ID, "user", l.UserID, "root", l.RootID, "path", l.Path)
	}
	for _, l := range warning {
		if err := s.SyncData.MarkLockWarned(ctx, l.ID); err != nil {
			logger.Error("lock sweep: warning not marked", "lock", l.ID, "error", err, "loc", "MID-20261207-53")
			continue
		}
		s.Hub.Publish(Notice{Kind: NoticeLock, RootID: l.RootID, Path: l.Path, UserID: l.UserID, Detail: "ending"})
		logger.Info("file lock ends soon", "lock", l.ID, "user", l.UserID, "root", l.RootID, "path", l.Path, "expires_at", l.ExpiresAt)
	}
}

// RunLockSweep runs SweepLocks every minute until ctx ends.
func (s *Service) RunLockSweep(ctx context.Context, logger ApiTypes.JimoLogger) {
	ticker := time.NewTicker(lockSweepEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.SweepLocks(ctx, logger)
		}
	}
}

// AdminLock is an active lock as the administrator's list shows it.
type AdminLock struct {
	ID         int64     `json:"id"`
	RootID     int64     `json:"root_id"`
	RootName   string    `json:"root_name"`
	Path       string    `json:"path"`
	Holder     string    `json:"holder"`
	HolderName string    `json:"holder_name"`
	ExpiresAt  time.Time `json:"expires_at"`
	CreatedAt  time.Time `json:"created_at"`
}

// AdminLocks lists every active lock. It gives no access to the files.
func (s *Service) AdminLocks(ctx context.Context) ([]AdminLock, *apiError) {
	if err := s.syncReady(); err != nil {
		return nil, err
	}
	locks, err := s.SyncData.ListActiveLocks(ctx, s.now())
	if err != nil {
		return nil, fail(500, "internal", "The locks could not be read", "MID-20261207-94")
	}
	ids := []string{}
	for _, l := range locks {
		ids = append(ids, l.UserID)
	}
	names := s.names(ctx, ids)
	rootNames := map[int64]string{}
	out := []AdminLock{}
	for _, l := range locks {
		if _, seen := rootNames[l.RootID]; !seen {
			if r, ok, _ := s.Store.GetRoot(ctx, l.RootID); ok {
				rootNames[l.RootID] = r.Name
			}
		}
		out = append(out, AdminLock{ID: l.ID, RootID: l.RootID, RootName: rootNames[l.RootID], Path: l.Path, Holder: l.UserID,
			HolderName: names[l.UserID], ExpiresAt: l.ExpiresAt, CreatedAt: l.CreatedAt})
	}
	return out, nil
}

// ForceRelease ends someone's lock. Only administrators may; the holder is told through the
// history and the event stream, and nothing else about the file changes.
func (s *Service) ForceRelease(ctx context.Context, admin Caller, id int64) *apiError {
	if err := s.syncReady(); err != nil {
		return err
	}
	if !admin.Admin {
		return fail(http.StatusForbidden, "admin_only", "Only administrators may release someone's lock", "MID-20261207-22")
	}
	locks, err := s.SyncData.ListActiveLocks(ctx, s.now())
	if err != nil {
		return fail(500, "internal", "The locks could not be read", "MID-20261207-26")
	}
	for _, l := range locks {
		if l.ID != id {
			continue
		}
		if rerr := s.SyncData.ReleaseLock(ctx, l.ID, admin.UserID, s.now()); rerr != nil {
			return fail(500, "internal", "The lock could not be released", "MID-20261207-33")
		}
		if root, ok, _ := s.Store.GetRoot(ctx, l.RootID); ok {
			s.event(ctx, origin{UserID: l.UserID, Source: SourceAdmin}, root, l.Path, EventForce,
				"Released by an administrator, "+s.holderName(ctx, admin.UserID))
		}
		s.Hub.Publish(Notice{Kind: NoticeLock, RootID: l.RootID, Path: l.Path, Detail: "released"})
		if s.Logger != nil {
			s.Logger.Info("file lock force-released", "admin", admin.UserID, "lock", l.ID, "holder", l.UserID, "root", l.RootID, "path", l.Path, "loc", "MID-20261207-41")
		}
		return nil
	}
	return fail(http.StatusNotFound, "not_found", "This lock does not exist or has ended", "MID-20261207-45")
}

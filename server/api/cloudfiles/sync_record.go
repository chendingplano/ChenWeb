package cloudfiles

import (
	"context"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/chendingplano/shared/go/api/ApiTypes"
)

// The recorder (openspec cloud-file-sync-service, design decision 3). Every writer of files in a
// user or shared root calls it after the change is on disk: the file service's own paths, the
// sync API and the root watcher. It updates the index (kb.files), appends to the change log,
// writes a history event and wakes the event streams. It is idempotent: a put that matches the
// index records nothing, so a change that is reported twice is announced once.
//
// A failure here never fails the write that was already made on disk; it is logged, and the
// reconcile scan of the watcher repairs the index.

// Kinds of sync history events (kb.file_sync_events.kind).
const (
	EventCreate     = "create"
	EventSend       = "send"
	EventView       = "view"
	EventDownload   = "download"
	EventRename     = "rename"
	EventPurge      = "purge"
	EventKeep       = "keep"
	EventUnkeep     = "unkeep"
	EventShare      = "share"
	EventUnshare    = "unshare"
	EventFetch      = "fetch"
	EventMove       = "move"
	EventDelete     = "delete"
	EventRestore    = "restore"
	EventConflict   = "conflict"
	EventRefused    = "refused"
	EventLock       = "lock"
	EventExtend     = "extend"
	EventUnlock     = "unlock"
	EventForce      = "force_release"
	EventSignIn     = "sign_in"
	EventDeviceGone = "device_removed"
	SourceDevice    = "device"
	SourceExplorer  = "explorer"
	SourceWatcher   = "watcher"
	maxReasonChars  = 300
)

type originKey struct{}

// origin says who made a change. For a change found by the file watch, the Chat session it is
// attributed to, if any, and how sure that is.
type origin struct {
	UserID      string
	DeviceID    int64
	Source      string
	Assistant   string
	SessionID   string
	Attribution string
	Reason      string // why it is attributed so, or which sessions could have made it
}

// withDevice marks a context as belonging to a device's request, so that everything recorded
// below it names the device.
func withDevice(ctx context.Context, deviceID int64) context.Context {
	return context.WithValue(ctx, originKey{}, deviceID)
}

func (s *Service) originFor(ctx context.Context, userID, source string) origin {
	o := origin{UserID: userID, Source: source}
	if id, ok := ctx.Value(originKey{}).(int64); ok && id != 0 {
		o.DeviceID, o.Source = id, SourceDevice
	}
	return o
}

// versionEventSource maps a version's source to the history's source.
func versionEventSource(versionSource string) string {
	switch versionSource {
	case "device":
		return SourceDevice
	case "server":
		return SourceWatcher
	}
	return SourceExplorer
}

func (s *Service) syncLogError(msg, loc string, kv ...any) {
	if s.Logger != nil {
		s.Logger.Error(msg, append(kv, "loc", loc)...)
	}
}

// syncs reports whether files in the root are synced to devices: user and shared roots are,
// workspaces and host roots are not.
func (s *Service) syncs(root Root) bool {
	return s.SyncData != nil && (root.Kind == "user" || root.Kind == "shared")
}

// ignoredName reports whether a name is never synced: it starts with a dot or matches the ignore list.
func ignoredName(name string, patterns []string) bool {
	if strings.HasPrefix(name, ".") {
		return true
	}
	lower := strings.ToLower(name)
	for _, p := range patterns {
		if ok, _ := path.Match(strings.ToLower(p), lower); ok {
			return true
		}
	}
	return false
}

// ignoredPath reports whether any part of a path inside a root is ignored.
func (s *Service) ignoredPath(rootPath string) bool {
	patterns := s.Settings().Files.Ignore
	for _, part := range strings.Split(rootPath, "/") {
		if ignoredName(part, patterns) {
			return true
		}
	}
	return false
}

// userRelative returns the part of a root path that the naming rules apply to: in a user root
// the first part is the user's own folder, named by the user ID.
func userRelative(root Root, rootPath string) string {
	if root.Kind != "user" {
		return rootPath
	}
	if i := strings.IndexByte(rootPath, '/'); i >= 0 {
		return rootPath[i+1:]
	}
	return ""
}

// notAllowedReason returns why a path breaks the naming rules, or "".
func (s *Service) notAllowedReason(root Root, rootPath string) string {
	rel := userRelative(root, rootPath)
	if rel == "" {
		return ""
	}
	cfg := s.Settings().Files
	for _, part := range strings.Split(rel, "/") {
		if err := ValidateName(part, cfg.NameMaxChars); err != nil {
			return plainReason(err.Msg)
		}
	}
	if err := ValidatePathLength(rel, cfg.PathMaxChars); err != nil {
		return plainReason(err.Msg)
	}
	return ""
}

// plainReason removes the message ID from a refusal's text.
func plainReason(msg string) string {
	if i := strings.LastIndex(msg, " (MID-"); i >= 0 {
		msg = msg[:i]
	}
	if len([]rune(msg)) > maxReasonChars {
		msg = string([]rune(msg)[:maxReasonChars])
	}
	return msg
}

func (s *Service) event(ctx context.Context, o origin, root Root, p, kind, reason string) {
	s.logEvent(ctx, o, root, SyncEvent{Path: p, Kind: kind, Reason: reason})
}

// logEvent writes an entry of the activity log; who and how come from the origin.
func (s *Service) logEvent(ctx context.Context, o origin, root Root, e SyncEvent) {
	e.UserID, e.DeviceID, e.RootID, e.Source = o.UserID, o.DeviceID, root.ID, o.Source
	e.Assistant, e.SessionID, e.Attribution = o.Assistant, o.SessionID, o.Attribution
	if e.Reason == "" {
		e.Reason = o.Reason
	}
	if _, err := s.SyncData.InsertEvent(ctx, e); err != nil {
		s.syncLogError("sync history event not recorded", "MID-20261206-83", "root", root.ID, "path", e.Path, "kind", e.Kind, "error", err)
	}
}

type restoreKey struct{}

// asRestore marks a context as restoring an item (from the trash or an older version), so the
// history calls it a restore rather than a send.
func asRestore(ctx context.Context) context.Context {
	return context.WithValue(ctx, restoreKey{}, true)
}

// putKind names a put: a restore, a new item (not in the index before) or a change.
func putKind(ctx context.Context, isNew bool) string {
	if r, _ := ctx.Value(restoreKey{}).(bool); r {
		return EventRestore
	}
	if isNew {
		return EventCreate
	}
	return EventSend
}

// moveKind names a move within one folder a rename.
func moveKind(from, to string) string {
	if parentRel(from) == parentRel(to) {
		return EventRename
	}
	return EventMove
}

// changedWhileLocked returns the holder of an active lock on the item, or on a file below a
// folder, when the server's file watch found the change. Every other writer is refused while
// someone else holds the lock, but an assistant writes to disk directly. A change attributed to the
// holder's own Chat session is not marked; one whose writer is not known is.
func (s *Service) changedWhileLocked(ctx context.Context, o origin, root Root, rootPath string) string {
	if (o.Source != SourceWatcher && o.Source != SourceAssistant) || root.Kind != "shared" {
		return ""
	}
	locks, err := s.SyncData.LocksInRoots(ctx, []int64{root.ID}, s.now())
	if err != nil {
		s.syncLogError("locks not read for the sync history", "MID-20261207-24", "root", root.ID, "path", rootPath, "error", err)
		return ""
	}
	for _, l := range locks {
		if isWithin(l.Path, rootPath) && !(o.Source == SourceAssistant && o.UserID == l.UserID) {
			return l.UserID
		}
	}
	return ""
}

func (s *Service) announce(c Change) {
	s.Hub.Publish(Notice{Kind: NoticeChange, Cursor: c.ID, RootID: c.RootID})
}

// recordPut records that the file or folder at rootPath is now on disk as it is.
func (s *Service) recordPut(ctx context.Context, root Root, rootPath string, isFolder bool, disk, userID, source string) {
	if !s.syncs(root) || rootPath == "" || s.ignoredPath(rootPath) {
		return
	}
	if root.Kind == "user" && userRelative(root, rootPath) == "" {
		return // a user's own folder is the top of their Cloud Files, not an item in it
	}
	o := s.attributed(ctx, s.originFor(ctx, userID, source), root, rootPath)
	info, err := os.Stat(disk)
	if err != nil {
		return // gone again; its removal is recorded by whoever removed it
	}
	var fp string
	var size int64
	if !isFolder {
		if fp, size, err = fingerprintFile(disk); err != nil {
			s.syncLogError("file could not be fingerprinted for the sync index", "MID-20261206-56", "root", root.ID, "path", rootPath, "error", err)
			return
		}
	}
	reason := s.notAllowedReason(root, rootPath)
	old, found, err := s.SyncData.GetFile(ctx, root.ID, rootPath)
	if err != nil {
		s.syncLogError("sync index could not be read", "MID-20261206-63", "root", root.ID, "path", rootPath, "error", err)
		return
	}
	if found && old.IsFolder == isFolder && old.Fingerprint == fp && old.NotAllowedReason == reason {
		return
	}
	rec := FileRec{RootID: root.ID, Path: rootPath, IsFolder: isFolder, Fingerprint: fp, Size: size, ModifiedAt: info.ModTime(), NotAllowedReason: reason}
	if err := s.SyncData.UpsertFile(ctx, rec); err != nil {
		s.syncLogError("sync index could not be written", "MID-20261206-71", "root", root.ID, "path", rootPath, "error", err)
		return
	}
	if reason != "" {
		s.event(ctx, o, root, rootPath, EventRefused, "Not synced: name not allowed. "+reason)
		return
	}
	ch, err := s.SyncData.AppendChange(ctx, Change{RootID: root.ID, Path: rootPath, Kind: ChangePut, IsFolder: isFolder, Fingerprint: fp, Size: size, DeviceID: o.DeviceID, UserID: userID})
	if err != nil {
		s.syncLogError("sync change could not be logged", "MID-20261206-80", "root", root.ID, "path", rootPath, "error", err)
		return
	}
	s.logEvent(ctx, o, root, SyncEvent{Path: rootPath, Kind: putKind(ctx, !found), LockedBy: s.changedWhileLocked(ctx, o, root, rootPath)})
	s.announce(ch)
}

// recordTree records a folder on disk and everything below it, skipping ignored names.
func (s *Service) recordTree(ctx context.Context, root Root, rootPath, disk, userID, source string) {
	if !s.syncs(root) {
		return
	}
	patterns := s.Settings().Files.Ignore
	_ = filepath.WalkDir(disk, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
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
		sub := ""
		if rel != "." {
			sub = filepath.ToSlash(rel)
		}
		s.recordPut(ctx, root, joinRel(rootPath, sub), d.IsDir(), p, userID, source)
		return nil
	})
}

// recordDelete records that the file or folder at rootPath was removed. A path the index does
// not know records nothing: no device was offered it.
func (s *Service) recordDelete(ctx context.Context, root Root, rootPath string, userID, source string) {
	if !s.syncs(root) || rootPath == "" {
		return
	}
	o := s.attributed(ctx, s.originFor(ctx, userID, source), root, rootPath)
	lockedBy := s.changedWhileLocked(ctx, o, root, rootPath)
	if o.Source == SourceWatcher {
		// A delete through the file service ends the item's locks itself; one the watch found ends
		// them here, after the delete is recorded with the mark.
		defer s.endLocks(ctx, root, rootPath, "deleted")
	}
	old, found, err := s.SyncData.GetFile(ctx, root.ID, rootPath)
	if err != nil {
		s.syncLogError("sync index could not be read", "MID-20261206-31", "root", root.ID, "path", rootPath, "error", err)
		return
	}
	if !found {
		return
	}
	if err := s.SyncData.DeleteFiles(ctx, root.ID, rootPath); err != nil {
		s.syncLogError("sync index could not be updated", "MID-20261206-38", "root", root.ID, "path", rootPath, "error", err)
		return
	}
	if old.NotAllowedReason != "" {
		return // never offered to a device
	}
	ch, err := s.SyncData.AppendChange(ctx, Change{RootID: root.ID, Path: rootPath, Kind: ChangeDelete, IsFolder: old.IsFolder, DeviceID: o.DeviceID, UserID: userID})
	if err != nil {
		s.syncLogError("sync change could not be logged", "MID-20261206-46", "root", root.ID, "path", rootPath, "error", err)
		return
	}
	s.logEvent(ctx, o, root, SyncEvent{Path: rootPath, Kind: EventDelete, LockedBy: lockedBy})
	s.announce(ch)
}

// recordMove records a rename or move. When the old path was not in the index, or was never
// offered to devices (a name that broke the rules), the new path is recorded as new.
func (s *Service) recordMove(ctx context.Context, root Root, from, to string, isFolder bool, disk, userID, source string) {
	if !s.syncs(root) || from == "" || to == "" {
		return
	}
	o := s.attributed(ctx, s.originFor(ctx, userID, source), root, to)
	old, found, err := s.SyncData.GetFile(ctx, root.ID, from)
	if err != nil {
		s.syncLogError("sync index could not be read", "MID-20261206-62", "root", root.ID, "path", from, "error", err)
		return
	}
	if !found || old.NotAllowedReason != "" {
		if found {
			_ = s.SyncData.DeleteFiles(ctx, root.ID, from)
		}
		if isFolder {
			s.recordTree(ctx, root, to, disk, userID, source)
		} else {
			s.recordPut(ctx, root, to, false, disk, userID, source)
		}
		return
	}
	if err := s.SyncData.MoveFiles(ctx, root.ID, from, to); err != nil {
		s.syncLogError("sync index could not be updated", "MID-20261206-77", "root", root.ID, "path", from, "error", err)
		return
	}
	ch, err := s.SyncData.AppendChange(ctx, Change{RootID: root.ID, Path: to, OldPath: from, Kind: ChangeMove, IsFolder: isFolder, Fingerprint: old.Fingerprint, Size: old.Size, DeviceID: o.DeviceID, UserID: userID})
	if err != nil {
		s.syncLogError("sync change could not be logged", "MID-20261206-82", "root", root.ID, "path", to, "error", err)
		return
	}
	s.logEvent(ctx, o, root, SyncEvent{Path: to, OldPath: from, Kind: moveKind(from, to)})
	s.announce(ch)
}

// pruneSync removes change log rows and history older than history_days, and sign-in codes a
// day after they expired. A device whose cursor falls behind the oldest kept change lists the
// tree again.
func (s *Service) pruneSync(ctx context.Context, logger ApiTypes.JimoLogger, now time.Time, historyDays int) {
	if s.SyncData == nil {
		return
	}
	cutoff := now.AddDate(0, 0, -historyDays)
	if n, err := s.SyncData.PruneChanges(ctx, cutoff); err != nil {
		logger.Error("sync change log pruning failed", "error", err, "loc", "MID-20261206-98")
	} else if n > 0 {
		logger.Info("sync change log pruned", "count", n)
	}
	if n, err := s.SyncData.PruneEvents(ctx, cutoff); err != nil {
		logger.Error("sync history pruning failed", "error", err, "loc", "MID-20261206-03")
	} else if n > 0 {
		logger.Info("sync history pruned", "count", n)
	}
	if _, err := s.SyncData.PruneCodes(ctx, now.AddDate(0, 0, -1)); err != nil {
		logger.Error("sync sign-in code pruning failed", "error", err, "loc", "MID-20261206-08")
	}
}

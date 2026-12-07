package cloudfiles

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"time"
)

// What a device may read of the index and the change log (openspec cloud-file-sync-service).
// Visibility is judged by the grants at the time of the request, so a grant change needs no
// rewriting of the log.

const (
	defaultSyncPage = 200
	maxSyncPage     = 500
)

// ChangeView is one change as a device sees it, in the Explorer's terms: a space ("cloud" or
// "shared"), the shared root's ID (0 for cloud) and a path inside the space.
type ChangeView struct {
	ID          int64     `json:"id"`
	Space       string    `json:"space"`
	Root        int64     `json:"root"`
	Path        string    `json:"path"`
	OldPath     string    `json:"old_path,omitempty"`
	Kind        string    `json:"kind"`
	IsFolder    bool      `json:"is_folder"`
	Fingerprint string    `json:"fingerprint,omitempty"`
	Size        int64     `json:"size"`
	DeviceID    int64     `json:"device_id,omitempty"`
	At          time.Time `json:"at"`
}

// ChangesResult is a page of changes. Cursor is where the device continues from; More is true
// when the page was full.
type ChangesResult struct {
	Cursor  int64        `json:"cursor"`
	More    bool         `json:"more"`
	Changes []ChangeView `json:"changes"`
}

// TreeEntry is one file or folder of the tree listing.
type TreeEntry struct {
	Path        string    `json:"path"`
	IsFolder    bool      `json:"is_folder"`
	Fingerprint string    `json:"fingerprint,omitempty"`
	Size        int64     `json:"size"`
	ModifiedAt  time.Time `json:"modified_at"`
}

// TreeResult is a page of the tree. Cursor is the newest change at the time the listing began, so
// a device that lists the tree and then reads changes from Cursor misses nothing. Next is the
// path to continue after, "" at the end.
type TreeResult struct {
	Cursor  int64       `json:"cursor"`
	Space   string      `json:"space"`
	Root    int64       `json:"root"`
	Entries []TreeEntry `json:"entries"`
	Next    string      `json:"next,omitempty"`
}

// syncView is what one caller may see of the synced roots.
type syncView struct {
	caller Caller
	cloud  *Root
	shared map[int64]sharedRoot
}

type sharedRoot struct {
	Root   Root
	Grants []Grant
}

func (s *Service) syncReady() *apiError {
	if err := s.ready(); err != nil {
		return err
	}
	if s.SyncData == nil {
		return fail(http.StatusServiceUnavailable, "sync_off", "File sync is not set up on this server", "MID-20261206-81")
	}
	return nil
}

// syncViewFor finds the roots the caller may read: their own user root and every shared root
// with a grant to them.
func (s *Service) syncViewFor(ctx context.Context, c Caller) (*syncView, *apiError) {
	v := &syncView{caller: c, shared: map[int64]sharedRoot{}}
	root, ok, err := s.Store.CloudRoot(ctx, c.UserID)
	if err != nil {
		return nil, fail(500, "internal", "Cloud Files could not be read", "MID-20261206-92")
	}
	if ok {
		v.cloud = &root
	}
	grants, err := s.Store.GrantsForCaller(ctx, c.UserID, c.Roles)
	if err != nil {
		return nil, fail(500, "internal", "The shared folders could not be read", "MID-20261206-99")
	}
	for _, g := range grants {
		sr, seen := v.shared[g.RootID]
		if !seen {
			r, found, rerr := s.Store.GetRoot(ctx, g.RootID)
			if rerr != nil {
				return nil, fail(500, "internal", "The shared folders could not be read", "MID-20261206-06")
			}
			if !found || r.Kind != "shared" {
				continue
			}
			sr.Root = r
		}
		sr.Grants = append(sr.Grants, g)
		v.shared[g.RootID] = sr
	}
	return v, nil
}

func (v *syncView) rootIDs() []int64 {
	ids := []int64{}
	if v.cloud != nil {
		ids = append(ids, v.cloud.ID)
	}
	for id := range v.shared {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

// locate turns a path in a root into a space and a path inside it, if the caller may see it.
func (v *syncView) locate(rootID int64, rootPath string, isFolder bool) (space string, root int64, rel string, ok bool) {
	if v.cloud != nil && rootID == v.cloud.ID {
		prefix := v.caller.UserID + "/"
		if !strings.HasPrefix(rootPath, prefix) {
			return "", 0, "", false
		}
		return "cloud", 0, strings.TrimPrefix(rootPath, prefix), true
	}
	sr, found := v.shared[rootID]
	if !found || LevelFor(v.caller, sr.Grants, rootPath, isFolder) < LevelView {
		return "", 0, "", false
	}
	return "shared", rootID, rootPath, true
}

// newestChange returns the newest change ID kept, or 0.
func (s *Service) newestChange(ctx context.Context) (oldest, newest int64, err *apiError) {
	lo, hi, ok, rerr := s.SyncData.ChangeRange(ctx)
	if rerr != nil {
		return 0, 0, fail(500, "internal", "The change log could not be read", "MID-20261206-51")
	}
	if !ok {
		return 0, 0, nil
	}
	return lo, hi, nil
}

// SyncChanges returns the changes after a cursor in the folders the caller may see. A cursor
// older than the oldest kept change, or newer than the newest, is refused with 410 so the device
// lists the tree instead.
func (s *Service) SyncChanges(ctx context.Context, c Caller, cursor int64, limit int) (*ChangesResult, *apiError) {
	if err := s.syncReady(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = defaultSyncPage
	}
	limit = min(limit, maxSyncPage)
	// Read the newest ID first: a change logged while the page is read is then found next time.
	oldest, newest, err := s.newestChange(ctx)
	if err != nil {
		return nil, err
	}
	if newest > 0 && (cursor+1 < oldest || cursor > newest) {
		return nil, fail(http.StatusGone, "resync", "The device's cursor is too old; list the tree again", "MID-20261206-76")
	}
	v, err := s.syncViewFor(ctx, c)
	if err != nil {
		return nil, err
	}
	raw, rerr := s.SyncData.ChangesAfter(ctx, v.rootIDs(), cursor, limit)
	if rerr != nil {
		return nil, fail(500, "internal", "The changes could not be read", "MID-20261206-84")
	}
	out := &ChangesResult{Cursor: cursor, Changes: []ChangeView{}}
	if len(raw) > 0 {
		out.Cursor = raw[len(raw)-1].ID
	}
	if len(raw) == limit {
		out.More = true
	} else if newest > out.Cursor {
		out.Cursor = newest
	}
	for _, ch := range raw {
		if cv, ok := v.view(ch); ok {
			out.Changes = append(out.Changes, cv)
		}
	}
	return out, nil
}

// view shows a change to the caller: a move into or out of what they may see is shown as a put
// or a delete.
func (v *syncView) view(ch Change) (ChangeView, bool) {
	cv := ChangeView{ID: ch.ID, Kind: ch.Kind, IsFolder: ch.IsFolder, Fingerprint: ch.Fingerprint, Size: ch.Size, DeviceID: ch.DeviceID, At: ch.CreatedAt}
	space, root, rel, ok := v.locate(ch.RootID, ch.Path, ch.IsFolder)
	cv.Space, cv.Root, cv.Path = space, root, rel
	if ch.Kind != ChangeMove {
		return cv, ok
	}
	oSpace, oRoot, oRel, oOK := v.locate(ch.RootID, ch.OldPath, ch.IsFolder)
	switch {
	case ok && oOK:
		cv.OldPath = oRel
	case ok:
		cv.Kind = ChangePut
	case oOK:
		cv.Kind, cv.Space, cv.Root, cv.Path, cv.Fingerprint, cv.Size = ChangeDelete, oSpace, oRoot, oRel, "", 0
		return cv, true
	}
	return cv, ok
}

// SyncTree lists the synced files below a folder, in path order, for a device that has no usable
// cursor. Entries whose names break the naming rules are left out.
func (s *Service) SyncTree(ctx context.Context, c Caller, loc Location, after string, limit int) (*TreeResult, *apiError) {
	if err := s.syncReady(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = defaultSyncPage
	}
	limit = min(limit, maxSyncPage)
	rel, perr := CleanRelPath(loc.Path)
	if perr != nil {
		return nil, perr
	}
	if after != "" {
		if after, perr = CleanRelPath(after); perr != nil {
			return nil, perr
		}
	}
	_, newest, err := s.newestChange(ctx)
	if err != nil {
		return nil, err
	}
	v, err := s.syncViewFor(ctx, c)
	if err != nil {
		return nil, err
	}
	var rootID int64
	var prefix, afterPath string
	switch loc.Space {
	case "cloud":
		if v.cloud == nil {
			return nil, fail(http.StatusServiceUnavailable, "cloud_not_set_up", "Cloud Files are not set up: there is no user file root", "MID-20261206-57")
		}
		rootID, prefix = v.cloud.ID, joinRel(c.UserID, rel)
		if after != "" {
			afterPath = joinRel(c.UserID, after)
		}
	case "shared":
		sr, ok := v.shared[loc.RootID]
		if !ok {
			return nil, fail(http.StatusNotFound, "not_found", "This item does not exist or is not shared with you", "MID-20261206-66")
		}
		rootID, prefix, afterPath = sr.Root.ID, rel, after
	default:
		return nil, badRequest("space_invalid", "The place must be cloud or shared", "MID-20261206-70")
	}
	raw, lerr := s.SyncData.ListFiles(ctx, rootID, prefix, afterPath, limit)
	if lerr != nil {
		return nil, fail(500, "internal", "The file index could not be read", "MID-20261206-74")
	}
	out := &TreeResult{Cursor: newest, Space: loc.Space, Root: loc.RootID, Entries: []TreeEntry{}}
	for _, f := range raw {
		if f.NotAllowedReason != "" {
			continue
		}
		if _, _, rp, ok := v.locate(rootID, f.Path, f.IsFolder); ok {
			out.Entries = append(out.Entries, TreeEntry{Path: rp, IsFolder: f.IsFolder, Fingerprint: f.Fingerprint, Size: f.Size, ModifiedAt: f.ModifiedAt})
		}
	}
	if len(raw) == limit {
		_, _, out.Next, _ = v.locateAny(rootID, raw[len(raw)-1].Path)
	}
	return out, nil
}

// locateAny is locate for a path whose visibility does not matter, used for paging.
func (v *syncView) locateAny(rootID int64, rootPath string) (space string, root int64, rel string, ok bool) {
	if v.cloud != nil && rootID == v.cloud.ID {
		return "cloud", 0, strings.TrimPrefix(rootPath, v.caller.UserID+"/"), true
	}
	return "shared", rootID, rootPath, true
}

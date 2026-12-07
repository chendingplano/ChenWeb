package cloudfiles

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/labstack/echo/v4"
)

// Sync history (openspec cloud-file-sync-service, file-sync-history). Every send, fetch, move,
// delete, restore, conflict, refusal, lock change and device sign-in or removal is a row of
// kb.file_sync_events, kept history_days. A user reads the history of a file they may see, from
// everyone, or their own history across all their devices and the Explorer.

const (
	historyDefaultLimit = 100
	historyMaxLimit     = 500
	// trailMax bounds how many entries one file's history walk reads; the log is pruned after
	// history_days, so a file rarely has more.
	trailMax   = 5000
	trailBatch = 500
)

// HistoryEvent is one history event as a user sees it.
type HistoryEvent struct {
	ID       int64  `json:"id"`
	Kind     string `json:"kind"`
	Source   string `json:"source"`
	Reason   string `json:"reason,omitempty"`
	Space    string `json:"space,omitempty"`
	Root     int64  `json:"root,omitempty"`
	RootName string `json:"root_name,omitempty"`
	Path     string `json:"path,omitempty"`
	OldPath  string `json:"old_path,omitempty"`
	UserID   string `json:"user_id,omitempty"`
	UserName string `json:"user_name,omitempty"`
	Mine     bool   `json:"mine"`
	// The device is named only when it is one of the caller's own; someone else's shows as a
	// synced computer (source "device").
	DeviceID     int64  `json:"device_id,omitempty"`
	DeviceName   string `json:"device_name,omitempty"`
	LockedBy     string `json:"locked_by,omitempty"`
	LockedByName string `json:"locked_by_name,omitempty"`
	// A change found by the file watch: the Chat assistant and session it is attributed to (the
	// session only to its owner) and how sure that is (exact, likely or unknown).
	Assistant   string    `json:"assistant,omitempty"`
	SessionID   string    `json:"session_id,omitempty"`
	Attribution string    `json:"attribution,omitempty"`
	At          time.Time `json:"at"`
}

// HistoryPage is a page of history, newest first. NextBefore, when not 0, asks for the next page.
type HistoryPage struct {
	Events     []HistoryEvent `json:"events"`
	NextBefore int64          `json:"next_before,omitempty"`
}

func historyLimit(limit int) int {
	if limit <= 0 {
		return historyDefaultLimit
	}
	return min(limit, historyMaxLimit)
}

// FileHistory lists the events on a file or folder the caller may see, from every user, device and
// assistant, following it back through its renames and moves (and those of the folders above it)
// to its creation. A path the caller may not see is answered as not found, administrators
// included. The item need not exist any more, so a deleted file's history can still be read;
// items outside synced roots (workspaces, host roots) have none. Entries from a time when the
// item was in a folder the caller may not see keep their kind and time but not the path.
func (s *Service) FileHistory(ctx context.Context, c Caller, loc Location, before int64, limit int) (*HistoryPage, *apiError) {
	if err := s.syncReady(); err != nil {
		return nil, err
	}
	t, err := s.resolve(ctx, c, loc)
	if err != nil {
		return nil, err
	}
	if err := need(t, LevelView); err != nil {
		return nil, err
	}
	if !s.syncs(t.Root) {
		return &HistoryPage{Events: []HistoryEvent{}}, nil
	}
	v, err := s.syncViewFor(ctx, c)
	if err != nil {
		return nil, err
	}
	trail, rerr := s.fileTrail(ctx, t.Root.ID, t.RootPath)
	if rerr != nil {
		s.syncLogError("file history not read", "MID-20261207-93", "root", t.Root.ID, "path", t.RootPath, "error", rerr)
		return nil, fail(500, "internal", "The file's history could not be read", "MID-20261207-94")
	}
	limit = historyLimit(limit)
	raw := []SyncEvent{}
	for _, e := range trail {
		if (before <= 0 || e.ID < before) && len(raw) < limit {
			raw = append(raw, e)
		}
	}
	return s.historyPage(ctx, c, raw, limit, func(rootID int64, p string) (string, int64, string, bool) {
		return v.locate(rootID, p, false)
	}), nil
}

// fileTrail walks a file's history backwards from its newest entry: entries at its path; at a
// rename or move into the path, on under the old path; at a rename or move of a folder above it,
// on under the folder's old path; a delete followed by a restore carries on; its creation ends it.
func (s *Service) fileTrail(ctx context.Context, rootID int64, rootPath string) ([]SyncEvent, error) {
	out := []SyncEvent{}
	cur, before := rootPath, int64(0)
	for len(out) < trailMax {
		batch, err := s.SyncData.TrailEvents(ctx, rootID, cur, before, trailBatch)
		if err != nil {
			return nil, err
		}
		switched := false
		for _, e := range batch {
			before = e.ID
			out = append(out, e)
			moved := e.Kind == EventRename || e.Kind == EventMove
			if e.Path == cur {
				if e.Kind == EventCreate {
					return out, nil
				}
				if moved && e.OldPath != "" {
					cur, switched = e.OldPath, true
					break
				}
				continue
			}
			// A rename or move of a folder above the path.
			if moved && e.OldPath != "" {
				cur, switched = e.OldPath+cur[len(e.Path):], true
				break
			}
		}
		if !switched && len(batch) < trailBatch {
			break
		}
	}
	return out, nil
}

// UserHistory lists the caller's own events: their actions from every device, the Explorer and
// their Chat sessions, their sign-ins and device removals, what happened to their locks, and
// changes found on files they had locked.
func (s *Service) UserHistory(ctx context.Context, c Caller, before int64, limit int) (*HistoryPage, *apiError) {
	if err := s.syncReady(); err != nil {
		return nil, err
	}
	v, err := s.syncViewFor(ctx, c)
	if err != nil {
		return nil, err
	}
	limit = historyLimit(limit)
	raw, rerr := s.SyncData.UserEvents(ctx, c.UserID, before, limit)
	if rerr != nil {
		s.syncLogError("user history not read", "MID-20261207-61", "user", c.UserID, "error", rerr)
		return nil, fail(500, "internal", "Your sync history could not be read", "MID-20261207-62")
	}
	// The caller's own events name paths they acted on, so they are shown even where the caller's
	// access has since ended.
	return s.historyPage(ctx, c, raw, limit, v.locateAny), nil
}

// historyPage turns log rows into what the caller sees; place gives the space and path inside it
// for a path in a root, and false when the caller may not see it.
func (s *Service) historyPage(ctx context.Context, c Caller, raw []SyncEvent, limit int, place func(int64, string) (string, int64, string, bool)) *HistoryPage {
	ids := []string{}
	for _, e := range raw {
		for _, id := range []string{e.UserID, e.LockedBy} {
			if id != "" {
				ids = append(ids, id)
			}
		}
	}
	names := s.names(ctx, ids)
	devices := map[int64]string{}
	if own, err := s.SyncData.ListDevices(ctx, c.UserID); err == nil {
		for _, d := range own {
			devices[d.ID] = d.Name
		}
	} else {
		s.syncLogError("devices not read for the sync history", "MID-20261207-87", "user", c.UserID, "error", err)
	}
	rootNames := map[int64]string{}
	page := &HistoryPage{Events: []HistoryEvent{}}
	for _, e := range raw {
		h := HistoryEvent{ID: e.ID, Kind: e.Kind, Source: e.Source, Reason: e.Reason, UserID: e.UserID, UserName: names[e.UserID],
			Mine: e.UserID != "" && e.UserID == c.UserID, LockedBy: e.LockedBy, LockedByName: names[e.LockedBy],
			Assistant: e.Assistant, Attribution: e.Attribution, At: e.CreatedAt}
		if h.Mine {
			h.SessionID = e.SessionID // a session is named only to its owner
		}
		if e.RootID != 0 {
			var seen bool
			if h.Space, h.Root, h.Path, seen = place(e.RootID, e.Path); !seen {
				h.Path = ""
			}
			if e.OldPath != "" {
				if _, _, old, ok := place(e.RootID, e.OldPath); ok {
					h.OldPath = old
				}
			}
		}
		if h.Space == "shared" {
			if _, seen := rootNames[h.Root]; !seen {
				if r, ok, _ := s.Store.GetRoot(ctx, h.Root); ok {
					rootNames[h.Root] = r.Name
				}
			}
			h.RootName = rootNames[h.Root]
		}
		if name, own := devices[e.DeviceID]; own {
			h.DeviceID, h.DeviceName = e.DeviceID, name
		}
		page.Events = append(page.Events, h)
	}
	if len(raw) == limit {
		page.NextBefore = raw[len(raw)-1].ID
	}
	return page
}

// viewOnceEvery is how long repeated views of a file by the same user are logged as one.
const viewOnceEvery = 10 * time.Minute

// logRead logs that the caller viewed or downloaded a file in a synced root. Views of the same
// file (and the same older version, named by reason) by the same user within viewOnceEvery are
// logged once; the memory of them is lost at a restart.
func (s *Service) logRead(ctx context.Context, c Caller, t *target, download bool, reason string) {
	if !s.syncs(t.Root) {
		return
	}
	kind := EventDownload
	if !download {
		kind = EventView
		key := c.UserID + "\x00" + strconv.FormatInt(t.Root.ID, 10) + "\x00" + t.RootPath + "\x00" + reason
		now := s.now()
		if last, ok := s.seenViews.Load(key); ok && now.Sub(last.(time.Time)) < viewOnceEvery {
			return
		}
		s.seenViews.Store(key, now)
		if s.viewSweep.Add(1)%1000 == 0 {
			s.seenViews.Range(func(k, v any) bool {
				if now.Sub(v.(time.Time)) >= viewOnceEvery {
					s.seenViews.Delete(k)
				}
				return true
			})
		}
	}
	s.event(ctx, s.originFor(ctx, c.UserID, SourceExplorer), t.Root, t.RootPath, kind, reason)
}

// historyQuery reads the paging parameters before and limit; a missing or bad value means the
// default.
func historyQuery(c echo.Context) (before int64, limit int) {
	before, _ = strconv.ParseInt(c.QueryParam("before"), 10, 64)
	limit, _ = strconv.Atoi(c.QueryParam("limit"))
	return before, limit
}

// trashContent answers GET /files/trash/:id/content[?download=1]: a deleted file, read-only.
func (h *Handler) trashContent(c echo.Context) error {
	caller, done, ok := h.session(c, "MID-20261207-69")
	if !ok {
		return nil
	}
	defer done()
	id, err := pathID(c)
	if err != nil {
		return h.refuse(c, caller, "trash-content", err)
	}
	download := c.QueryParam("download") == "1"
	disk, name, err := h.Service.TrashFile(c.Request().Context(), caller, id, download)
	if err != nil {
		return h.refuse(c, caller, "trash-content", err)
	}
	return serveFile(c, disk, name, download, "")
}

// fileHistory answers GET /files/history/file?space=&root=&path=&before=&limit=.
func (h *Handler) fileHistory(c echo.Context) error {
	caller, done, ok := h.session(c, "MID-20261207-88")
	if !ok {
		return nil
	}
	defer done()
	before, limit := historyQuery(c)
	page, err := h.Service.FileHistory(c.Request().Context(), caller, queryLocation(c), before, limit)
	if err != nil {
		return h.refuse(c, caller, "file-history", err)
	}
	return c.JSON(http.StatusOK, page)
}

// userHistory answers GET /files/history/mine?before=&limit=.
func (h *Handler) userHistory(c echo.Context) error {
	caller, done, ok := h.session(c, "MID-20261207-03")
	if !ok {
		return nil
	}
	defer done()
	before, limit := historyQuery(c)
	page, err := h.Service.UserHistory(c.Request().Context(), caller, before, limit)
	if err != nil {
		return h.refuse(c, caller, "user-history", err)
	}
	return c.JSON(http.StatusOK, page)
}

// fileHistory answers GET /sync/history/file?space=&root=&path=&before=&limit=.
func (h *SyncHandler) fileHistory(c echo.Context) error {
	caller, _, ok := h.Auth(c)
	if !ok {
		return nil
	}
	before, limit := historyQuery(c)
	page, err := h.Service.FileHistory(c.Request().Context(), caller, queryLocation(c), before, limit)
	if err != nil {
		return h.refuse(c, caller, "file-history", err)
	}
	return c.JSON(http.StatusOK, page)
}

// userHistory answers GET /sync/history/mine?before=&limit=: the user's history across all their
// devices, for the driver's page.
func (h *SyncHandler) userHistory(c echo.Context) error {
	caller, _, ok := h.Auth(c)
	if !ok {
		return nil
	}
	before, limit := historyQuery(c)
	page, err := h.Service.UserHistory(c.Request().Context(), caller, before, limit)
	if err != nil {
		return h.refuse(c, caller, "user-history", err)
	}
	return c.JSON(http.StatusOK, page)
}

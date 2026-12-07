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
	UserID   string `json:"user_id,omitempty"`
	UserName string `json:"user_name,omitempty"`
	Mine     bool   `json:"mine"`
	// The device is named only when it is one of the caller's own; someone else's shows as a
	// synced computer (source "device").
	DeviceID     int64     `json:"device_id,omitempty"`
	DeviceName   string    `json:"device_name,omitempty"`
	LockedBy     string    `json:"locked_by,omitempty"`
	LockedByName string    `json:"locked_by_name,omitempty"`
	At           time.Time `json:"at"`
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

// FileHistory lists the events on a file or folder the caller may see, from every user and device.
// A path the caller may not see is answered as not found, administrators included. The item need
// not exist any more, so a deleted file's history can still be read; items outside synced roots
// (workspaces, host roots) have none.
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
	limit = historyLimit(limit)
	raw, rerr := s.SyncData.FileEvents(ctx, t.Root.ID, t.RootPath, before, limit)
	if rerr != nil {
		s.syncLogError("file history not read", "MID-20261207-78", "root", t.Root.ID, "path", t.RootPath, "error", rerr)
		return nil, fail(500, "internal", "The file's history could not be read", "MID-20261207-79")
	}
	return s.historyPage(ctx, c, raw, limit, func(SyncEvent) (string, int64, string) {
		return t.Loc.Space, t.Loc.RootID, t.Rel
	}), nil
}

// UserHistory lists the caller's own events: their sends, fetches and other actions from every
// device and the Explorer, their sign-ins and device removals, and what happened to their locks.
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
		s.syncLogError("user history not read", "MID-20261207-99", "user", c.UserID, "error", rerr)
		return nil, fail(500, "internal", "Your sync history could not be read", "MID-20261207-00")
	}
	// The caller's own events name paths they acted on, so they are shown even where the caller's
	// access has since ended.
	return s.historyPage(ctx, c, raw, limit, func(e SyncEvent) (string, int64, string) {
		if e.RootID == 0 {
			return "", 0, ""
		}
		space, root, rel, _ := v.locateAny(e.RootID, e.Path)
		return space, root, rel
	}), nil
}

func (s *Service) historyPage(ctx context.Context, c Caller, raw []SyncEvent, limit int, place func(SyncEvent) (string, int64, string)) *HistoryPage {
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
		s.syncLogError("devices not read for the sync history", "MID-20261207-29", "user", c.UserID, "error", err)
	}
	rootNames := map[int64]string{}
	page := &HistoryPage{Events: []HistoryEvent{}}
	for _, e := range raw {
		h := HistoryEvent{ID: e.ID, Kind: e.Kind, Source: e.Source, Reason: e.Reason, UserID: e.UserID, UserName: names[e.UserID],
			Mine: e.UserID != "" && e.UserID == c.UserID, LockedBy: e.LockedBy, LockedByName: names[e.LockedBy], At: e.CreatedAt}
		h.Space, h.Root, h.Path = place(e)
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

// historyQuery reads the paging parameters before and limit; a missing or bad value means the
// default.
func historyQuery(c echo.Context) (before int64, limit int) {
	before, _ = strconv.ParseInt(c.QueryParam("before"), 10, 64)
	limit, _ = strconv.Atoi(c.QueryParam("limit"))
	return before, limit
}

// fileHistory answers GET /files/history/file?space=&root=&path=&before=&limit=.
func (h *Handler) fileHistory(c echo.Context) error {
	caller, done, ok := h.session(c, "MID-20261207-66")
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
	caller, done, ok := h.session(c, "MID-20261207-81")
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

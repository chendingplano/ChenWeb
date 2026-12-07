package cloudfiles

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/labstack/echo/v4"
)

// The event stream (openspec cloud-file-sync-service): GET /sync/events keeps a connection open and
// tells the device that something happened, never what a file holds. A device answers a "change"
// by reading /changes from its cursor and a "resync" by listing the tree. The stream opens with the
// settings, so a device that reconnects after a restart learns changed values.

const heartbeatEvery = 25 * time.Second

// deviceKnown reports whether the user's device still exists.
func (s *Service) deviceKnown(ctx context.Context, userID string, id int64) bool {
	list, err := s.SyncData.ListDevices(ctx, userID)
	if err != nil {
		return true // a database hiccup does not end the stream; the next request is checked again
	}
	return slices.ContainsFunc(list, func(d Device) bool { return d.ID == id })
}

func sendEvent(c echo.Context, kind string, data any) error {
	b, _ := json.Marshal(data)
	if _, err := fmt.Fprintf(c.Response(), "event: %s\ndata: %s\n\n", kind, b); err != nil {
		return err
	}
	c.Response().Flush()
	return nil
}

// events answers GET /sync/events?cursor=N.
func (h *SyncHandler) events(c echo.Context) error {
	caller, deviceID, ok := h.Auth(c)
	if !ok {
		return nil
	}
	s := h.Service
	ctx := c.Request().Context()
	cursor, perr := intParam(c, "cursor")
	if perr != nil {
		return h.refuse(c, caller, "events", perr)
	}
	settings, err := s.SyncSettings()
	if err != nil {
		return h.refuse(c, caller, "events", err)
	}
	view, err := s.syncViewFor(ctx, caller)
	if err != nil {
		return h.refuse(c, caller, "events", err)
	}
	_, newest, err := s.newestChange(ctx)
	if err != nil {
		return h.refuse(c, caller, "events", err)
	}
	notices, stop := s.Hub.Subscribe()
	defer stop()
	c.Response().Header().Set(echo.HeaderContentType, "text/event-stream; charset=utf-8")
	c.Response().Header().Set(echo.HeaderCacheControl, "no-store")
	c.Response().Header().Set("X-Accel-Buffering", "no")
	c.Response().WriteHeader(http.StatusOK)
	h.Logger.Info("sync event stream opened", "user", caller.UserID, "device", deviceID, "cursor", cursor)
	defer h.Logger.Info("sync event stream closed", "user", caller.UserID, "device", deviceID)
	if sendEvent(c, NoticeSettings, settings) != nil {
		return nil
	}
	if newest > cursor && sendEvent(c, NoticeChange, map[string]int64{"cursor": newest}) != nil {
		return nil
	}
	every := h.Heartbeat
	if every <= 0 {
		every = heartbeatEvery
	}
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		var werr error
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if !s.deviceKnown(ctx, caller.UserID, deviceID) {
				_ = sendEvent(c, "revoked", map[string]any{})
				return nil
			}
			werr = sendEvent(c, "heartbeat", map[string]string{"at": s.now().UTC().Format(time.RFC3339)})
		case n := <-notices:
			switch n.Kind {
			case NoticeChange:
				if slices.Contains(view.rootIDs(), n.RootID) {
					werr = sendEvent(c, NoticeChange, map[string]int64{"cursor": n.Cursor})
				}
			case NoticeLock:
				if n.UserID != "" && n.UserID != caller.UserID {
					continue
				}
				if space, root, rel, seen := view.locate(n.RootID, n.Path, false); seen {
					werr = sendEvent(c, NoticeLock, map[string]any{"space": space, "root": root, "path": rel, "detail": n.Detail})
				}
			case NoticeSettings:
				if fresh, serr := s.SyncSettings(); serr == nil {
					werr = sendEvent(c, NoticeSettings, fresh)
				}
			case NoticeResync:
				if n.UserID != "" && n.UserID != caller.UserID {
					continue
				}
				fresh, verr := s.syncViewFor(ctx, caller)
				if verr != nil {
					continue
				}
				relevant := n.UserID == caller.UserID || slices.Contains(view.rootIDs(), n.RootID) || slices.Contains(fresh.rootIDs(), n.RootID)
				view = fresh
				if relevant {
					werr = sendEvent(c, NoticeResync, map[string]any{})
				}
			case NoticeDeviceRemoved:
				if n.DeviceID == deviceID {
					_ = sendEvent(c, "revoked", map[string]any{})
					return nil
				}
			}
		}
		if werr != nil {
			return nil
		}
	}
}

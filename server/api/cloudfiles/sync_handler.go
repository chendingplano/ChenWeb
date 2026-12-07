package cloudfiles

import (
	"net/http"
	"strconv"

	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/labstack/echo/v4"
)

// SyncHandler serves the sync API to devices under /api/v1/sync (openspec cloud-file-sync-service).
// Devices do not use the browser's session: Auth identifies the caller from the device key.
type SyncHandler struct {
	Service *Service
	Logger  ApiTypes.JimoLogger
	// Auth identifies the caller of a device request and the device's ID. When it cannot, it has
	// written the response itself and returns false.
	Auth func(c echo.Context) (caller Caller, deviceID int64, ok bool)
}

// RegisterSyncRoutes adds the device routes to the /sync group.
func RegisterSyncRoutes(g *echo.Group, h *SyncHandler) {
	g.GET("/changes", h.changes)
	g.GET("/tree", h.tree)
}

func (h *SyncHandler) refuse(c echo.Context, caller Caller, action string, e *apiError) error {
	h.Logger.Warn("sync request refused", "user", caller.UserID, "action", action, "code", e.Code,
		"reason", e.Msg, "query", c.Request().URL.RawQuery, "loc", e.Loc)
	return c.JSON(e.Status, e)
}

func intParam(c echo.Context, name string) (int64, *apiError) {
	v := c.QueryParam(name)
	if v == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 0 {
		return 0, badRequest("param_invalid", "The "+name+" is not valid", "MID-20261206-40", "param", name)
	}
	return n, nil
}

// changes answers GET /sync/changes?cursor=N&limit=M.
func (h *SyncHandler) changes(c echo.Context) error {
	caller, deviceID, ok := h.Auth(c)
	if !ok {
		return nil
	}
	c.Response().Header().Set("Cache-Control", "no-store")
	cursor, perr := intParam(c, "cursor")
	if perr != nil {
		return h.refuse(c, caller, "changes", perr)
	}
	limit, perr := intParam(c, "limit")
	if perr != nil {
		return h.refuse(c, caller, "changes", perr)
	}
	res, err := h.Service.SyncChanges(withDevice(c.Request().Context(), deviceID), caller, cursor, int(limit))
	if err != nil {
		return h.refuse(c, caller, "changes", err)
	}
	h.Logger.Debug("sync changes read", "user", caller.UserID, "device", deviceID, "cursor", cursor, "count", len(res.Changes), "next", res.Cursor)
	return c.JSON(http.StatusOK, res)
}

// tree answers GET /sync/tree?space=&root=&path=&after=&limit=.
func (h *SyncHandler) tree(c echo.Context) error {
	caller, deviceID, ok := h.Auth(c)
	if !ok {
		return nil
	}
	c.Response().Header().Set("Cache-Control", "no-store")
	limit, perr := intParam(c, "limit")
	if perr != nil {
		return h.refuse(c, caller, "tree", perr)
	}
	loc := queryLocation(c)
	res, err := h.Service.SyncTree(withDevice(c.Request().Context(), deviceID), caller, loc, c.QueryParam("after"), int(limit))
	if err != nil {
		return h.refuse(c, caller, "tree", err)
	}
	h.Logger.Debug("sync tree read", "user", caller.UserID, "device", deviceID, "space", loc.Space, "root", loc.RootID, "path", loc.Path, "count", len(res.Entries))
	return c.JSON(http.StatusOK, res)
}

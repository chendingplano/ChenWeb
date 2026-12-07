package cloudfiles

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/labstack/echo/v4"
)

// SyncHandler serves the sync API to devices under /api/v1/sync (openspec cloud-file-sync-service).
// Devices do not use the browser's session: Auth identifies the caller from the device key.
type SyncHandler struct {
	Service *Service
	Logger  ApiTypes.JimoLogger
	// Users reads a user's current account, and ValidRoles the configured roles, so a device's
	// caller has its user's roles of now.
	Users      func(id string) (*ApiTypes.UserInfo, error)
	ValidRoles func() []string
	// Auth identifies the caller of a device request and the device's ID. When it cannot, it has
	// written the response itself and returns false. Nil means DeviceAuth; tests replace it.
	Auth func(c echo.Context) (caller Caller, deviceID int64, ok bool)
}

// RegisterSyncRoutes adds the device routes to the /sync group. The group must not use the
// browser's session middleware: /token is open, and the others check the device key.
func RegisterSyncRoutes(g *echo.Group, h *SyncHandler) {
	if h.Auth == nil {
		h.Auth = h.DeviceAuth
	}
	g.POST("/token", h.token)
	g.GET("/changes", h.changes)
	g.GET("/tree", h.tree)
}

// DeviceAuth identifies a device from "Authorization: Bearer sfk_…". A key is never read from the
// URL. The caller is built from the user's current account.
func (h *SyncHandler) DeviceAuth(c echo.Context) (Caller, int64, bool) {
	c.Response().Header().Set("Cache-Control", "no-store")
	ctx := c.Request().Context()
	key, _ := strings.CutPrefix(c.Request().Header.Get("Authorization"), "Bearer ")
	d, err := h.Service.DeviceForKey(ctx, strings.TrimSpace(key))
	if err != nil {
		_ = h.refuse(c, Caller{}, "device-key", err)
		return Caller{}, 0, false
	}
	var user *ApiTypes.UserInfo
	if h.Users != nil {
		u, lerr := h.Users(d.UserID)
		if lerr != nil {
			h.Logger.Warn("device user not read", "user", d.UserID, "device", d.ID, "error", lerr, "loc", "MID-20261207-52")
		}
		user = u
	}
	valid := []string{}
	if h.ValidRoles != nil {
		valid = h.ValidRoles()
	}
	caller, err := h.Service.CallerForDevice(ctx, d, user, valid)
	if err != nil {
		_ = h.refuse(c, Caller{UserID: d.UserID}, "device-key", err)
		return Caller{}, 0, false
	}
	return caller, d.ID, true
}

// token answers POST /sync/token {code, verifier, device_name, os} with a new device key.
func (h *SyncHandler) token(c echo.Context) error {
	c.Response().Header().Set("Cache-Control", "no-store")
	var req struct {
		Code       string `json:"code"`
		Verifier   string `json:"verifier"`
		DeviceName string `json:"device_name"`
		OS         string `json:"os"`
	}
	if err := readJSON(c, &req, 4096); err != nil {
		return h.refuse(c, Caller{}, "token", err)
	}
	res, err := h.Service.ExchangeCode(c.Request().Context(), req.Code, req.Verifier, req.DeviceName, req.OS)
	if err != nil {
		return h.refuse(c, Caller{}, "token", err)
	}
	return c.JSON(http.StatusOK, res)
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
		return 0, badRequest("param_invalid", "The "+name+" is not valid", "MID-20261206-00", "param", name)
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

package cloudfiles

import (
	"context"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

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
	// Heartbeat is how often the event stream sends a heartbeat; 0 means 25 seconds.
	Heartbeat time.Duration
}

// RegisterSyncRoutes adds the device routes to the /sync group. The group must not use the
// browser's session middleware: /token, /login and /driver/* are open, and the others check the
// device key.
func RegisterSyncRoutes(g *echo.Group, h *SyncHandler) {
	if h.Auth == nil {
		h.Auth = h.DeviceAuth
	}
	g.POST("/token", h.token)
	g.POST("/login", h.passwordLogin)
	g.DELETE("/device", h.removeSelf)
	g.GET("/driver/releases", h.driverReleases)
	g.GET("/driver/files/:name", h.driverFile)
	g.GET("/driver/latest/:platform", h.driverLatest)
	g.GET("/changes", h.changes)
	g.GET("/tree", h.tree)
	g.GET("/events", h.events)
	g.POST("/uploads", h.beginUpload)
	g.HEAD("/uploads/:id", h.uploadOffset)
	g.PATCH("/uploads/:id", h.appendUpload)
	g.POST("/uploads/:id/commit", h.commitUpload)
	g.GET("/files", h.download)
	g.DELETE("/files", h.deleteFile)
	g.POST("/move", h.move)
	g.POST("/folders", h.folder)
	g.GET("/shared-folders", h.sharedFolders)
	g.PUT("/shared-folders", h.setSharedFolder)
	g.GET("/settings", h.settings)
	g.GET("/locks", h.locks)
	g.POST("/lock", h.lock)
	g.POST("/lock/extend", h.extendLock)
	g.POST("/unlock", h.unlock)
	g.GET("/history/file", h.fileHistory)
	g.GET("/history/mine", h.userHistory)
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
			h.Logger.Warn("device user not read", "user", d.UserID, "device", d.ID, "error", lerr, "loc", "MID-20261207-75")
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

// passwordLogin answers POST /sync/login {identifier, password, device_name, os} with a new
// device key. The password is passed on to the identity service and never logged.
func (h *SyncHandler) passwordLogin(c echo.Context) error {
	c.Response().Header().Set("Cache-Control", "no-store")
	var req struct {
		Identifier string `json:"identifier"`
		Password   string `json:"password"`
		DeviceName string `json:"device_name"`
		OS         string `json:"os"`
	}
	if err := readJSON(c, &req, 8192); err != nil {
		return h.refuse(c, Caller{}, "password-login", err)
	}
	// RealIP trusts the proxy's X-Forwarded-For; a faked one only weakens the per-address limit,
	// not the per-email one.
	res, err := h.Service.PasswordSignIn(c.Request().Context(), req.Identifier, req.Password, req.DeviceName, req.OS, c.RealIP())
	if err != nil {
		return h.refuse(c, Caller{}, "password-login", err)
	}
	return c.JSON(http.StatusOK, res)
}

// removeSelf answers DELETE /sync/device: the calling device removes itself (semos-sync logout).
func (h *SyncHandler) removeSelf(c echo.Context) error {
	caller, deviceID, ok := h.Auth(c)
	if !ok {
		return nil
	}
	if err := h.Service.RemoveDevice(c.Request().Context(), caller, deviceID); err != nil {
		return h.refuse(c, caller, "remove-self", err)
	}
	h.Logger.Info("sync device removed itself", "user", caller.UserID, "device", deviceID)
	return c.JSON(http.StatusOK, map[string]bool{"ok": true})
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
		return 0, badRequest("param_invalid", "The "+name+" is not valid", "MID-20261206-23", "param", name)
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

// deviceCtx marks the request's context as the device's, so everything recorded names the device.
func deviceCtx(c echo.Context, deviceID int64) context.Context {
	return withDevice(c.Request().Context(), deviceID)
}

func uploadHeaders(c echo.Context, st *UploadState) {
	c.Response().Header().Set("Upload-Offset", strconv.FormatInt(st.Offset, 10))
	c.Response().Header().Set("Upload-Length", strconv.FormatInt(st.Size, 10))
}

// beginUpload answers POST /sync/uploads {space, root, path, base_fingerprint, size, sha256}.
func (h *SyncHandler) beginUpload(c echo.Context) error {
	caller, deviceID, ok := h.Auth(c)
	if !ok {
		return nil
	}
	var req struct {
		Space string `json:"space"`
		Root  int64  `json:"root"`
		Path  string `json:"path"`
		Base  string `json:"base_fingerprint"`
		Size  int64  `json:"size"`
		SHA   string `json:"sha256"`
	}
	if err := readJSON(c, &req, 16<<10); err != nil {
		return h.refuse(c, caller, "begin-upload", err)
	}
	loc := Location{Space: req.Space, RootID: req.Root, Path: req.Path}
	st, err := h.Service.BeginUpload(deviceCtx(c, deviceID), caller, deviceID, loc, req.Base, req.Size, req.SHA)
	if err != nil {
		if err.Status == http.StatusConflict || err.Status == http.StatusLocked {
			h.Service.putRefused(deviceCtx(c, deviceID), caller, deviceID, loc, err)
		}
		return h.refuse(c, caller, "begin-upload", err)
	}
	h.Logger.Info("sync upload begun", "user", caller.UserID, "device", deviceID, "space", req.Space, "root", req.Root, "path", req.Path,
		"size", req.Size, "upload", st.ID)
	uploadHeaders(c, st)
	return c.JSON(http.StatusOK, st)
}

// uploadOffset answers HEAD /sync/uploads/:id with Upload-Offset.
func (h *SyncHandler) uploadOffset(c echo.Context) error {
	caller, deviceID, ok := h.Auth(c)
	if !ok {
		return nil
	}
	st, err := h.Service.UploadOffset(caller, deviceID, c.Param("id"))
	if err != nil {
		h.Logger.Info("sync upload offset refused", "user", caller.UserID, "device", deviceID, "upload", c.Param("id"), "code", err.Code)
		return c.NoContent(err.Status)
	}
	uploadHeaders(c, st)
	return c.NoContent(http.StatusOK)
}

// appendUpload answers PATCH /sync/uploads/:id with the Upload-Offset header and a piece as body.
func (h *SyncHandler) appendUpload(c echo.Context) error {
	caller, deviceID, ok := h.Auth(c)
	if !ok {
		return nil
	}
	offset, perr := strconv.ParseInt(c.Request().Header.Get("Upload-Offset"), 10, 64)
	if perr != nil || offset < 0 {
		return h.refuse(c, caller, "append-upload", badRequest("offset_invalid", "The Upload-Offset header is missing or not valid", "MID-20261207-35"))
	}
	st, err := h.Service.AppendUpload(caller, deviceID, c.Param("id"), offset, c.Request().Body)
	if err != nil {
		return h.refuse(c, caller, "append-upload", err)
	}
	h.Logger.Debug("sync upload piece", "user", caller.UserID, "device", deviceID, "upload", st.ID, "offset", st.Offset)
	uploadHeaders(c, st)
	return c.JSON(http.StatusOK, st)
}

// commitUpload answers POST /sync/uploads/:id/commit.
func (h *SyncHandler) commitUpload(c echo.Context) error {
	caller, deviceID, ok := h.Auth(c)
	if !ok {
		return nil
	}
	res, err := h.Service.CommitUpload(deviceCtx(c, deviceID), caller, deviceID, c.Param("id"))
	if err != nil {
		return h.refuse(c, caller, "commit-upload", err)
	}
	h.Logger.Info("sync upload committed", "user", caller.UserID, "device", deviceID, "space", res.Location.Space, "root", res.Location.RootID,
		"path", res.Location.Path, "size", res.Size, "version", res.VersionID)
	return c.JSON(http.StatusOK, res)
}

// download answers GET /sync/files?space=&root=&path= with the file's bytes; ranges are allowed.
// X-Fingerprint carries the sha256 of the whole file.
func (h *SyncHandler) download(c echo.Context) error {
	caller, deviceID, ok := h.Auth(c)
	if !ok {
		return nil
	}
	loc := queryLocation(c)
	ctx := deviceCtx(c, deviceID)
	disk, info, fp, err := h.Service.SyncDownload(ctx, caller, loc)
	if err != nil {
		return h.refuse(c, caller, "download", err)
	}
	f, oerr := os.Open(disk)
	if oerr != nil {
		return h.refuse(c, caller, "download", fail(http.StatusNotFound, "not_found", "This item does not exist", "MID-20261207-76"))
	}
	defer f.Close()
	rng := c.Request().Header.Get("Range")
	if rng == "" || strings.HasPrefix(rng, "bytes=0-") {
		h.Service.noteFetch(ctx, caller, deviceID, loc)
		h.Logger.Info("sync file fetched", "user", caller.UserID, "device", deviceID, "space", loc.Space, "root", loc.RootID, "path", loc.Path, "size", info.Size())
	}
	c.Response().Header().Set("X-Fingerprint", fp)
	c.Response().Header().Set("Content-Type", "application/octet-stream")
	http.ServeContent(c.Response(), c.Request(), "", info.ModTime(), f)
	return nil
}

// deleteFile answers DELETE /sync/files?space=&root=&path=&fingerprint=.
func (h *SyncHandler) deleteFile(c echo.Context) error {
	caller, deviceID, ok := h.Auth(c)
	if !ok {
		return nil
	}
	loc := queryLocation(c)
	if err := h.Service.SyncDelete(deviceCtx(c, deviceID), caller, deviceID, loc, c.QueryParam("fingerprint")); err != nil {
		return h.refuse(c, caller, "delete", err)
	}
	h.Logger.Info("sync item deleted", "user", caller.UserID, "device", deviceID, "space", loc.Space, "root", loc.RootID, "path", loc.Path)
	return c.JSON(http.StatusOK, map[string]bool{"ok": true})
}

// move answers POST /sync/move {space, root, from, to, fingerprint}.
func (h *SyncHandler) move(c echo.Context) error {
	caller, deviceID, ok := h.Auth(c)
	if !ok {
		return nil
	}
	var req struct {
		Space       string `json:"space"`
		Root        int64  `json:"root"`
		From        string `json:"from"`
		To          string `json:"to"`
		Fingerprint string `json:"fingerprint"`
	}
	if err := readJSON(c, &req, 16<<10); err != nil {
		return h.refuse(c, caller, "move", err)
	}
	res, err := h.Service.SyncMove(deviceCtx(c, deviceID), caller, deviceID, req.Space, req.Root, req.From, req.To, req.Fingerprint)
	if err != nil {
		return h.refuse(c, caller, "move", err)
	}
	h.Logger.Info("sync item moved", "user", caller.UserID, "device", deviceID, "space", req.Space, "root", req.Root, "from", req.From, "to", req.To)
	return c.JSON(http.StatusOK, res)
}

// folder answers POST /sync/folders {space, root, path}.
func (h *SyncHandler) folder(c echo.Context) error {
	caller, deviceID, ok := h.Auth(c)
	if !ok {
		return nil
	}
	var req struct {
		Space string `json:"space"`
		Root  int64  `json:"root"`
		Path  string `json:"path"`
	}
	if err := readJSON(c, &req, 16<<10); err != nil {
		return h.refuse(c, caller, "folder", err)
	}
	res, err := h.Service.SyncFolder(deviceCtx(c, deviceID), caller, Location{Space: req.Space, RootID: req.Root, Path: req.Path})
	if err != nil {
		return h.refuse(c, caller, "folder", err)
	}
	h.Logger.Info("sync folder made", "user", caller.UserID, "device", deviceID, "space", req.Space, "root", req.Root, "path", req.Path)
	return c.JSON(http.StatusOK, res)
}

// sharedFolders answers GET /sync/shared-folders.
func (h *SyncHandler) sharedFolders(c echo.Context) error {
	caller, _, ok := h.Auth(c)
	if !ok {
		return nil
	}
	list, err := h.Service.SharedFolders(c.Request().Context(), caller)
	if err != nil {
		return h.refuse(c, caller, "shared-folders", err)
	}
	return c.JSON(http.StatusOK, list)
}

// setSharedFolder answers PUT /sync/shared-folders {root, path, sync}.
func (h *SyncHandler) setSharedFolder(c echo.Context) error {
	caller, deviceID, ok := h.Auth(c)
	if !ok {
		return nil
	}
	var req struct {
		Root int64  `json:"root"`
		Path string `json:"path"`
		Sync bool   `json:"sync"`
	}
	if err := readJSON(c, &req, 16<<10); err != nil {
		return h.refuse(c, caller, "set-shared-folder", err)
	}
	f, err := h.Service.SetSharedFolder(c.Request().Context(), caller, req.Root, req.Path, req.Sync)
	if err != nil {
		return h.refuse(c, caller, "set-shared-folder", err)
	}
	h.Logger.Info("sync folder choice", "user", caller.UserID, "device", deviceID, "root", req.Root, "path", req.Path, "sync", req.Sync)
	return c.JSON(http.StatusOK, f)
}

// settings answers GET /sync/settings.
func (h *SyncHandler) settings(c echo.Context) error {
	caller, _, ok := h.Auth(c)
	if !ok {
		return nil
	}
	st, err := h.Service.SyncSettings()
	if err != nil {
		return h.refuse(c, caller, "settings", err)
	}
	return c.JSON(http.StatusOK, st)
}

// locks answers GET /sync/locks: the active locks on files the device's user may see.
func (h *SyncHandler) locks(c echo.Context) error {
	caller, _, ok := h.Auth(c)
	if !ok {
		return nil
	}
	list, err := h.Service.SyncLocks(c.Request().Context(), caller)
	if err != nil {
		return h.refuse(c, caller, "locks", err)
	}
	return c.JSON(http.StatusOK, list)
}

// lock answers POST /sync/lock {space, root, path, minutes}.
func (h *SyncHandler) lock(c echo.Context) error {
	caller, deviceID, ok := h.Auth(c)
	if !ok {
		return nil
	}
	var req lockRequest
	if err := readJSON(c, &req, 4096); err != nil {
		return h.refuse(c, caller, "lock", err)
	}
	v, err := h.Service.LockFile(deviceCtx(c, deviceID), caller, req.loc(), req.Minutes)
	if err != nil {
		return h.refuse(c, caller, "lock", err)
	}
	return c.JSON(http.StatusOK, v)
}

// extendLock answers POST /sync/lock/extend {space, root, path, minutes}.
func (h *SyncHandler) extendLock(c echo.Context) error {
	caller, deviceID, ok := h.Auth(c)
	if !ok {
		return nil
	}
	var req lockRequest
	if err := readJSON(c, &req, 4096); err != nil {
		return h.refuse(c, caller, "extend-lock", err)
	}
	v, err := h.Service.ExtendLock(deviceCtx(c, deviceID), caller, req.loc(), req.Minutes)
	if err != nil {
		return h.refuse(c, caller, "extend-lock", err)
	}
	return c.JSON(http.StatusOK, v)
}

// unlock answers POST /sync/unlock {space, root, path}.
func (h *SyncHandler) unlock(c echo.Context) error {
	caller, deviceID, ok := h.Auth(c)
	if !ok {
		return nil
	}
	var req lockRequest
	if err := readJSON(c, &req, 4096); err != nil {
		return h.refuse(c, caller, "unlock", err)
	}
	if err := h.Service.UnlockFile(deviceCtx(c, deviceID), caller, req.loc()); err != nil {
		return h.refuse(c, caller, "unlock", err)
	}
	return c.JSON(http.StatusOK, map[string]bool{"ok": true})
}

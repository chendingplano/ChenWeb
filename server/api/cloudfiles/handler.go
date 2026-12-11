package cloudfiles

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/chendingplano/deepdoc/server/api/harnessfrontend"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/labstack/echo/v4"
)

// Handler serves the file service under /api/v1/files and file root administration under
// /api/v1/system-admin/file-roots.
type Handler struct {
	Service    *Service
	Logger     ApiTypes.JimoLogger
	ValidRoles func() []string
	// Users lists every user, for the Share dialog's search.
	Users func(logger ApiTypes.JimoLogger) ([]*ApiTypes.UserInfo, error)
}

// RegisterRoutes adds the routes. files is the /files group, admin the file-roots group.
func RegisterRoutes(files, admin *echo.Group, h *Handler) {
	files.GET("/top", h.top)
	files.GET("/list", h.list)
	files.GET("/text", h.text)
	files.GET("/raw/:space/:root/*", h.raw)
	files.GET("/pdf", h.pdf)
	files.POST("/typst-preview", h.typstPreview)
	files.GET("/count", h.count)
	files.POST("/folder", h.makeFolder)
	files.POST("/file", h.makeFile)
	files.POST("/upload", h.upload)
	files.POST("/rename", h.rename)
	files.POST("/delete", h.delete)
	files.GET("/trash", h.trash)
	files.POST("/trash/:id/restore", h.restore)
	files.GET("/trash/:id/content", h.trashContent)
	files.GET("/trash/:id/pdf", h.trashPDF)
	files.GET("/draft", h.getDraft)
	files.PUT("/draft", h.saveDraft)
	files.DELETE("/draft", h.discardDraft)
	files.POST("/draft/sync", h.beaconSync)
	files.POST("/sync", h.sync)
	files.GET("/versions", h.versions)
	files.GET("/versions/:id/content", h.versionContent)
	files.POST("/versions/:id/restore", h.restoreVersion)
	files.POST("/versions/:id/keep", h.keepVersion)
	files.GET("/grants", h.grants)
	files.POST("/grants", h.addGrant)
	files.DELETE("/grants/:id", h.removeGrant)
	files.GET("/people", h.people)
	files.GET("/roles", h.roles)
	files.POST("/check-paths", h.checkPaths)
	files.GET("/workspaces", h.workspaces)
	files.POST("/workspaces", h.createWorkspace)
	files.PUT("/workspaces/:id", h.renameWorkspace)
	files.DELETE("/workspaces/:id", h.deleteWorkspace)
	files.GET("/devices", h.devices)
	files.DELETE("/devices/:id", h.removeDevice)
	files.POST("/devices/approve", h.approveDevice)
	files.GET("/shared-folders", h.sharedFolders)
	files.PUT("/shared-folders", h.setSharedFolder)
	files.POST("/lock", h.lockFile)
	files.POST("/lock/extend", h.extendLock)
	files.POST("/unlock", h.unlockFile)
	files.GET("/history/file", h.fileHistory)
	files.GET("/history/mine", h.userHistory)

	admin.GET("", h.listRoots)
	admin.POST("", h.createRoot)
	admin.PUT("/:id", h.updateRoot)
	admin.DELETE("/:id", h.deleteRoot)
}

// session authenticates the request. On failure it has written the response.
func (h *Handler) session(c echo.Context, loc string) (Caller, func(), bool) {
	rc := EchoFactory.NewFromEcho(c, loc)
	user := rc.IsAuthenticated()
	if user == nil {
		rc.Close()
		_ = c.JSON(http.StatusUnauthorized, fail(http.StatusUnauthorized, "sign_in", "Please sign in", "MID-20261130-94"))
		return Caller{}, nil, false
	}
	c.Response().Header().Set("Cache-Control", "no-store")
	valid := []string{}
	if h.ValidRoles != nil {
		valid = h.ValidRoles()
	}
	return callerFromUser(user, valid), rc.Close, true
}

// callerFromUser builds a caller from a user's account.
func callerFromUser(user *ApiTypes.UserInfo, valid []string) Caller {
	admin := user.Admin || user.IsOwner
	for _, role := range user.Roles {
		role = strings.ToLower(strings.TrimSpace(role))
		admin = admin || role == "admin" || role == "root"
	}
	return Caller{UserID: user.UserId, Roles: user.Roles, ValidRoles: valid, Admin: admin}
}

// refuse logs and writes a refusal.
func (h *Handler) refuse(c echo.Context, caller Caller, action string, e *apiError) error {
	h.Logger.Warn("file request refused", "user", caller.UserID, "action", action, "code", e.Code,
		"reason", e.Msg, "query", c.Request().URL.RawQuery, "loc", e.Loc)
	return c.JSON(e.Status, e)
}

func (h *Handler) changed(caller Caller, action string, loc Location, extra ...any) {
	args := append([]any{"user", caller.UserID, "action", action, "space", loc.Space, "root", loc.RootID, "path", loc.Path}, extra...)
	h.Logger.Info("file change", args...)
}

func queryLocation(c echo.Context) Location {
	root, _ := strconv.ParseInt(c.QueryParam("root"), 10, 64)
	return Location{Space: c.QueryParam("space"), RootID: root, Path: c.QueryParam("path")}
}

func readJSON(c echo.Context, v any, max int64) *apiError {
	dec := json.NewDecoder(http.MaxBytesReader(c.Response(), c.Request().Body, max))
	if err := dec.Decode(v); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return fail(http.StatusRequestEntityTooLarge, "body_too_large", "The request is too large", "MID-20261130-37")
		}
		return badRequest("body_invalid", "The request could not be read", "MID-20261130-39")
	}
	return nil
}

func pathID(c echo.Context) (int64, *apiError) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, badRequest("id_invalid", "The ID is not valid", "MID-20261130-47")
	}
	return id, nil
}

func (h *Handler) bodyLimit() int64 {
	return int64(h.Service.Settings().Explorer.EditMaxMB)<<20 + 64<<10
}

func (h *Handler) top(c echo.Context) error {
	caller, done, ok := h.session(c, "MID-20261130-57")
	if !ok {
		return nil
	}
	defer done()
	ctx := c.Request().Context()
	if err := h.Service.ready(); err != nil {
		return h.refuse(c, caller, "top", err)
	}
	cloud := map[string]any{"ready": true}
	if _, ok, err := h.Service.Store.CloudRoot(ctx, caller.UserID); err != nil || !ok {
		e := fail(http.StatusServiceUnavailable, "cloud_not_set_up", "Cloud Files are not set up: there is no user file root", "MID-20261130-68")
		cloud = map[string]any{"ready": false, "code": e.Code, "error": e.Msg, "loc": e.Loc}
	}
	shared, err := h.Service.SharedTop(ctx, caller)
	if err != nil {
		return h.refuse(c, caller, "top", err)
	}
	cfg := h.Service.Settings()
	var research ResearchAccess
	if h.Service.Research != nil {
		research = h.Service.Research.Access(ctx, caller)
	}
	return c.JSON(http.StatusOK, map[string]any{
		"cloud": cloud, "shared": shared, "research": research,
		"settings": map[string]any{
			"draft_seconds": cfg.Explorer.DraftSeconds, "edit_max_mb": cfg.Explorer.EditMaxMB,
			"upload_max_mb": cfg.Explorer.UploadMaxMB, "trash_days": cfg.Files.TrashDays,
			"previews":             cfg.Explorer.PreviewDir != "",
			"sync":                 h.Service.SyncData != nil,
			"lock_default_minutes": cfg.Files.LockDefaultMinutes, "lock_max_hours": cfg.Files.LockMaxHours,
		},
	})
}

func (h *Handler) list(c echo.Context) error {
	caller, done, ok := h.session(c, "MID-20261130-89")
	if !ok {
		return nil
	}
	defer done()
	out, err := h.Service.List(c.Request().Context(), caller, queryLocation(c))
	if err != nil {
		return h.refuse(c, caller, "list", err)
	}
	return c.JSON(http.StatusOK, out)
}

func (h *Handler) text(c echo.Context) error {
	caller, done, ok := h.session(c, "MID-20261130-02")
	if !ok {
		return nil
	}
	defer done()
	out, err := h.Service.Text(c.Request().Context(), caller, queryLocation(c))
	if err != nil {
		return h.refuse(c, caller, "text", err)
	}
	return c.JSON(http.StatusOK, out)
}

// serveFile sends a file with headers that stop any script in it from running.
func serveFile(c echo.Context, disk, name string, download bool, contentType string) error {
	f, err := os.Open(disk)
	if err != nil {
		e := fail(http.StatusNotFound, "not_found", "This item does not exist", "MID-20261130-18")
		return c.JSON(e.Status, e)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		e := fail(500, "internal", "The file could not be read", "MID-20261130-24")
		return c.JSON(e.Status, e)
	}
	if contentType == "" {
		contentType = mime.TypeByExtension(strings.ToLower(filepath.Ext(name)))
		switch {
		case contentType == "", strings.HasPrefix(contentType, "text/"), strings.Contains(contentType, "html"),
			strings.Contains(contentType, "xml") && !strings.Contains(contentType, "svg"), strings.Contains(contentType, "javascript"):
			contentType = "text/plain; charset=utf-8"
		}
	}
	header := c.Response().Header()
	header.Set("Content-Type", contentType)
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Content-Security-Policy", "sandbox; default-src 'none'; img-src 'self' data:; style-src 'unsafe-inline'")
	header.Set("Cache-Control", "private, no-cache")
	if download {
		header.Set("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(name))
	}
	http.ServeContent(c.Response(), c.Request(), "", info.ModTime(), f)
	return nil
}

func (h *Handler) raw(c echo.Context) error {
	caller, done, ok := h.session(c, "MID-20261130-48")
	if !ok {
		return nil
	}
	defer done()
	root, _ := strconv.ParseInt(c.Param("root"), 10, 64)
	rel, uerr := url.PathUnescape(c.Param("*"))
	if uerr != nil {
		return h.refuse(c, caller, "raw", badRequest("path_invalid", "The path could not be read", "MID-20261130-56"))
	}
	loc := Location{Space: c.Param("space"), RootID: root, Path: rel}
	disk, _, err := h.Service.File(c.Request().Context(), caller, loc, c.QueryParam("download") == "1")
	if err != nil {
		return h.refuse(c, caller, "raw", err)
	}
	return serveFile(c, disk, baseRel(rel), c.QueryParam("download") == "1", "")
}

func (h *Handler) servePDF(c echo.Context, caller Caller, action string, res *PDFResult, tf *typstFailure, err *apiError) error {
	if err != nil {
		return h.refuse(c, caller, action, err)
	}
	if tf != nil {
		e := fail(http.StatusUnprocessableEntity, "typst_failed", "The Typst document did not compile", "MID-20261130-71")
		return c.JSON(e.Status, map[string]any{"code": e.Code, "error": e.Msg, "loc": e.Loc, "errors": tf.Errors, "output": tf.Raw})
	}
	if res.Temporary {
		defer os.RemoveAll(filepath.Dir(res.Path))
	}
	return serveFile(c, res.Path, "preview.pdf", false, "application/pdf")
}

func (h *Handler) pdf(c echo.Context) error {
	caller, done, ok := h.session(c, "MID-20261130-81")
	if !ok {
		return nil
	}
	defer done()
	res, tf, err := h.Service.PDF(c.Request().Context(), caller, queryLocation(c))
	return h.servePDF(c, caller, "pdf", res, tf, err)
}

type textRequest struct {
	Location
	Body            *string `json:"body"`
	BaseFingerprint string  `json:"base_fingerprint"`
	EditorID        string  `json:"editor_id"`
	TakeOver        bool    `json:"take_over"`
	Mode            string  `json:"mode"`
	Name            string  `json:"name"`
}

func (r textRequest) body() string {
	if r.Body == nil {
		return ""
	}
	return *r.Body
}

func (h *Handler) typstPreview(c echo.Context) error {
	caller, done, ok := h.session(c, "MID-20261130-08")
	if !ok {
		return nil
	}
	defer done()
	var req textRequest
	if err := readJSON(c, &req, h.bodyLimit()); err != nil {
		return h.refuse(c, caller, "typst-preview", err)
	}
	res, tf, err := h.Service.TypstDraftPDF(c.Request().Context(), caller, req.Location, req.body())
	return h.servePDF(c, caller, "typst-preview", res, tf, err)
}

func (h *Handler) count(c echo.Context) error {
	caller, done, ok := h.session(c, "MID-20261130-22")
	if !ok {
		return nil
	}
	defer done()
	n, err := h.Service.CountFiles(c.Request().Context(), caller, queryLocation(c))
	if err != nil {
		return h.refuse(c, caller, "count", err)
	}
	return c.JSON(http.StatusOK, map[string]int{"files": n})
}

func (h *Handler) named(c echo.Context, action string, op func(context.Context, Caller, Location, string) (*Item, *apiError)) error {
	caller, done, ok := h.session(c, "MID-20261130-35")
	if !ok {
		return nil
	}
	defer done()
	var req textRequest
	if err := readJSON(c, &req, 64<<10); err != nil {
		return h.refuse(c, caller, action, err)
	}
	item, err := op(c.Request().Context(), caller, req.Location, req.Name)
	if err != nil {
		return h.refuse(c, caller, action, err)
	}
	h.changed(caller, action, req.Location, "name", req.Name)
	return c.JSON(http.StatusOK, item)
}

func (h *Handler) makeFolder(c echo.Context) error {
	return h.named(c, "new-folder", h.Service.MakeFolder)
}
func (h *Handler) makeFile(c echo.Context) error { return h.named(c, "new-file", h.Service.MakeFile) }
func (h *Handler) rename(c echo.Context) error   { return h.named(c, "rename", h.Service.Rename) }

func (h *Handler) upload(c echo.Context) error {
	caller, done, ok := h.session(c, "MID-20261130-59")
	if !ok {
		return nil
	}
	defer done()
	max := int64(h.Service.Settings().Explorer.UploadMaxMB)<<20 + 1<<20
	c.Request().Body = http.MaxBytesReader(c.Response(), c.Request().Body, max)
	reader, rerr := c.Request().MultipartReader()
	if rerr != nil {
		return h.refuse(c, caller, "upload", badRequest("body_invalid", "The upload could not be read", "MID-20261130-68"))
	}
	fields := map[string]string{}
	for {
		part, perr := reader.NextPart()
		if perr == io.EOF {
			break
		}
		if perr != nil {
			var tooBig *http.MaxBytesError
			if errors.As(perr, &tooBig) {
				mb := strconv.Itoa(h.Service.Settings().Explorer.UploadMaxMB)
				return h.refuse(c, caller, "upload", fail(http.StatusRequestEntityTooLarge, "upload_too_large", "The file is larger than "+mb+" MB", "MID-20261130-80", "max", mb))
			}
			return h.refuse(c, caller, "upload", badRequest("body_invalid", "The upload could not be read", "MID-20261130-82"))
		}
		if part.FormName() != "file" {
			value, _ := io.ReadAll(io.LimitReader(part, 4096))
			fields[part.FormName()] = string(value)
			continue
		}
		root, _ := strconv.ParseInt(fields["root"], 10, 64)
		loc := Location{Space: fields["space"], RootID: root, Path: fields["path"]}
		name := part.FileName()
		item, err := h.Service.Upload(c.Request().Context(), caller, loc, name, part, fields["replace"] == "1")
		if err != nil {
			return h.refuse(c, caller, "upload", err)
		}
		h.changed(caller, "upload", loc, "name", name, "size", item.Size, "replace", fields["replace"] == "1")
		return c.JSON(http.StatusOK, item)
	}
	return h.refuse(c, caller, "upload", badRequest("upload_missing", "No file was sent", "MID-20261130-99"))
}

func (h *Handler) delete(c echo.Context) error {
	caller, done, ok := h.session(c, "MID-20261130-03")
	if !ok {
		return nil
	}
	defer done()
	var req textRequest
	if err := readJSON(c, &req, 64<<10); err != nil {
		return h.refuse(c, caller, "delete", err)
	}
	if err := h.Service.Delete(c.Request().Context(), caller, req.Location); err != nil {
		return h.refuse(c, caller, "delete", err)
	}
	h.changed(caller, "delete", req.Location)
	return c.JSON(http.StatusOK, map[string]bool{"ok": true})
}

func (h *Handler) trash(c echo.Context) error {
	caller, done, ok := h.session(c, "MID-20261130-20")
	if !ok {
		return nil
	}
	defer done()
	items, err := h.Service.Trash(c.Request().Context(), caller)
	if err != nil {
		return h.refuse(c, caller, "trash", err)
	}
	return c.JSON(http.StatusOK, map[string]any{"items": items})
}

func (h *Handler) restore(c echo.Context) error {
	caller, done, ok := h.session(c, "MID-20261130-33")
	if !ok {
		return nil
	}
	defer done()
	id, err := pathID(c)
	if err != nil {
		return h.refuse(c, caller, "restore", err)
	}
	view, err := h.Service.Restore(c.Request().Context(), caller, id)
	if err != nil {
		return h.refuse(c, caller, "restore", err)
	}
	h.changed(caller, "restore", view.Location, "trash_id", id)
	return c.JSON(http.StatusOK, view)
}

func (h *Handler) getDraft(c echo.Context) error {
	caller, done, ok := h.session(c, "MID-20261130-51")
	if !ok {
		return nil
	}
	defer done()
	d, err := h.Service.GetDraft(c.Request().Context(), caller, queryLocation(c))
	if err != nil {
		return h.refuse(c, caller, "draft", err)
	}
	return c.JSON(http.StatusOK, map[string]any{"draft": d})
}

func (h *Handler) saveDraft(c echo.Context) error {
	caller, done, ok := h.session(c, "MID-20261130-64")
	if !ok {
		return nil
	}
	defer done()
	var req textRequest
	if err := readJSON(c, &req, h.bodyLimit()); err != nil {
		return h.refuse(c, caller, "save-draft", err)
	}
	d, err := h.Service.SaveDraft(c.Request().Context(), caller, req.Location, req.body(), req.BaseFingerprint, req.EditorID, req.TakeOver)
	if err != nil {
		return h.refuse(c, caller, "save-draft", err)
	}
	return c.JSON(http.StatusOK, map[string]any{"draft": d})
}

func (h *Handler) discardDraft(c echo.Context) error {
	caller, done, ok := h.session(c, "MID-20261130-81")
	if !ok {
		return nil
	}
	defer done()
	loc := queryLocation(c)
	if err := h.Service.DiscardDraft(c.Request().Context(), caller, loc); err != nil {
		return h.refuse(c, caller, "discard-draft", err)
	}
	h.changed(caller, "discard-draft", loc)
	return c.JSON(http.StatusOK, map[string]bool{"ok": true})
}

func (h *Handler) beaconSync(c echo.Context) error {
	caller, done, ok := h.session(c, "MID-20261130-95")
	if !ok {
		return nil
	}
	defer done()
	var req textRequest
	if err := readJSON(c, &req, h.bodyLimit()); err != nil {
		return h.refuse(c, caller, "beacon-sync", err)
	}
	if err := h.Service.BeaconSync(c.Request().Context(), caller, req.Location, req.Body, req.BaseFingerprint, req.EditorID); err != nil {
		return h.refuse(c, caller, "beacon-sync", err)
	}
	h.changed(caller, "beacon-sync", req.Location)
	return c.JSON(http.StatusOK, map[string]bool{"ok": true})
}

func (h *Handler) sync(c echo.Context) error {
	caller, done, ok := h.session(c, "MID-20261130-12")
	if !ok {
		return nil
	}
	defer done()
	var req textRequest
	if err := readJSON(c, &req, h.bodyLimit()); err != nil {
		return h.refuse(c, caller, "sync", err)
	}
	if req.Mode == "" {
		req.Mode = "normal"
	}
	res, err := h.Service.Sync(c.Request().Context(), caller, req.Location, req.body(), req.BaseFingerprint, req.Mode)
	if err != nil {
		return h.refuse(c, caller, "sync", err)
	}
	h.changed(caller, "sync", res.Location, "mode", req.Mode, "version_id", res.VersionID)
	return c.JSON(http.StatusOK, res)
}

func (h *Handler) versions(c echo.Context) error {
	caller, done, ok := h.session(c, "MID-20261130-33")
	if !ok {
		return nil
	}
	defer done()
	vs, err := h.Service.Versions(c.Request().Context(), caller, queryLocation(c))
	if err != nil {
		return h.refuse(c, caller, "versions", err)
	}
	return c.JSON(http.StatusOK, map[string]any{"versions": vs})
}

func (h *Handler) versionContent(c echo.Context) error {
	caller, done, ok := h.session(c, "MID-20261130-46")
	if !ok {
		return nil
	}
	defer done()
	id, err := pathID(c)
	if err != nil {
		return h.refuse(c, caller, "version-content", err)
	}
	if c.QueryParam("space") == "research" {
		if h.Service.Research == nil {
			return h.refuse(c, caller, "version-content", fail(http.StatusNotFound, "not_found", "Research documents are not available", "MID-20261211-58"))
		}
		content, name, rerr := h.Service.Research.VersionContent(c.Request().Context(), caller, c.QueryParam("folder"), id)
		if rerr != nil {
			return h.refuse(c, caller, "version-content", rerr)
		}
		header := c.Response().Header()
		header.Set("Content-Type", "text/plain; charset=utf-8")
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("Content-Security-Policy", "sandbox; default-src 'none'")
		header.Set("Cache-Control", "private, no-cache")
		if c.QueryParam("download") == "1" {
			header.Set("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(name))
		}
		return c.String(http.StatusOK, content)
	}
	disk, name, err := h.Service.VersionFile(c.Request().Context(), caller, id, c.QueryParam("download") == "1")
	if err != nil {
		return h.refuse(c, caller, "version-content", err)
	}
	return serveFile(c, disk, name, c.QueryParam("download") == "1", "")
}

func (h *Handler) restoreVersion(c echo.Context) error {
	caller, done, ok := h.session(c, "MID-20261130-63")
	if !ok {
		return nil
	}
	defer done()
	id, err := pathID(c)
	if err != nil {
		return h.refuse(c, caller, "restore-version", err)
	}
	if c.QueryParam("space") == "research" {
		if h.Service.Research == nil {
			return h.refuse(c, caller, "restore-version", fail(http.StatusNotFound, "not_found", "Research documents are not available", "MID-20261211-94"))
		}
		res, rerr := h.Service.Research.RestoreVersion(c.Request().Context(), caller, c.QueryParam("folder"), id)
		if rerr != nil {
			return h.refuse(c, caller, "restore-version", rerr)
		}
		h.changed(caller, "restore-version", res.Location, "version_id", id)
		return c.JSON(http.StatusOK, res)
	}
	res, err := h.Service.RestoreVersion(c.Request().Context(), caller, id)
	if err != nil {
		return h.refuse(c, caller, "restore-version", err)
	}
	h.changed(caller, "restore-version", res.Location, "version_id", id)
	return c.JSON(http.StatusOK, res)
}

func (h *Handler) keepVersion(c echo.Context) error {
	caller, done, ok := h.session(c, "MID-20261130-81")
	if !ok {
		return nil
	}
	defer done()
	id, err := pathID(c)
	if err != nil {
		return h.refuse(c, caller, "keep-version", err)
	}
	var req struct {
		Kept bool `json:"kept"`
	}
	if err := readJSON(c, &req, 4096); err != nil {
		return h.refuse(c, caller, "keep-version", err)
	}
	if c.QueryParam("space") == "research" {
		if h.Service.Research == nil {
			return h.refuse(c, caller, "keep-version", fail(http.StatusNotFound, "not_found", "Research documents are not available", "MID-20261211-28"))
		}
		if rerr := h.Service.Research.KeepVersion(c.Request().Context(), caller, c.QueryParam("folder"), id, req.Kept); rerr != nil {
			return h.refuse(c, caller, "keep-version", rerr)
		}
		h.Logger.Info("file change", "user", caller.UserID, "action", "keep-version", "space", "research", "version_id", id, "kept", req.Kept)
		return c.JSON(http.StatusOK, map[string]bool{"ok": true})
	}
	if err := h.Service.KeepVersion(c.Request().Context(), caller, id, req.Kept); err != nil {
		return h.refuse(c, caller, "keep-version", err)
	}
	h.Logger.Info("file change", "user", caller.UserID, "action", "keep-version", "version_id", id, "kept", req.Kept)
	return c.JSON(http.StatusOK, map[string]bool{"ok": true})
}

func (h *Handler) grants(c echo.Context) error {
	caller, done, ok := h.session(c, "MID-20261130-04")
	if !ok {
		return nil
	}
	defer done()
	gs, err := h.Service.Grants(c.Request().Context(), caller, queryLocation(c))
	if err != nil {
		return h.refuse(c, caller, "grants", err)
	}
	return c.JSON(http.StatusOK, map[string]any{"grants": gs})
}

func (h *Handler) addGrant(c echo.Context) error {
	caller, done, ok := h.session(c, "MID-20261130-17")
	if !ok {
		return nil
	}
	defer done()
	var req struct {
		Location
		PrincipalType     string `json:"principal_type"`
		Principal         string `json:"principal"`
		AccessLevel       string `json:"access_level"`
		IncludeSubfolders bool   `json:"include_subfolders"`
	}
	if err := readJSON(c, &req, 64<<10); err != nil {
		return h.refuse(c, caller, "add-grant", err)
	}
	g, err := h.Service.AddGrant(c.Request().Context(), caller, req.Location, req.PrincipalType, req.Principal, req.AccessLevel, req.IncludeSubfolders)
	if err != nil {
		return h.refuse(c, caller, "add-grant", err)
	}
	h.changed(caller, "add-grant", req.Location, "principal_type", req.PrincipalType, "principal", req.Principal,
		"level", req.AccessLevel, "include_subfolders", g.IncludeSubfolders)
	return c.JSON(http.StatusOK, g)
}

func (h *Handler) removeGrant(c echo.Context) error {
	caller, done, ok := h.session(c, "MID-20261130-42")
	if !ok {
		return nil
	}
	defer done()
	id, err := pathID(c)
	if err != nil {
		return h.refuse(c, caller, "remove-grant", err)
	}
	g, err := h.Service.RemoveGrant(c.Request().Context(), caller, id)
	if err != nil {
		return h.refuse(c, caller, "remove-grant", err)
	}
	h.changed(caller, "remove-grant", Location{Space: "shared", RootID: g.RootID, Path: g.Path},
		"principal_type", g.PrincipalType, "principal", g.Principal, "level", g.AccessLevel)
	return c.JSON(http.StatusOK, map[string]bool{"ok": true})
}

// Person is a user as the Share dialog's search returns it.
type Person struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

func displayName(u *ApiTypes.UserInfo) string {
	if name := strings.TrimSpace(u.FirstName + " " + u.LastName); name != "" {
		return name
	}
	if u.UserName != "" {
		return u.UserName
	}
	return u.Email
}

func (h *Handler) people(c echo.Context) error {
	caller, done, ok := h.session(c, "MID-20261130-78")
	if !ok {
		return nil
	}
	defer done()
	q := strings.ToLower(strings.TrimSpace(c.QueryParam("q")))
	if len([]rune(q)) < 2 {
		return h.refuse(c, caller, "people", badRequest("query_short", "Type at least two characters", "MID-20261130-85"))
	}
	owns, err := h.Service.OwnsAny(c.Request().Context(), caller)
	if err != nil {
		return h.refuse(c, caller, "people", err)
	}
	if !owns {
		return h.refuse(c, caller, "people", fail(http.StatusForbidden, "not_owner", "Only owners of shared folders can search users", "MID-20261130-92"))
	}
	users, uerr := h.Users(h.Logger)
	if uerr != nil {
		return h.refuse(c, caller, "people", fail(http.StatusBadGateway, "users_unavailable", "The user list could not be read", "MID-20261130-96"))
	}
	out := []Person{}
	for _, u := range users {
		name := displayName(u)
		if strings.Contains(strings.ToLower(name), q) || strings.Contains(strings.ToLower(u.Email), q) {
			out = append(out, Person{ID: u.UserId, Name: name, Email: u.Email})
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	if len(out) > 20 {
		out = out[:20]
	}
	return c.JSON(http.StatusOK, map[string]any{"people": out})
}

func (h *Handler) roles(c echo.Context) error {
	caller, done, ok := h.session(c, "MID-20261130-13")
	if !ok {
		return nil
	}
	defer done()
	return c.JSON(http.StatusOK, map[string]any{"roles": caller.ValidRoles})
}

func (h *Handler) checkPaths(c echo.Context) error {
	caller, done, ok := h.session(c, "MID-20261130-22")
	if !ok {
		return nil
	}
	defer done()
	var req struct {
		Paths       []string `json:"paths"`
		WorkspaceID int64    `json:"workspace_id"`
	}
	if err := readJSON(c, &req, 256<<10); err != nil {
		return h.refuse(c, caller, "check-paths", err)
	}
	problems, drafts, warnings, err := h.Service.CheckPaths(c.Request().Context(), caller, req.Paths, req.WorkspaceID)
	if err != nil {
		return h.refuse(c, caller, "check-paths", err)
	}
	return c.JSON(http.StatusOK, map[string]any{"problems": problems, "drafts": drafts, "warnings": warnings})
}

// UserNamesFrom builds a UserNames function that looks users up one by one, for the few IDs a
// page shows.
func UserNamesFrom(lookup func(id string) (*ApiTypes.UserInfo, error)) func(context.Context, []string) map[string]string {
	return func(ctx context.Context, ids []string) map[string]string {
		out := map[string]string{}
		deadline := time.Now().Add(3 * time.Second)
		for _, id := range ids {
			if _, done := out[id]; done || id == "" || time.Now().After(deadline) {
				continue
			}
			if u, err := lookup(id); err == nil && u != nil {
				out[id] = displayName(u)
			} else {
				out[id] = ""
			}
		}
		return out
	}
}

func (h *Handler) workspaces(c echo.Context) error {
	caller, done, ok := h.session(c, "MID-20261130-62")
	if !ok {
		return nil
	}
	defer done()
	list, err := h.Service.Workspaces(c.Request().Context(), caller)
	if err != nil {
		return h.refuse(c, caller, "workspaces", err)
	}
	return c.JSON(http.StatusOK, list)
}

func (h *Handler) createWorkspace(c echo.Context) error {
	caller, done, ok := h.session(c, "MID-20261130-75")
	if !ok {
		return nil
	}
	defer done()
	var req struct {
		Name string `json:"name"`
	}
	if err := readJSON(c, &req, 4096); err != nil {
		return h.refuse(c, caller, "create-workspace", err)
	}
	ws, err := h.Service.CreateWorkspace(c.Request().Context(), caller, req.Name)
	if err != nil {
		return h.refuse(c, caller, "create-workspace", err)
	}
	h.Logger.Info("workspace change", "user", caller.UserID, "action", "create", "workspace", ws.ID, "name", ws.Name)
	return c.JSON(http.StatusOK, ws)
}

func (h *Handler) renameWorkspace(c echo.Context) error {
	caller, done, ok := h.session(c, "MID-20261130-95")
	if !ok {
		return nil
	}
	defer done()
	id, err := pathID(c)
	if err != nil {
		return h.refuse(c, caller, "rename-workspace", err)
	}
	var req struct {
		Name string `json:"name"`
	}
	if err := readJSON(c, &req, 4096); err != nil {
		return h.refuse(c, caller, "rename-workspace", err)
	}
	ws, err := h.Service.RenameWorkspace(c.Request().Context(), caller, id, req.Name)
	if err != nil {
		return h.refuse(c, caller, "rename-workspace", err)
	}
	h.Logger.Info("workspace change", "user", caller.UserID, "action", "rename", "workspace", id, "name", ws.Name)
	return c.JSON(http.StatusOK, ws)
}

func (h *Handler) deleteWorkspace(c echo.Context) error {
	caller, done, ok := h.session(c, "MID-20261130-19")
	if !ok {
		return nil
	}
	defer done()
	id, err := pathID(c)
	if err != nil {
		return h.refuse(c, caller, "delete-workspace", err)
	}
	if err := h.Service.DeleteWorkspace(c.Request().Context(), caller, id); err != nil {
		return h.refuse(c, caller, "delete-workspace", err)
	}
	h.Logger.Info("workspace change", "user", caller.UserID, "action", "delete", "workspace", id)
	return c.JSON(http.StatusOK, map[string]bool{"ok": true})
}

// SessionResolver lets the harness relay turn a workspace ID into the folder a session works in,
// SemOS's guidance for it and, for a walled session, its folder list.
type SessionResolver struct {
	Service    *Service
	ValidRoles func() []string
}

// ResolveWorkspace checks that the workspace is the user's and under its size limit. A refusal
// is an error with an HTTPStatus method and the usual JSON fields.
func (r SessionResolver) ResolveWorkspace(ctx context.Context, user *ApiTypes.UserInfo, id int64) (harnessfrontend.WorkspaceSession, error) {
	valid := []string{}
	if r.ValidRoles != nil {
		valid = r.ValidRoles()
	}
	folder, err := r.Service.ResolveWorkspace(ctx, Caller{UserID: user.UserId, Roles: user.Roles, ValidRoles: valid}, id)
	if err != nil {
		return harnessfrontend.WorkspaceSession{}, err
	}
	out := harnessfrontend.WorkspaceSession{Cwd: folder.Cwd, Instructions: folder.Instructions, Server: folder.Server}
	if folder.Wall != nil {
		out.Wall = folder.Wall
	}
	return out, nil
}

// devices answers GET /files/devices: the caller's sync devices.
func (h *Handler) devices(c echo.Context) error {
	caller, done, ok := h.session(c, "MID-20261207-62")
	if !ok {
		return nil
	}
	defer done()
	list, err := h.Service.Devices(c.Request().Context(), caller)
	if err != nil {
		return h.refuse(c, caller, "devices", err)
	}
	return c.JSON(http.StatusOK, list)
}

// removeDevice answers DELETE /files/devices/:id.
func (h *Handler) removeDevice(c echo.Context) error {
	caller, done, ok := h.session(c, "MID-20261207-76")
	if !ok {
		return nil
	}
	defer done()
	id, err := pathID(c)
	if err != nil {
		return h.refuse(c, caller, "remove-device", err)
	}
	if err := h.Service.RemoveDevice(c.Request().Context(), caller, id); err != nil {
		return h.refuse(c, caller, "remove-device", err)
	}
	return c.JSON(http.StatusOK, map[string]bool{"ok": true})
}

// approveDevice answers POST /files/devices/approve {port, state, challenge} from the authorize
// page: it returns the address on the user's computer to send the browser to, with the code, or,
// in code mode (no port and no state), the code for the page to show.
func (h *Handler) approveDevice(c echo.Context) error {
	caller, done, ok := h.session(c, "MID-20261207-94")
	if !ok {
		return nil
	}
	defer done()
	var req struct {
		Port      int    `json:"port"`
		State     string `json:"state"`
		Challenge string `json:"challenge"`
	}
	if err := readJSON(c, &req, 4096); err != nil {
		return h.refuse(c, caller, "approve-device", err)
	}
	approval, err := h.Service.ApproveDevice(c.Request().Context(), caller, req.Port, req.State, req.Challenge)
	if err != nil {
		return h.refuse(c, caller, "approve-device", err)
	}
	h.Logger.Info("sync device approved", "user", caller.UserID, "port", req.Port, "code_mode", approval.Code != "")
	return c.JSON(http.StatusOK, approval)
}

type lockRequest struct {
	Space   string `json:"space"`
	Root    int64  `json:"root"`
	Path    string `json:"path"`
	Minutes int    `json:"minutes"`
}

func (r lockRequest) loc() Location { return Location{Space: r.Space, RootID: r.Root, Path: r.Path} }

// lockFile answers POST /files/lock {space, root, path, minutes}; minutes 0 means the default.
func (h *Handler) lockFile(c echo.Context) error {
	caller, done, ok := h.session(c, "MID-20261207-26")
	if !ok {
		return nil
	}
	defer done()
	var req lockRequest
	if err := readJSON(c, &req, 4096); err != nil {
		return h.refuse(c, caller, "lock", err)
	}
	v, err := h.Service.LockFile(c.Request().Context(), caller, req.loc(), req.Minutes)
	if err != nil {
		return h.refuse(c, caller, "lock", err)
	}
	return c.JSON(http.StatusOK, v)
}

// extendLock answers POST /files/lock/extend {space, root, path, minutes}.
func (h *Handler) extendLock(c echo.Context) error {
	caller, done, ok := h.session(c, "MID-20261207-44")
	if !ok {
		return nil
	}
	defer done()
	var req lockRequest
	if err := readJSON(c, &req, 4096); err != nil {
		return h.refuse(c, caller, "extend-lock", err)
	}
	v, err := h.Service.ExtendLock(c.Request().Context(), caller, req.loc(), req.Minutes)
	if err != nil {
		return h.refuse(c, caller, "extend-lock", err)
	}
	return c.JSON(http.StatusOK, v)
}

// unlockFile answers POST /files/unlock {space, root, path}.
func (h *Handler) unlockFile(c echo.Context) error {
	caller, done, ok := h.session(c, "MID-20261207-62")
	if !ok {
		return nil
	}
	defer done()
	var req lockRequest
	if err := readJSON(c, &req, 4096); err != nil {
		return h.refuse(c, caller, "unlock", err)
	}
	if err := h.Service.UnlockFile(c.Request().Context(), caller, req.loc()); err != nil {
		return h.refuse(c, caller, "unlock", err)
	}
	return c.JSON(http.StatusOK, map[string]bool{"ok": true})
}

// RegisterLockAdminRoutes adds the administrator's lock list and Force release to the
// /system-admin/file-locks group.
func RegisterLockAdminRoutes(g *echo.Group, h *Handler) {
	g.GET("", h.adminLocks)
	g.POST("/:id/release", h.forceRelease)
}

func (h *Handler) adminLocks(c echo.Context) error {
	caller, done, ok := h.adminSession(c, "MID-20261207-85")
	if !ok {
		return nil
	}
	defer done()
	list, err := h.Service.AdminLocks(c.Request().Context())
	if err != nil {
		return h.refuse(c, caller, "admin-locks", err)
	}
	return c.JSON(http.StatusOK, list)
}

func (h *Handler) forceRelease(c echo.Context) error {
	caller, done, ok := h.adminSession(c, "MID-20261207-98")
	if !ok {
		return nil
	}
	defer done()
	id, err := pathID(c)
	if err != nil {
		return h.refuse(c, caller, "force-release", err)
	}
	if err := h.Service.ForceRelease(c.Request().Context(), caller, id); err != nil {
		return h.refuse(c, caller, "force-release", err)
	}
	return c.JSON(http.StatusOK, map[string]bool{"ok": true})
}

// trashPDF answers GET /files/trash/:id/pdf: a deleted PDF or Office file as a PDF, read-only.
func (h *Handler) trashPDF(c echo.Context) error {
	caller, done, ok := h.session(c, "MID-20261207-15")
	if !ok {
		return nil
	}
	defer done()
	id, err := pathID(c)
	if err != nil {
		return h.refuse(c, caller, "trash-pdf", err)
	}
	res, err := h.Service.TrashPDF(c.Request().Context(), caller, id)
	return h.servePDF(c, caller, "trash-pdf", res, nil, err)
}

// sharedFolders answers GET /files/shared-folders: the caller's shared folders with whether each
// syncs to their computers.
func (h *Handler) sharedFolders(c echo.Context) error {
	caller, done, ok := h.session(c, "MID-20261207-31")
	if !ok {
		return nil
	}
	defer done()
	list, err := h.Service.SharedFolders(c.Request().Context(), caller)
	if err != nil {
		return h.refuse(c, caller, "shared-folders", err)
	}
	return c.JSON(http.StatusOK, list)
}

// setSharedFolder answers PUT /files/shared-folders {root, path, sync} from the Explorer's switch.
func (h *Handler) setSharedFolder(c echo.Context) error {
	caller, done, ok := h.session(c, "MID-20261207-45")
	if !ok {
		return nil
	}
	defer done()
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
	h.Logger.Info("sync folder choice", "user", caller.UserID, "root", req.Root, "path", req.Path, "sync", req.Sync, "loc", "MID-20261207-62")
	return c.JSON(http.StatusOK, f)
}

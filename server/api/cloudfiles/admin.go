package cloudfiles

import (
	"net/http"
	"path/filepath"
	"strings"

	"github.com/labstack/echo/v4"
)

// adminSession authenticates an administrator: the admin flag, the owner flag, or the admin or
// root role. Being an administrator gives no access to files; it only manages file roots.
func (h *Handler) adminSession(c echo.Context, loc string) (Caller, func(), bool) {
	caller, done, ok := h.session(c, loc)
	if !ok {
		return caller, nil, false
	}
	if !caller.Admin {
		done()
		_ = h.refuse(c, caller, "file-roots", fail(http.StatusForbidden, "admin_only", "Only administrators manage file roots", "MID-20261130-20"))
		return caller, nil, false
	}
	return caller, done, true
}

type rootRequest struct {
	Name        string `json:"name"`
	Folder      string `json:"folder"`
	Kind        string `json:"kind"`
	ForNewUsers bool   `json:"for_new_users"`
	FirstOwner  string `json:"first_owner"`
}

// RootView is a file root as the administration page shows it.
type RootView struct {
	Root
	Users int `json:"users"`
}

func (h *Handler) listRoots(c echo.Context) error {
	caller, done, ok := h.adminSession(c, "MID-20261130-41")
	if !ok {
		return nil
	}
	defer done()
	ctx := c.Request().Context()
	roots, err := h.Service.Store.ListRoots(ctx)
	if err != nil {
		return h.refuse(c, caller, "file-roots", fail(500, "internal", "The file roots could not be read", "MID-20261130-49"))
	}
	out := []RootView{}
	for _, r := range roots {
		n, _ := h.Service.Store.CountRootUsers(ctx, r.ID)
		out = append(out, RootView{Root: r, Users: n})
	}
	return c.JSON(http.StatusOK, map[string]any{"roots": out, "store_dir": h.Service.Settings().Files.StoreDir})
}

func (h *Handler) checkRoot(c echo.Context, req *rootRequest, exceptID int64) *apiError {
	req.Name = strings.TrimSpace(req.Name)
	req.Folder = filepath.Clean(strings.TrimSpace(req.Folder))
	if req.Name == "" {
		return badRequest("root_name_missing", "A file root needs a name", "MID-20261130-63")
	}
	if err := h.Service.ready(); err != nil {
		return err
	}
	roots, err := h.Service.Store.ListRoots(c.Request().Context())
	if err != nil {
		return fail(500, "internal", "The file roots could not be read", "MID-20261130-70")
	}
	others := []Root{}
	for _, r := range roots {
		if r.ID == exceptID {
			continue
		}
		if strings.EqualFold(r.Name, req.Name) {
			return fail(http.StatusConflict, "root_name_taken", "A file root named “"+r.Name+"” already exists", "MID-20261130-78", "name", r.Name)
		}
		others = append(others, r)
	}
	return rootFolderProblem(req.Folder, others, h.Service.Settings().Files.StoreDir)
}

func (h *Handler) createRoot(c echo.Context) error {
	caller, done, ok := h.adminSession(c, "MID-20261130-86")
	if !ok {
		return nil
	}
	defer done()
	var req rootRequest
	if err := readJSON(c, &req, 16<<10); err != nil {
		return h.refuse(c, caller, "create-root", err)
	}
	if req.Kind != "user" && req.Kind != "shared" && req.Kind != "workspace" {
		return h.refuse(c, caller, "create-root", badRequest("root_kind_invalid", "The kind must be user, shared or workspace", "MID-20261130-96"))
	}
	if req.Kind == "shared" && strings.TrimSpace(req.FirstOwner) == "" {
		return h.refuse(c, caller, "create-root", badRequest("first_owner_missing", "A shared root needs a first owner", "MID-20261130-99"))
	}
	if req.Kind == "shared" {
		req.ForNewUsers = false
	}
	if err := h.checkRoot(c, &req, 0); err != nil {
		return h.refuse(c, caller, "create-root", err)
	}
	root, err := h.Service.Store.CreateRoot(c.Request().Context(), Root{Name: req.Name, Folder: req.Folder, Kind: req.Kind,
		ForNewUsers: req.ForNewUsers, CreatedBy: caller.UserID}, strings.TrimSpace(req.FirstOwner))
	if err != nil {
		return h.refuse(c, caller, "create-root", fail(500, "internal", "The file root could not be saved", "MID-20261130-10"))
	}
	h.Service.Hub.Publish(Notice{Kind: NoticeResync, RootID: root.ID})
	h.Logger.Info("file root change", "user", caller.UserID, "action", "create", "root", root.ID, "name", root.Name,
		"folder", root.Folder, "kind", root.Kind, "first_owner", req.FirstOwner)
	return c.JSON(http.StatusOK, root)
}

func (h *Handler) updateRoot(c echo.Context) error {
	caller, done, ok := h.adminSession(c, "MID-20261130-19")
	if !ok {
		return nil
	}
	defer done()
	id, perr := pathID(c)
	if perr != nil {
		return h.refuse(c, caller, "update-root", perr)
	}
	var req rootRequest
	if err := readJSON(c, &req, 16<<10); err != nil {
		return h.refuse(c, caller, "update-root", err)
	}
	ctx := c.Request().Context()
	root, found, err := h.Service.Store.GetRoot(ctx, id)
	if err != nil || !found {
		return h.refuse(c, caller, "update-root", fail(http.StatusNotFound, "not_found", "This file root does not exist", "MID-20261130-35"))
	}
	if root.Kind == "host" {
		return h.refuse(c, caller, "update-root", badRequest("root_from_config", "A host workspace's root comes from the computer's configuration", "MID-20261130-38"))
	}
	if err := h.checkRoot(c, &req, id); err != nil {
		return h.refuse(c, caller, "update-root", err)
	}
	if req.Folder != root.Folder {
		if n, _ := h.Service.Store.CountRootUsers(ctx, id); n > 0 {
			return h.refuse(c, caller, "update-root", fail(http.StatusConflict, "root_in_use", "Users already keep files in this root; its folder cannot change", "MID-20261130-45"))
		}
	}
	if root.ForNewUsers && !req.ForNewUsers {
		return h.refuse(c, caller, "update-root", badRequest("root_new_users_needed", "One user root must stay the one for new users; mark another root instead", "MID-20261130-49"))
	}
	oldFolder := root.Folder
	root.Name, root.Folder = req.Name, req.Folder
	root.ForNewUsers = (root.Kind == "user" || root.Kind == "workspace") && req.ForNewUsers
	if uerr := h.Service.Store.UpdateRoot(ctx, root); uerr != nil {
		return h.refuse(c, caller, "update-root", fail(500, "internal", "The file root could not be saved", "MID-20261130-55"))
	}
	if oldFolder != root.Folder {
		h.Service.stopWalls(oldFolder)
	}
	h.Service.Hub.Publish(Notice{Kind: NoticeResync, RootID: id})
	h.Logger.Info("file root change", "user", caller.UserID, "action", "update", "root", id, "name", root.Name, "folder", root.Folder,
		"for_new_users", root.ForNewUsers)
	return c.JSON(http.StatusOK, root)
}

func (h *Handler) deleteRoot(c echo.Context) error {
	caller, done, ok := h.adminSession(c, "MID-20261130-67")
	if !ok {
		return nil
	}
	defer done()
	id, perr := pathID(c)
	if perr != nil {
		return h.refuse(c, caller, "delete-root", perr)
	}
	ctx := c.Request().Context()
	if root, found, _ := h.Service.Store.GetRoot(ctx, id); found && root.Kind == "host" {
		return h.refuse(c, caller, "delete-root", badRequest("root_from_config", "A host workspace's root comes from the computer's configuration", "MID-20261130-78"))
	}
	if n, _ := h.Service.Store.CountRootUsers(ctx, id); n > 0 {
		return h.refuse(c, caller, "delete-root", fail(http.StatusConflict, "root_in_use", "Users keep files in this root; it cannot be removed", "MID-20261130-81"))
	}
	root, _, _ := h.Service.Store.GetRoot(ctx, id)
	if err := h.Service.Store.DeleteRoot(ctx, id); err != nil {
		return h.refuse(c, caller, "delete-root", fail(500, "internal", "The file root could not be removed", "MID-20261130-85"))
	}
	if root.Folder != "" {
		h.Service.stopWalls(root.Folder)
	}
	h.Service.Hub.Publish(Notice{Kind: NoticeResync, RootID: id})
	h.Logger.Info("file root change", "user", caller.UserID, "action", "delete", "root", id)
	return c.JSON(http.StatusOK, map[string]bool{"ok": true})
}

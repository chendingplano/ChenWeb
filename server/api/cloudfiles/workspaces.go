package cloudfiles

import (
	"context"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/chendingplano/shared/go/api/ApiTypes"
)

// basicName checks a name inside a workspace, where the naming rules do not apply.
func basicName(name string) *apiError {
	switch {
	case strings.TrimSpace(name) == "":
		return badRequest("name_empty", "A name is required", "MID-20261130-19")
	case name == "." || name == "..", strings.ContainsAny(name, "/\\\x00"):
		return badRequest("name_bad_char", "A name must not contain / or \\", "MID-20261130-21", "char", "/")
	case len(name) > 255:
		return badRequest("name_too_long", "The name is longer than 255 bytes", "MID-20261130-23", "count", strconv.Itoa(len(name)), "max", "255")
	}
	return nil
}

// WorkspaceView is a workspace as its owner sees it.
type WorkspaceView struct {
	Workspace
	MaxGB     int  `json:"max_gb"`
	OverLimit bool `json:"over_limit"`
}

// WorkspaceList is the caller's workspaces and the limits that apply.
type WorkspaceList struct {
	Workspaces []WorkspaceView `json:"workspaces"`
	MaxPerUser int             `json:"max_per_user"`
	Ready      bool            `json:"ready"`
}

func (s *Service) view(ws Workspace) WorkspaceView {
	maxGB := s.Settings().Workspaces.MaxGB
	return WorkspaceView{Workspace: ws, MaxGB: maxGB, OverLimit: ws.Kind == "server" && ws.SizeBytes > int64(maxGB)<<30}
}

// Workspaces lists the caller's workspaces, making "Main" the first time when a workspace root
// exists.
func (s *Service) Workspaces(ctx context.Context, c Caller) (*WorkspaceList, *apiError) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	list, err := s.Store.ListWorkspaces(ctx, c.UserID, false)
	if err != nil {
		return nil, fail(500, "internal", "Your workspaces could not be read", "MID-20261130-55")
	}
	_, rootReady, _ := s.Store.ForNewRoot(ctx, "workspace")
	hasServer := false
	for _, ws := range list {
		hasServer = hasServer || ws.Kind == "server"
	}
	if !hasServer && rootReady {
		if made, merr := s.CreateWorkspace(ctx, c, "Main"); merr == nil {
			list = append(list, made.Workspace)
		}
	}
	out := &WorkspaceList{Workspaces: []WorkspaceView{}, MaxPerUser: s.Settings().Workspaces.MaxPerUser, Ready: rootReady}
	for _, ws := range list {
		out.Workspaces = append(out.Workspaces, s.view(ws))
	}
	return out, nil
}

func (s *Service) checkWorkspaceName(ctx context.Context, c Caller, name string, except int64) *apiError {
	if err := ValidateName(name, s.Settings().Files.NameMaxChars); err != nil {
		return err
	}
	list, err := s.Store.ListWorkspaces(ctx, c.UserID, false)
	if err != nil {
		return fail(500, "internal", "Your workspaces could not be read", "MID-20261130-80")
	}
	for _, ws := range list {
		if ws.ID != except && sameName(ws.Name, name) {
			return fail(http.StatusConflict, "name_taken", "You already have a workspace named “"+ws.Name+"”", "MID-20261130-84", "name", ws.Name)
		}
	}
	return nil
}

// CreateWorkspace makes a server workspace with its CLAUDE.md, skills folder and skills links.
func (s *Service) CreateWorkspace(ctx context.Context, c Caller, name string) (*WorkspaceView, *apiError) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	name = strings.TrimSpace(name)
	if err := s.checkWorkspaceName(ctx, c, name, 0); err != nil {
		return nil, err
	}
	list, err := s.Store.ListWorkspaces(ctx, c.UserID, false)
	if err != nil {
		return nil, fail(500, "internal", "Your workspaces could not be read", "MID-20261130-01")
	}
	servers := 0
	for _, ws := range list {
		if ws.Kind == "server" {
			servers++
		}
	}
	if max := s.Settings().Workspaces.MaxPerUser; servers >= max {
		return nil, fail(http.StatusConflict, "workspace_limit", "You already have "+strconv.Itoa(max)+" workspaces, the most allowed", "MID-20261130-10", "max", strconv.Itoa(max))
	}
	root, ok, err := s.Store.ForNewRoot(ctx, "workspace")
	if err != nil {
		return nil, fail(500, "internal", "The workspace root could not be read", "MID-20261130-14")
	}
	if !ok {
		return nil, fail(http.StatusServiceUnavailable, "workspaces_not_set_up", "Workspaces are not set up: there is no workspace root", "MID-20261130-17")
	}
	ws, err := s.Store.CreateWorkspace(ctx, c.UserID, name, root.ID)
	if err != nil {
		return nil, fail(500, "internal", "The workspace could not be saved", "MID-20261130-21")
	}
	if aerr := s.fillWorkspace(diskPath(root.Folder, ws.Path)); aerr != nil {
		return nil, aerr
	}
	v := s.view(ws)
	return &v, nil
}

// fillWorkspace makes a new workspace's folder: CLAUDE.md from the guide template, skills/, and
// links where Claude Code, Codex and Pi look for skills.
func (s *Service) fillWorkspace(dir string) *apiError {
	if err := os.MkdirAll(filepath.Join(dir, "skills"), 0o755); err != nil {
		return fail(500, "internal", "The workspace folder could not be made", "MID-20261130-34")
	}
	guide, _ := os.ReadFile(filepath.Join(s.PromptDir, s.Settings().Workspaces.GuideTemplate))
	if len(guide) == 0 {
		guide = []byte("# About this workspace\n")
	}
	if err := os.WriteFile(filepath.Join(dir, "CLAUDE.md"), guide, 0o644); err != nil {
		return fail(500, "internal", "The workspace guide could not be written", "MID-20261130-41")
	}
	for _, link := range []string{".claude", ".agents", ".pi"} {
		if err := os.MkdirAll(filepath.Join(dir, link), 0o755); err != nil {
			return fail(500, "internal", "The workspace folder could not be made", "MID-20261130-45")
		}
		_ = os.Symlink(filepath.Join("..", "skills"), filepath.Join(dir, link, "skills"))
	}
	return nil
}

func (s *Service) ownWorkspace(ctx context.Context, c Caller, id int64, withDeleted bool) (Workspace, *apiError) {
	ws, ok, err := s.Store.GetWorkspace(ctx, id)
	if err != nil {
		return Workspace{}, fail(500, "internal", "The workspace could not be read", "MID-20261130-55")
	}
	if !ok || ws.UserID != c.UserID || (ws.DeletedAt != nil && !withDeleted) {
		return Workspace{}, fail(http.StatusNotFound, "not_found", "This workspace does not exist", "MID-20261130-58")
	}
	return ws, nil
}

// RenameWorkspace changes a server workspace's name; its folder stays where it is.
func (s *Service) RenameWorkspace(ctx context.Context, c Caller, id int64, name string) (*WorkspaceView, *apiError) {
	ws, err := s.ownWorkspace(ctx, c, id, false)
	if err != nil {
		return nil, err
	}
	if ws.Kind != "server" {
		return nil, badRequest("host_workspace_fixed", "A host workspace is named in the computer's configuration", "MID-20261130-70")
	}
	name = strings.TrimSpace(name)
	if err := s.checkWorkspaceName(ctx, c, name, id); err != nil {
		return nil, err
	}
	if rerr := s.Store.RenameWorkspace(ctx, id, name); rerr != nil {
		return nil, fail(500, "internal", "The workspace could not be renamed", "MID-20261130-77")
	}
	ws.Name = name
	v := s.view(ws)
	return &v, nil
}

// DeleteWorkspace moves a server workspace's folder to the trash; restoring it brings the
// workspace back.
func (s *Service) DeleteWorkspace(ctx context.Context, c Caller, id int64) *apiError {
	ws, err := s.ownWorkspace(ctx, c, id, false)
	if err != nil {
		return err
	}
	if ws.Kind != "server" {
		return badRequest("host_workspace_fixed", "A host workspace is named in the computer's configuration", "MID-20261130-92")
	}
	root, ok, rerr := s.Store.GetRoot(ctx, ws.RootID)
	if rerr != nil || !ok {
		return fail(500, "internal", "The workspace's file root could not be read", "MID-20261130-96")
	}
	disk := diskPath(root.Folder, ws.Path)
	count, size := 0, int64(0)
	_ = filepath.WalkDir(disk, func(p string, d fs.DirEntry, werr error) error {
		if werr == nil && !d.IsDir() {
			count++
			if info, ierr := d.Info(); ierr == nil {
				size += info.Size()
			}
		}
		return nil
	})
	unlock := s.lock(disk)
	defer unlock()
	item, ierr := s.Store.InsertTrash(ctx, TrashItem{RootID: root.ID, Path: ws.Path, IsFolder: true, FileCount: count, Size: size, DeletedBy: c.UserID})
	if ierr != nil {
		return fail(500, "internal", "The workspace could not be moved to the trash", "MID-20261130-13")
	}
	dir := s.trashDir(root.ID, item.ID)
	if merr := os.MkdirAll(dir, 0o755); merr == nil {
		if merr = moveAll(disk, filepath.Join(dir, baseRel(ws.Path))); merr == nil {
			if derr := s.Store.SetWorkspaceDeleted(ctx, id, true); derr == nil {
				s.stopWalls(disk)
				return nil
			}
		}
	}
	_ = s.Store.DeleteTrash(ctx, item.ID)
	return fail(500, "internal", "The workspace could not be moved to the trash", "MID-20261130-25")
}

func (s *Service) restoreWorkspace(ctx context.Context, c Caller, view *TrashView, item TrashItem) (*TrashView, *apiError) {
	ws, err := s.ownWorkspace(ctx, c, view.Location.RootID, true)
	if err != nil {
		return nil, err
	}
	if err := s.checkWorkspaceName(ctx, c, ws.Name, ws.ID); err != nil {
		return nil, err
	}
	root, ok, rerr := s.Store.GetRoot(ctx, ws.RootID)
	if rerr != nil || !ok {
		return nil, fail(500, "internal", "The workspace's file root could not be read", "MID-20261130-38")
	}
	disk := diskPath(root.Folder, ws.Path)
	if exists, _, _ := statItem(disk); exists {
		return nil, fail(http.StatusConflict, "restore_taken", "The workspace's folder is in use; it stays in the trash", "MID-20261130-42", "name", ws.Name)
	}
	_ = os.MkdirAll(filepath.Dir(disk), 0o755)
	dir := s.trashDir(item.RootID, item.ID)
	if merr := moveAll(filepath.Join(dir, baseRel(ws.Path)), disk); merr != nil {
		return nil, fail(500, "internal", "The workspace could not be restored", "MID-20261130-47")
	}
	_ = os.RemoveAll(dir)
	if derr := s.Store.SetWorkspaceDeleted(ctx, ws.ID, false); derr != nil {
		return nil, fail(500, "internal", "The workspace was restored, but could not be marked so", "MID-20261130-51")
	}
	_ = s.Store.DeleteTrash(ctx, item.ID)
	return view, nil
}

// SessionFolder is what the harness relay needs for a session in a workspace: the folder it works
// in, SemOS's guidance, whether it is a server workspace, and, when walled sessions are on and it
// is one, its folder list (openspec walled-off-sessions).
type SessionFolder struct {
	Cwd          string
	Instructions string
	Server       bool
	Wall         *Wall
}

// ResolveWorkspace returns the folder a session in a workspace works in and SemOS's guidance for
// it. The workspace must be the caller's and under its size limit.
func (s *Service) ResolveWorkspace(ctx context.Context, c Caller, id int64) (*SessionFolder, *apiError) {
	t, err := s.resolve(ctx, c, Location{Space: "workspace", RootID: id})
	if err != nil {
		return nil, err
	}
	if !t.Exists || !t.IsDir {
		return nil, fail(http.StatusNotFound, "not_found", "The workspace's folder is missing", "MID-20261130-75")
	}
	if v := s.view(*t.Workspace); v.OverLimit {
		gb := strconv.Itoa(v.MaxGB)
		return nil, fail(http.StatusConflict, "workspace_too_large", "The workspace is larger than "+gb+" GB; make it smaller first", "MID-20261130-79", "max", gb)
	}
	_ = s.Store.TouchWorkspace(ctx, id)
	out := &SessionFolder{Cwd: t.Disk, Server: t.Workspace.Kind == "server"}
	if out.Server && s.Settings().Walled {
		wall, werr := s.SessionWall(ctx, c, id)
		if werr != nil {
			return nil, werr
		}
		out.Wall = wall
	}
	out.Instructions = s.guidance(ctx, c, t.Disk, out.Wall)
	return out, nil
}

// guidance fills in the session prompt with the caller's folders, at their real server paths. A
// walled session's guidance lists only the shared folders on its folder list, and then the shared
// items the assistant cannot reach.
func (s *Service) guidance(ctx context.Context, c Caller, workspace string, wall *Wall) string {
	prompt := s.Settings().Workspaces.SessionPrompt
	if wall != nil {
		prompt = s.Settings().Workspaces.WalledSessionPrompt
	}
	text, err := os.ReadFile(filepath.Join(s.PromptDir, prompt))
	if err != nil {
		return ""
	}
	cloud := "(none)"
	if root, ok, cerr := s.Store.CloudRoot(ctx, c.UserID); cerr == nil && ok {
		cloud = filepath.Join(root.Folder, c.UserID) + string(filepath.Separator)
	}
	shared, unreachable := []string{}, []string{"  (none)"}
	if wall != nil {
		shared, unreachable = sharedLines(wall), unreachableLines(wall)
	} else if entries, serr := s.SharedTop(ctx, c); serr == nil {
		for _, e := range entries {
			root, ok, _ := s.Store.GetRoot(ctx, e.RootID)
			if !ok {
				continue
			}
			line := "  - " + e.Name + ": " + diskPath(root.Folder, e.Path)
			if e.Level == "view" {
				line += " (view only)"
			}
			shared = append(shared, line)
		}
	}
	if len(shared) == 0 {
		shared = []string{"  (none)"}
	}
	return strings.NewReplacer("{{workspace}}", workspace, "{{cloud_files}}", cloud, "{{shared_files}}", strings.Join(shared, "\n"),
		"{{unreachable_files}}", strings.Join(unreachable, "\n")).Replace(string(text))
}

// SyncHostWorkspaces registers the configured host workspaces. An entry that is not an existing
// absolute folder, has no owner, or overlaps another file root or the storage folder is skipped
// with an error in the log.
func (s *Service) SyncHostWorkspaces(ctx context.Context, logger ApiTypes.JimoLogger) {
	hosts := s.Settings().Workspaces.Host
	roots, err := s.Store.ListRoots(ctx)
	if err != nil {
		logger.Error("host workspaces not registered: file roots unreadable", "error", err, "loc", "MID-20261130-40")
		return
	}
	others := []Root{}
	for _, r := range roots {
		if r.Kind != "host" {
			others = append(others, r)
		}
	}
	valid := []HostEntry{}
	for _, h := range hosts {
		path := filepath.Clean(strings.TrimSpace(h.Path))
		if strings.TrimSpace(h.Name) == "" || strings.TrimSpace(h.Owner) == "" {
			logger.Error("host workspace skipped: name and owner are required", "name", h.Name, "loc", "MID-20261130-53")
			continue
		}
		if problem := rootFolderProblem(path, others, s.Settings().Files.StoreDir); problem != nil {
			logger.Error("host workspace skipped", "name", h.Name, "path", path, "reason", problem.Msg, "loc", problem.Loc)
			continue
		}
		logger.Info("********* host workspace registered: its sessions are not walled off *********", "name", h.Name, "path", path, "owner", h.Owner)
		valid = append(valid, HostEntry{Name: strings.TrimSpace(h.Name), Path: path, Owner: strings.TrimSpace(h.Owner)})
	}
	if err := s.Store.SyncHostWorkspaces(ctx, valid); err != nil {
		logger.Error("host workspaces not registered", "error", err, "loc", "MID-20261130-64")
	}
}

// MeasureWorkspaces records every server workspace's size.
func (s *Service) MeasureWorkspaces(ctx context.Context, logger ApiTypes.JimoLogger) {
	list, err := s.Store.ServerWorkspaces(ctx)
	if err != nil {
		logger.Error("workspace measuring failed", "error", err, "loc", "MID-20261130-72")
		return
	}
	for _, ws := range list {
		root, ok, rerr := s.Store.GetRoot(ctx, ws.RootID)
		if rerr != nil || !ok {
			continue
		}
		var size int64
		_ = filepath.WalkDir(diskPath(root.Folder, ws.Path), func(p string, d fs.DirEntry, werr error) error {
			if werr == nil && d.Type().IsRegular() {
				if info, ierr := d.Info(); ierr == nil {
					size += info.Size()
				}
			}
			return nil
		})
		_ = s.Store.SetWorkspaceSize(ctx, ws.ID, size)
	}
}

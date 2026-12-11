package cloudfiles

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Walled-off sessions (openspec walled-off-sessions). On a Linux server a Chat session in a
// server workspace runs in a container that holds only the folders on its folder list, at their
// real server paths.

// Mount is one folder of a walled session's container. Name, Level and Shared are for the
// guidance only and are not sent to the gateway.
type Mount struct {
	Path   string `json:"path"`
	RW     bool   `json:"rw"`
	Name   string `json:"-"`
	Level  Level  `json:"-"`
	Shared bool   `json:"-"`
}

// Unreachable is a shared item the user may use that the assistant cannot reach as granted: a
// folder grant without its subfolders, or a grant on a single file. Reach is the level at which a
// whole-folder grant around it still shows it to the assistant ("" when it does not).
type Unreachable struct {
	Path  string `json:"path"`
	Name  string `json:"-"`
	Level string `json:"level"`
	Reach string `json:"-"`
}

// Wall is a walled session's folder list, as the relay sends it to the gateway.
type Wall struct {
	User        string        `json:"user"`
	Workspace   int64         `json:"workspace"`
	Mounts      []Mount       `json:"mounts"`
	Unreachable []Unreachable `json:"unreachable"`
}

// within reports whether path is dir or inside it (both real server paths).
func within(path, dir string) bool {
	return path == dir || strings.HasPrefix(path, strings.TrimRight(dir, string(filepath.Separator))+string(filepath.Separator))
}

// reduceMounts drops a mount that lies inside, or is, another mount of the same or a higher
// level. A deeper mount with a higher level stays: Docker mounts parents first, so it wins.
func reduceMounts(mounts []Mount) []Mount {
	sort.SliceStable(mounts, func(i, j int) bool {
		if mounts[i].Path != mounts[j].Path {
			return mounts[i].Path < mounts[j].Path
		}
		return mounts[i].RW && !mounts[j].RW
	})
	kept := []Mount{}
	for _, m := range mounts {
		covered := false
		for _, k := range kept {
			if within(m.Path, k.Path) && (k.RW || !m.RW) {
				covered = true
				break
			}
		}
		if !covered {
			kept = append(kept, m)
		}
	}
	return kept
}

// SessionWall works out the folder list of a walled session in a server workspace: the
// workspace and the user's Cloud Files folder (read-write), and every shared folder or root that
// a grant with its subfolders gives the user (read-only for view, read-write for edit and own).
// Narrow grants are listed as unreachable.
func (s *Service) SessionWall(ctx context.Context, c Caller, workspaceID int64) (*Wall, *apiError) {
	t, err := s.resolve(ctx, c, Location{Space: "workspace", RootID: workspaceID})
	if err != nil {
		return nil, err
	}
	if t.Workspace.Kind != "server" {
		return nil, badRequest("host_workspace_unwalled", "A host workspace is not walled off", "MID-20261202-85")
	}
	mounts := []Mount{{Path: t.Disk, RW: true, Name: t.Workspace.Name, Level: LevelOwn}}
	if root, ok, cerr := s.Store.CloudRoot(ctx, c.UserID); cerr != nil {
		return nil, fail(500, "internal", "Cloud Files could not be read", "MID-20261202-89")
	} else if ok {
		folder := filepath.Join(root.Folder, c.UserID)
		if merr := os.MkdirAll(folder, 0o755); merr != nil {
			return nil, fail(500, "internal", "Your Cloud Files folder could not be made", "MID-20261202-93")
		}
		mounts = append(mounts, Mount{Path: folder, RW: true, Level: LevelOwn})
	}
	grants, gerr := s.Store.GrantsForCaller(ctx, c.UserID, c.Roles)
	if gerr != nil {
		return nil, fail(500, "internal", "Your shared folders could not be read", "MID-20261202-99")
	}
	roots := map[int64]Root{}
	narrow := []Unreachable{}
	narrowLevels := []Level{}
	for _, g := range grants {
		if !c.holds(g) {
			continue
		}
		root, seen := roots[g.RootID]
		if !seen {
			r, ok, rerr := s.Store.GetRoot(ctx, g.RootID)
			if rerr != nil || !ok || r.Kind != "shared" {
				continue
			}
			roots[g.RootID], root = r, r
		}
		disk := diskPath(root.Folder, g.Path)
		exists, isDir, _ := statItem(disk)
		if !exists {
			continue
		}
		name := baseRel(g.Path)
		if g.Path == "" {
			name = root.Name
		}
		level := ParseLevel(g.AccessLevel)
		if isDir && g.IncludeSubfolders {
			mounts = append(mounts, Mount{Path: disk, RW: level >= LevelEdit, Name: name, Level: level, Shared: true})
			continue
		}
		narrow = append(narrow, Unreachable{Path: disk, Name: name, Level: level.String()})
		narrowLevels = append(narrowLevels, level)
	}
	if s.Research != nil {
		mounts = append(mounts, s.Research.MountDirs(ctx, c)...)
	}
	wall := &Wall{User: c.UserID, Workspace: workspaceID, Mounts: reduceMounts(mounts), Unreachable: []Unreachable{}}
	for i, u := range narrow {
		reach := LevelNone
		for _, m := range wall.Mounts {
			if m.Shared && within(u.Path, m.Path) && m.Level > reach {
				reach = m.Level
			}
		}
		if reach >= narrowLevels[i] || (reach >= LevelEdit && narrowLevels[i] >= LevelEdit) {
			continue // a whole-folder grant around it already gives the assistant this much
		}
		if reach != LevelNone {
			u.Reach = reach.String()
		}
		wall.Unreachable = append(wall.Unreachable, u)
	}
	sort.Slice(wall.Unreachable, func(i, j int) bool { return wall.Unreachable[i].Path < wall.Unreachable[j].Path })
	return wall, nil
}

// sharedLines is the {{shared_files}} text of a walled session: only the shared folders on the
// folder list, each with its level.
func sharedLines(wall *Wall) []string {
	lines := []string{}
	for _, m := range wall.Mounts {
		if !m.Shared {
			continue
		}
		line := "  - " + m.Name + ": " + m.Path
		if !m.RW {
			line += " (view only)"
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		lines = append(lines, "  (none)")
	}
	return lines
}

// unreachableLines is the {{unreachable_files}} text of a walled session: the shared items the
// user may use that the assistant cannot reach, or can only read.
func unreachableLines(wall *Wall) []string {
	lines := []string{}
	for _, u := range wall.Unreachable {
		note := " (not available to you)"
		if u.Reach != "" {
			note = " (you can only read it)"
		}
		lines = append(lines, "  - "+u.Name+": "+u.Path+note)
	}
	if len(lines) == 0 {
		lines = append(lines, "  (none)")
	}
	return lines
}

// reachable reports whether a real server path is inside one of the wall's folders.
func (w *Wall) reachable(path string) bool {
	for _, m := range w.Mounts {
		if within(path, m.Path) {
			return true
		}
	}
	return false
}

// notReachable is the send-time warning for a docN path the user may read but the assistant
// cannot reach in a walled session.
func notReachable(path string) PathProblem {
	e := fail(http.StatusOK, "not_reachable", "The assistant cannot reach this file: it is shared with you without its folder", "MID-20261202-03")
	return PathProblem{Path: path, Code: e.Code, Message: e.Msg, Loc: e.Loc}
}

// stopWalls tells the walled gateways that access to these folders changed, so they stop every
// container holding them. It never blocks the change that caused it.
func (s *Service) stopWalls(paths ...string) {
	if s.StopWalls == nil || !s.Settings().Walled || len(paths) == 0 {
		return
	}
	s.StopWalls(paths)
}

// SessionFolderRef is a server workspace whose sessions the harness sessions index covers: its
// folder and, when walled sessions are on, its folder list as the workspace's user would get it.
type SessionFolderRef struct {
	Cwd  string
	Wall *Wall
}

// UsedSessionFolders lists the server workspaces used since a time (openspec walled-off-sessions,
// sessions index). roles gives each owner's roles, so the folder list matches the one the owner's
// own requests get; a workspace whose owner cannot be looked up is left out this time.
func (s *Service) UsedSessionFolders(ctx context.Context, since time.Time, roles func(userID string) ([]string, error), validRoles []string) ([]SessionFolderRef, error) {
	list, err := s.Store.ServerWorkspaces(ctx)
	if err != nil {
		return nil, err
	}
	out := []SessionFolderRef{}
	for _, ws := range list {
		if ws.LastUsedAt == nil || ws.LastUsedAt.Before(since) {
			continue
		}
		root, ok, rerr := s.Store.GetRoot(ctx, ws.RootID)
		if rerr != nil || !ok {
			continue
		}
		ref := SessionFolderRef{Cwd: diskPath(root.Folder, ws.Path)}
		if s.Settings().Walled {
			owned, lerr := roles(ws.UserID)
			if lerr != nil {
				continue
			}
			wall, werr := s.SessionWall(ctx, Caller{UserID: ws.UserID, Roles: owned, ValidRoles: validRoles}, ws.ID)
			if werr != nil {
				continue
			}
			ref.Wall = wall
		}
		out = append(out, ref)
	}
	return out, nil
}

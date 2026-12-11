package cloudfiles

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// GrantView is a grant as the Share dialog shows it.
type GrantView struct {
	Grant
	PrincipalName string `json:"principal_name"`
	// Inherited grants are on a folder above and are changed there.
	Inherited bool `json:"inherited"`
}

// ownTarget resolves a shared folder or file the caller owns.
func (s *Service) ownTarget(ctx context.Context, c Caller, loc Location) (*target, *apiError) {
	t, err := s.resolve(ctx, c, loc)
	if err != nil {
		return nil, err
	}
	if t.Loc.Space != "shared" {
		return nil, badRequest("cloud_private", "Cloud Files cannot be shared", "MID-20261130-27")
	}
	if err := need(t, LevelView); err != nil {
		return nil, err
	}
	if err := needExisting(t); err != nil {
		return nil, err
	}
	if t.Level < LevelOwn {
		return nil, fail(http.StatusForbidden, "not_owner", "Only owners can change who may use this item", "MID-20261130-36")
	}
	return t, nil
}

func (s *Service) grantViews(ctx context.Context, grants []Grant, inherited func(Grant) bool) []GrantView {
	ids := []string{}
	for _, g := range grants {
		if g.PrincipalType == "user" {
			ids = append(ids, g.Principal)
		}
	}
	names := s.names(ctx, ids)
	out := make([]GrantView, 0, len(grants))
	for _, g := range grants {
		name := g.Principal
		if g.PrincipalType == "user" && names[g.Principal] != "" {
			name = names[g.Principal]
		}
		out = append(out, GrantView{Grant: g, PrincipalName: name, Inherited: inherited(g)})
	}
	return out
}

// Grants lists the grants on a shared item and those it inherits from folders above.
func (s *Service) Grants(ctx context.Context, c Caller, loc Location) ([]GrantView, *apiError) {
	t, err := s.ownTarget(ctx, c, loc)
	if err != nil {
		return nil, err
	}
	shown := []Grant{}
	for _, g := range t.Grants {
		if g.Path == t.Rel || covers(g, t.Rel, t.IsDir) {
			shown = append(shown, g)
		}
	}
	return s.grantViews(ctx, shown, func(g Grant) bool { return g.Path != t.Rel }), nil
}

// isLastOwner reports whether g is the only own grant with subfolders on a shared root's top.
func isLastOwner(grants []Grant, g Grant) bool {
	if g.Path != "" || g.AccessLevel != "own" || !g.IncludeSubfolders {
		return false
	}
	for _, other := range grants {
		if other.ID != g.ID && other.Path == "" && other.AccessLevel == "own" && other.IncludeSubfolders {
			return false
		}
	}
	return true
}

// AddGrant gives a user or role a level on a shared item, or changes the level they have there.
func (s *Service) AddGrant(ctx context.Context, c Caller, loc Location, principalType, principal, level string, includeSubfolders bool) (*GrantView, *apiError) {
	t, err := s.ownTarget(ctx, c, loc)
	if err != nil {
		return nil, err
	}
	principal = strings.TrimSpace(principal)
	switch principalType {
	case "user":
		if principal == "" {
			return nil, badRequest("principal_missing", "Choose a user", "MID-20261130-98")
		}
	case "role":
		if !slices.ContainsFunc(c.ValidRoles, func(r string) bool { return strings.EqualFold(strings.TrimSpace(r), principal) }) {
			return nil, badRequest("role_unknown", "“"+principal+"” is not a role", "MID-20261130-02", "role", principal)
		}
	default:
		return nil, badRequest("principal_invalid", "A grant goes to a user or a role", "MID-20261130-05")
	}
	if ParseLevel(level) == LevelNone {
		return nil, badRequest("level_invalid", "The level must be view, edit or own", "MID-20261130-08")
	}
	if !t.IsDir {
		includeSubfolders = false
	}
	for _, g := range t.Grants {
		if g.Path == t.Rel && g.PrincipalType == principalType && g.Principal == principal &&
			isLastOwner(t.Grants, g) && (level != "own" || !includeSubfolders) {
			return nil, fail(http.StatusConflict, "last_owner", "A shared root must keep at least one owner", "MID-20261130-16")
		}
	}
	saved, serr := s.Store.SaveGrant(ctx, Grant{RootID: t.Root.ID, Path: t.Rel, PrincipalType: principalType, Principal: principal,
		AccessLevel: level, IncludeSubfolders: includeSubfolders, CreatedBy: c.UserID})
	if serr != nil {
		return nil, fail(500, "internal", "The grant could not be saved", "MID-20261130-22")
	}
	for _, g := range t.Grants {
		// A lowered grant takes effect in walled sessions at once.
		if g.Path == t.Rel && g.PrincipalType == principalType && g.Principal == principal &&
			(ParseLevel(level) < ParseLevel(g.AccessLevel) || (g.IncludeSubfolders && !includeSubfolders)) {
			s.stopWalls(t.Disk)
		}
	}
	s.accessChanged(saved)
	s.logGrant(ctx, c, t, EventShare, saved)
	views := s.grantViews(ctx, []Grant{saved}, func(Grant) bool { return false })
	return &views[0], nil
}

// RemoveGrant removes a grant from an item the caller owns.
func (s *Service) RemoveGrant(ctx context.Context, c Caller, id int64) (*Grant, *apiError) {
	g, found, err := s.Store.GetGrant(ctx, id)
	if err != nil {
		return nil, fail(500, "internal", "The grant could not be read", "MID-20261130-41")
	}
	if !found {
		return nil, fail(http.StatusNotFound, "not_found", "This grant does not exist", "MID-20261130-44")
	}
	t, terr := s.ownTarget(ctx, c, Location{Space: "shared", RootID: g.RootID, Path: g.Path})
	if terr != nil {
		return nil, terr
	}
	if isLastOwner(t.Grants, g) {
		return nil, fail(http.StatusConflict, "last_owner", "A shared root must keep at least one owner", "MID-20261130-51")
	}
	if derr := s.Store.DeleteGrant(ctx, id); derr != nil {
		return nil, fail(500, "internal", "The grant could not be removed", "MID-20261130-54")
	}
	s.stopWalls(t.Disk)
	s.accessChanged(g)
	s.logGrant(ctx, c, t, EventUnshare, g)
	return &g, nil
}

// logGrant logs a grant added, changed or removed, naming whom it is for and its level.
func (s *Service) logGrant(ctx context.Context, c Caller, t *target, kind string, g Grant) {
	if !s.syncs(t.Root) {
		return
	}
	who := "role " + g.Principal
	if g.PrincipalType == "user" {
		who = s.holderName(ctx, g.Principal)
	}
	detail := who + ", " + g.AccessLevel
	if g.IncludeSubfolders {
		detail += ", with subfolders"
	}
	s.event(ctx, s.originFor(ctx, c.UserID, SourceExplorer), t.Root, t.RootPath, kind, detail)
}

// accessChanged tells the sync event streams that who may see part of a root changed: the user of
// a user grant, or everyone whose view holds the root for a role grant.
func (s *Service) accessChanged(g Grant) {
	n := Notice{Kind: NoticeResync, RootID: g.RootID}
	if g.PrincipalType == "user" {
		n.UserID = g.Principal
	}
	s.Hub.Publish(n)
}

// OwnsAny reports whether the caller owns at least one shared item; only owners may search
// users for the Share dialog.
func (s *Service) OwnsAny(ctx context.Context, c Caller) (bool, *apiError) {
	grants, err := s.Store.GrantsForCaller(ctx, c.UserID, c.Roles)
	if err != nil {
		return false, fail(500, "internal", "Your grants could not be read", "MID-20261130-93")
	}
	for _, g := range grants {
		if c.holds(g) && g.AccessLevel == "own" {
			return true, nil
		}
	}
	return false, nil
}

// SharedTop lists the Shared Files top level.
func (s *Service) SharedTop(ctx context.Context, c Caller) ([]Entry, *apiError) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	grants, err := s.Store.GrantsForCaller(ctx, c.UserID, c.Roles)
	if err != nil {
		return nil, fail(500, "internal", "Your shared folders could not be read", "MID-20261130-10")
	}
	roots := map[int64]Root{}
	names := map[int64]string{}
	for _, g := range grants {
		if _, seen := roots[g.RootID]; !seen {
			if root, ok, rerr := s.Store.GetRoot(ctx, g.RootID); rerr == nil && ok && root.Kind == "shared" {
				roots[root.ID], names[root.ID] = root, root.Name
			}
		}
	}
	mine := []Grant{}
	for _, g := range grants {
		if _, ok := roots[g.RootID]; ok {
			mine = append(mine, g)
		}
	}
	hide := s.Settings().Explorer.Hide
	entries := TopEntries(c, mine, names, func(root int64, rel string) bool {
		_, isDir, _ := statItem(diskPath(roots[root].Folder, rel))
		return isDir
	})
	out := []Entry{}
	for _, e := range entries {
		exists, _, _ := statItem(diskPath(roots[e.RootID].Folder, e.Path))
		if exists && !hiddenPath(e.Path, hide) {
			out = append(out, e)
		}
	}
	return out, nil
}

// PathProblem is a docN line the send-time check refused.
type PathProblem struct {
	Path    string `json:"path"`
	Code    string `json:"code"`
	Message string `json:"error"`
	Loc     string `json:"loc"`
}

// DraftRef is an attached file the caller has an unsynced draft of.
type DraftRef struct {
	Path     string   `json:"path"`
	Location Location `json:"location"`
}

// CheckPaths checks the paths of a message's docN lines. A path inside a file root must exist
// and be visible to the caller; paths outside every file root are not judged here. It also names
// the attached files the caller has a draft of, since the assistant reads the synced file. For a
// walled session in a server workspace (workspaceID > 0), a path the caller may see that is not on
// the session's folder list is returned as a warning: the assistant cannot reach it.
func (s *Service) CheckPaths(ctx context.Context, c Caller, paths []string, workspaceID int64) ([]PathProblem, []DraftRef, []PathProblem, *apiError) {
	roots, err := s.Store.ListRoots(ctx)
	if err != nil {
		return nil, nil, nil, fail(500, "internal", "The file roots could not be read", "MID-20261130-64")
	}
	var wall *Wall
	if workspaceID > 0 && s.Settings().Walled {
		if ws, ok, werr := s.Store.GetWorkspace(ctx, workspaceID); werr == nil && ok && ws.Kind == "server" {
			wall, _ = s.SessionWall(ctx, c, workspaceID)
		}
	}
	pl := s.placesOf(ctx, c)
	problems, drafts, warnings := []PathProblem{}, []DraftRef{}, []PathProblem{}
	add := func(p string, e *apiError) {
		problems = append(problems, PathProblem{Path: p, Code: e.Code, Message: e.Msg, Loc: e.Loc})
	}
	for _, p := range paths {
		clean := filepath.Clean(strings.TrimSpace(p))
		if !filepath.IsAbs(clean) {
			continue
		}
		if s.Research != nil {
			if matched, hasDraft, rloc, rerr := s.Research.CheckDiskPath(ctx, c, clean); matched {
				if rerr != nil {
					add(p, rerr)
				} else {
					if wall != nil && !wall.reachable(clean) {
						warnings = append(warnings, notReachable(p))
					}
					if hasDraft {
						drafts = append(drafts, DraftRef{Path: p, Location: rloc})
					}
				}
				continue
			}
		}
		for _, root := range roots {
			rel, rerr := filepath.Rel(root.Folder, clean)
			if rerr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				continue
			}
			rel = filepath.ToSlash(rel)
			if rel == "." {
				rel = ""
			}
			loc, _, ok := pl.locate(root, rel)
			if !ok {
				add(p, fail(http.StatusForbidden, "not_allowed", "This file is not yours", "MID-20261130-93"))
				break
			}
			t, terr := s.resolve(ctx, c, loc)
			if terr == nil {
				terr = need(t, LevelView)
			}
			if terr == nil && !t.Exists {
				terr = fail(http.StatusNotFound, "not_found", "This file does not exist", "MID-20261130-01")
			}
			if terr != nil {
				add(p, terr)
				break
			}
			if wall != nil && !wall.reachable(t.Disk) {
				warnings = append(warnings, notReachable(p))
			}
			if !t.IsDir {
				if _, found, derr := s.Store.GetDraft(ctx, c.UserID, t.Root.ID, t.RootPath); derr == nil && found {
					drafts = append(drafts, DraftRef{Path: p, Location: t.Loc})
				}
			}
			break
		}
	}
	return problems, drafts, warnings, nil
}

// rootFolderProblem checks a folder for a new or changed file root: absolute, an existing
// folder, not inside or around another root, and not around or inside the storage folder.
func rootFolderProblem(folder string, others []Root, storeDir string) *apiError {
	if !filepath.IsAbs(folder) {
		return badRequest("folder_relative", "The folder must be an absolute path", "MID-20261130-25")
	}
	info, err := os.Stat(folder)
	if err != nil || !info.IsDir() {
		return badRequest("folder_missing", "The folder does not exist on the server", "MID-20261130-29")
	}
	overlaps := func(a, b string) bool {
		a, b = filepath.Clean(a), filepath.Clean(b)
		return a == b || strings.HasPrefix(a, b+string(filepath.Separator)) || strings.HasPrefix(b, a+string(filepath.Separator))
	}
	for _, r := range others {
		if overlaps(folder, r.Folder) {
			return badRequest("folder_overlaps", "The folder overlaps the file root “"+r.Name+"”", "MID-20261130-37", "name", r.Name)
		}
	}
	if storeDir != "" && overlaps(folder, storeDir) {
		return badRequest("folder_store", "The folder overlaps the storage folder for trash and versions", "MID-20261130-41")
	}
	return nil
}

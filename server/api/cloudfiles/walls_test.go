package cloudfiles

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	appconfig "github.com/chendingplano/deepdoc/server/cmd/config"
	"github.com/chendingplano/shared/go/api/loggerutil"
)

// wallFixture gives bob (role engineer) two server workspaces and a set of grants on the Team root:
//   - role engineer: view on Projects with subfolders
//   - bob: edit on Projects/Pumps with subfolders, view on Projects/Pumps/Sub and Projects/Deep
//     with subfolders (both already covered), edit on Reports without subfolders, own on the file
//     Projects/notes.md, view on the file Projects/x.md
//   - alice: own on Secret with subfolders
func wallFixture(t *testing.T) (*fixture, int64, int64) {
	t.Helper()
	f := newFixture(t)
	f.walled = true
	f.workspaceRoot(t)
	ctx := context.Background()
	for _, p := range []string{"Projects/Pumps/Sub/a.md", "Projects/Deep/d.md", "Projects/notes.md", "Projects/x.md", "Reports/r.md", "Reports/Inner/i.md", "Secret/s.md"} {
		f.write(t, f.shared(p), "x")
	}
	f.grant(t, "Projects", "role", "engineer", "view", true)
	f.grant(t, "Projects/Pumps", "user", bob.UserID, "edit", true)
	f.grant(t, "Projects/Pumps/Sub", "user", bob.UserID, "view", true)
	f.grant(t, "Projects/Deep", "user", bob.UserID, "view", true)
	f.grant(t, "Reports", "user", bob.UserID, "edit", false)
	f.grant(t, "Projects/notes.md", "user", bob.UserID, "own", false)
	f.grant(t, "Projects/x.md", "user", bob.UserID, "view", false)
	f.grant(t, "Secret", "user", alice.UserID, "own", true)
	list, err := f.s.Workspaces(ctx, bob)
	ok(t, err)
	other, err := f.s.CreateWorkspace(ctx, bob, "Valves")
	ok(t, err)
	_ = os.WriteFile(filepath.Join(f.s.PromptDir, "walled.md"), []byte("WS={{workspace}}\nSHARED:\n{{shared_files}}\nUNREACHABLE:\n{{unreachable_files}}\n"), 0o644)
	return f, list.Workspaces[0].ID, other.ID
}

func mountText(w *Wall) []string {
	out := []string{}
	for _, m := range w.Mounts {
		mode := "ro"
		if m.RW {
			mode = "rw"
		}
		out = append(out, m.Path+" "+mode)
	}
	return out
}

func TestSessionWallFollowsTheGrants(t *testing.T) {
	f, main, valves := wallFixture(t)
	ctx := context.Background()
	wall, err := f.s.SessionWall(ctx, bob, main)
	ok(t, err)
	ws, _, _ := f.store.GetWorkspace(ctx, main)
	workspace := filepath.Join(filepath.Dir(f.storeDir), "workspaces", filepath.FromSlash(ws.Path))
	want := []string{f.cloud(bob, "") + " rw", f.shared("Projects") + " ro", f.shared("Projects/Pumps") + " rw", workspace + " rw"}
	got := mountText(wall)
	slices.Sort(want)
	slices.Sort(got)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("mounts:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if wall.User != bob.UserID || wall.Workspace != main {
		t.Fatalf("wall names %s %d", wall.User, wall.Workspace)
	}
	// The other workspace, alice's grant and the storage folder are not on the list.
	for _, m := range wall.Mounts {
		if strings.Contains(m.Path, "ws-"+strconv.FormatInt(valves, 10)) || strings.Contains(m.Path, "Secret") || strings.HasPrefix(m.Path, f.storeDir) {
			t.Fatalf("mount %s must not be there", m.Path)
		}
	}
	// Narrow grants: Reports (edit, no subfolders) is out of reach; notes.md (own) is readable only
	// through the view grant on Projects; x.md (view) is fully reachable and not listed.
	if len(wall.Unreachable) != 2 || wall.Unreachable[0].Path != f.shared("Projects/notes.md") || wall.Unreachable[0].Reach != "view" ||
		wall.Unreachable[1].Path != f.shared("Reports") || wall.Unreachable[1].Reach != "" || wall.Unreachable[1].Level != "edit" {
		t.Fatalf("unreachable = %+v", wall.Unreachable)
	}
}

func TestSessionWallWithoutCloudFilesAndForHostWorkspaces(t *testing.T) {
	f, main, _ := wallFixture(t)
	ctx := context.Background()
	ok(t, nilErr(f.store.DeleteRoot(ctx, f.userRoot.ID)))
	f.store.users = map[string]int64{}
	wall, err := f.s.SessionWall(ctx, bob, main)
	ok(t, err)
	for _, m := range wall.Mounts {
		if strings.HasPrefix(m.Path, f.userDir) {
			t.Fatalf("no Cloud Files root, yet %s is mounted", m.Path)
		}
	}
	if len(wall.Mounts) != 3 {
		t.Fatalf("mounts = %v", mountText(wall))
	}
	// Another user's workspace is refused; a host workspace is never walled.
	_, err = f.s.SessionWall(ctx, alice, main)
	if err == nil || err.Code != "not_found" {
		t.Fatalf("alice asking for bob's workspace: %v", err)
	}
	code := filepath.Join(filepath.Dir(f.storeDir), "code")
	f.write(t, filepath.Join(code, "main.go"), "package main")
	f.hosts = []appconfig.HostWorkspace{{Name: "SemOS", Path: code, Owner: bob.UserID}}
	f.s.SyncHostWorkspaces(ctx, loggerutil.CreateDefaultLogger("20261202-906"))
	list, _ := f.s.Workspaces(ctx, bob)
	for _, w := range list.Workspaces {
		if w.Kind == "host" {
			_, err = f.s.SessionWall(ctx, bob, w.ID)
			if err == nil || err.Code != "host_workspace_unwalled" || !strings.Contains(err.Msg, "(MID-20261202-") {
				t.Fatalf("host workspace: %v", err)
			}
			folder, rerr := f.s.ResolveWorkspace(ctx, bob, w.ID)
			ok(t, rerr)
			if folder.Server || folder.Wall != nil {
				t.Fatalf("host workspace resolved as %+v", folder)
			}
			return
		}
	}
	t.Fatal("no host workspace")
}

func nilErr(err error) *apiError {
	if err != nil {
		return fail(500, "internal", err.Error(), "MID-20261202-00")
	}
	return nil
}

func TestWalledGuidanceNamesOnlyReachableFolders(t *testing.T) {
	f, main, _ := wallFixture(t)
	ctx := context.Background()
	folder, err := f.s.ResolveWorkspace(ctx, bob, main)
	ok(t, err)
	if folder.Wall == nil || !folder.Server {
		t.Fatalf("walled server workspace: %+v", folder)
	}
	g := folder.Instructions
	for _, want := range []string{
		"Projects: " + f.shared("Projects") + " (view only)",
		"Pumps: " + f.shared("Projects/Pumps") + "\n",
		"UNREACHABLE:\n  - notes.md: " + f.shared("Projects/notes.md") + " (you can only read it)\n  - Reports: " + f.shared("Reports") + " (not available to you)",
	} {
		if !strings.Contains(g, want) {
			t.Fatalf("guidance lacks %q:\n%s", want, g)
		}
	}
	if strings.Contains(g, "Deep") || strings.Contains(g, "Sub") || strings.Contains(g, "x.md") {
		t.Fatalf("covered grants listed:\n%s", g)
	}
	// Walled sessions off: the ordinary guidance, no folder list.
	f.walled = false
	folder, err = f.s.ResolveWorkspace(ctx, bob, main)
	ok(t, err)
	if folder.Wall != nil || strings.Contains(folder.Instructions, "UNREACHABLE") || !strings.Contains(folder.Instructions, "Reports: "+f.shared("Reports")) {
		t.Fatalf("unwalled guidance:\n%s", folder.Instructions)
	}
}

func TestCheckPathsWarnsAboutPathsTheAssistantCannotReach(t *testing.T) {
	f, main, _ := wallFixture(t)
	ctx := context.Background()
	paths := []string{f.shared("Reports/r.md"), f.shared("Projects/x.md"), f.shared("Reports/Inner/i.md"), f.shared("Secret/s.md")}
	problems, _, warnings, err := f.s.CheckPaths(ctx, bob, paths, main)
	ok(t, err)
	if len(warnings) != 1 || warnings[0].Path != f.shared("Reports/r.md") || warnings[0].Code != "not_reachable" || !strings.Contains(warnings[0].Message, "(MID-20261202-") {
		t.Fatalf("warnings = %+v", warnings)
	}
	// Reports/Inner and Secret are not bob's to read at all: refused, not warned.
	if len(problems) != 2 {
		t.Fatalf("problems = %+v", problems)
	}
	if _, _, warnings, _ = f.s.CheckPaths(ctx, bob, paths, 0); len(warnings) != 0 {
		t.Fatalf("no workspace named, yet warnings %+v", warnings)
	}
	f.walled = false
	if _, _, warnings, _ = f.s.CheckPaths(ctx, bob, paths, main); len(warnings) != 0 {
		t.Fatalf("unwalled, yet warnings %+v", warnings)
	}
}

type stopRecorder struct {
	mu    sync.Mutex
	paths []string
}

func (r *stopRecorder) stop(paths []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.paths = append(r.paths, paths...)
}

func (r *stopRecorder) take() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.paths
	r.paths = nil
	return out
}

func TestAccessChangesStopWalledSessions(t *testing.T) {
	f, main, valves := wallFixture(t)
	ctx := context.Background()
	rec := &stopRecorder{}
	f.s.StopWalls = rec.stop
	f.grant(t, "Projects", "user", owner.UserID, "own", true)
	expect := func(what string, want ...string) {
		t.Helper()
		if got := rec.take(); strings.Join(got, ",") != strings.Join(want, ",") {
			t.Fatalf("%s: stopped %v, want %v", what, got, want)
		}
	}
	shared := func(p string) Location { return Location{Space: "shared", RootID: f.sharedRoot.ID, Path: p} }
	// Raising a grant changes nothing that runs; lowering it, or dropping its subfolders, stops.
	_, err := f.s.AddGrant(ctx, owner, shared("Projects/Pumps"), "user", bob.UserID, "own", true)
	ok(t, err)
	expect("raised grant")
	_, err = f.s.AddGrant(ctx, owner, shared("Projects/Pumps"), "user", bob.UserID, "view", true)
	ok(t, err)
	expect("lowered grant", f.shared("Projects/Pumps"))
	_, err = f.s.AddGrant(ctx, owner, shared("Projects/Pumps"), "user", bob.UserID, "view", false)
	ok(t, err)
	expect("subfolders dropped", f.shared("Projects/Pumps"))
	grants, err := f.s.Grants(ctx, owner, shared("Projects/Deep"))
	ok(t, err)
	for _, g := range grants {
		if g.Path == "Projects/Deep" {
			_, err = f.s.RemoveGrant(ctx, owner, g.ID)
			ok(t, err)
		}
	}
	expect("removed grant", f.shared("Projects/Deep"))
	_, err = f.s.Rename(ctx, owner, shared("Projects/Deep"), "Deeper")
	ok(t, err)
	expect("renamed folder", f.shared("Projects/Deep"))
	ok(t, f.s.Delete(ctx, owner, shared("Projects/Deeper")))
	expect("deleted folder", f.shared("Projects/Deeper"))
	ok(t, f.s.Delete(ctx, owner, shared("Projects/x.md")))
	expect("deleted file")
	ws, _, _ := f.store.GetWorkspace(ctx, valves)
	ok(t, f.s.DeleteWorkspace(ctx, bob, valves))
	expect("deleted workspace", filepath.Join(filepath.Dir(f.storeDir), "workspaces", filepath.FromSlash(ws.Path)))
	// Walled sessions off: nobody is told.
	f.walled = false
	_, err = f.s.AddGrant(ctx, owner, shared("Projects"), "role", "engineer", "view", false)
	ok(t, err)
	expect("walled sessions off")
	_ = main
}

func TestUsedSessionFoldersCarryTheOwnersFolderList(t *testing.T) {
	f, main, valves := wallFixture(t)
	ctx := context.Background()
	ok(t, nilErr(f.store.TouchWorkspace(ctx, main)))
	f.clock = f.clock.Add(2 * time.Hour)
	roles := func(user string) ([]string, error) { return bob.Roles, nil }
	refs, err := f.s.UsedSessionFolders(ctx, f.clock.Add(-3*time.Hour), roles, bob.ValidRoles)
	if err != nil {
		t.Fatal(err)
	}
	// Only the workspace used in the window; its folder list is the one bob's own requests get.
	if len(refs) != 1 || refs[0].Wall == nil {
		t.Fatalf("refs = %+v", refs)
	}
	own, aerr := f.s.SessionWall(ctx, bob, main)
	ok(t, aerr)
	if strings.Join(mountText(refs[0].Wall), "\n") != strings.Join(mountText(own), "\n") || !strings.HasSuffix(refs[0].Cwd, "/ws-"+strconv.FormatInt(main, 10)) {
		t.Fatalf("folder %s, list %v; bob's own list %v", refs[0].Cwd, mountText(refs[0].Wall), mountText(own))
	}
	_ = valves // created, never used: not listed
	if refs, _ = f.s.UsedSessionFolders(ctx, f.clock.Add(-time.Hour), roles, bob.ValidRoles); len(refs) != 0 {
		t.Fatalf("nothing used in the last hour, yet %+v", refs)
	}
	// Walled sessions off: the folder without a list.
	f.walled = false
	if refs, _ = f.s.UsedSessionFolders(ctx, f.clock.Add(-3*time.Hour), roles, bob.ValidRoles); len(refs) != 1 || refs[0].Wall != nil {
		t.Fatalf("unwalled refs = %+v", refs)
	}
}

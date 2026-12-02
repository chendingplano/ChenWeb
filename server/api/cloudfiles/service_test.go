package cloudfiles

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	appconfig "github.com/chendingplano/deepdoc/server/cmd/config"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/chendingplano/shared/go/api/loggerutil"
	"github.com/labstack/echo/v4"
)

type fixture struct {
	s          *Service
	store      *memStore
	userRoot   Root
	sharedRoot Root
	userDir    string
	sharedDir  string
	storeDir   string
	clock      time.Time
	hosts      []appconfig.HostWorkspace
	walled     bool
}

var (
	alice = Caller{UserID: "u-alice", ValidRoles: []string{"engineer", "admin"}}
	bob   = Caller{UserID: "u-bob", Roles: []string{"engineer"}, ValidRoles: []string{"engineer", "admin"}}
	owner = Caller{UserID: "u-owner", ValidRoles: []string{"engineer", "admin"}}
	boss  = Caller{UserID: "u-boss", Roles: []string{"admin"}, ValidRoles: []string{"engineer", "admin"}, Admin: true}
)

func newFixture(t *testing.T) *fixture {
	t.Helper()
	base := t.TempDir()
	f := &fixture{userDir: filepath.Join(base, "users"), sharedDir: filepath.Join(base, "shared"), storeDir: filepath.Join(base, "store"),
		clock: time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)}
	for _, d := range []string{f.userDir, f.sharedDir, f.storeDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	now := func() time.Time { return f.clock }
	f.store = newMemStore(now)
	ctx := context.Background()
	f.userRoot, _ = f.store.CreateRoot(ctx, Root{Name: "Users", Folder: f.userDir, Kind: "user"}, "")
	f.sharedRoot, _ = f.store.CreateRoot(ctx, Root{Name: "Team", Folder: f.sharedDir, Kind: "shared"}, owner.UserID)
	preview := filepath.Join(base, "preview")
	f.s = &Service{Store: f.store, Now: now, Settings: func() Settings {
		return Settings{
			Explorer: appconfig.ExplorerConfigSection{Hide: appconfig.DefaultExplorerHide, PreviewMaxMB: 1, EditMaxMB: 2, UploadMaxMB: 1,
				ConvertTimeoutSeconds: 30, OfficeConverter: "soffice", DraftSeconds: 2, PreviewDir: preview},
			Files: appconfig.CloudFilesConfigSection{StoreDir: f.storeDir, NameMaxChars: 80, PathMaxChars: 200, TrashDays: 30,
				VersionWindowMinutes: 10, VersionDays: 30, VersionMax: 100},
			Workspaces: appconfig.WorkspacesConfigSection{MaxPerUser: 3, MaxGB: 1, SessionPrompt: "session.md", WalledSessionPrompt: "walled.md",
				GuideTemplate: "guide.md", Host: f.hosts},
			Walled: f.walled,
		}
	}}
	f.s.PromptDir = filepath.Join(base, "prompts")
	_ = os.MkdirAll(f.s.PromptDir, 0o755)
	_ = os.WriteFile(filepath.Join(f.s.PromptDir, "guide.md"), []byte("# Guide for this workspace\n"), 0o644)
	_ = os.WriteFile(filepath.Join(f.s.PromptDir, "session.md"), []byte("WS={{workspace}}\nCLOUD={{cloud_files}}\nSHARED:\n{{shared_files}}\n"), 0o644)
	return f
}

func (f *fixture) write(t *testing.T, disk, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(disk), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(disk, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) cloud(user Caller, rel string) string {
	return filepath.Join(f.userDir, user.UserID, filepath.FromSlash(rel))
}

func (f *fixture) shared(rel string) string {
	return filepath.Join(f.sharedDir, filepath.FromSlash(rel))
}

func (f *fixture) grant(t *testing.T, path, ptype, principal, level string, sub bool) Grant {
	t.Helper()
	g, err := f.store.SaveGrant(context.Background(), Grant{RootID: f.sharedRoot.ID, Path: path, PrincipalType: ptype, Principal: principal, AccessLevel: level, IncludeSubfolders: sub})
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func cloudLoc(p string) Location { return Location{Space: "cloud", Path: p} }

func names(l *Listing) string {
	out := []string{}
	for _, it := range l.Items {
		out = append(out, it.Name)
	}
	return strings.Join(out, ",")
}

func wantCode(t *testing.T, err *apiError, code string) {
	t.Helper()
	if err == nil || err.Code != code {
		t.Fatalf("got %v, want code %s", err, code)
	}
	if !strings.Contains(err.Msg, "(MID-20261130-") {
		t.Fatalf("message %q has no message ID", err.Msg)
	}
}

func ok(t *testing.T, err *apiError) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected refusal: %v", err)
	}
}

func TestStorageFolderRequired(t *testing.T) {
	f := newFixture(t)
	settings := f.s.Settings()
	settings.Files.StoreDir = ""
	f.s.Settings = func() Settings { return settings }
	_, err := f.s.List(context.Background(), alice, cloudLoc(""))
	wantCode(t, err, "not_set_up")
}

func TestCloudFilesArePrivate(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.write(t, f.cloud(alice, "notes/plan.md"), "secret")
	l, err := f.s.List(ctx, alice, cloudLoc("notes"))
	ok(t, err)
	if names(l) != "plan.md" || !strings.HasSuffix(l.Items[0].AssistantPath, filepath.Join("u-alice", "notes", "plan.md")) {
		t.Fatalf("alice's listing: %+v", l.Items)
	}
	l, err = f.s.List(ctx, bob, cloudLoc(""))
	ok(t, err)
	if names(l) != "" {
		t.Fatalf("bob sees %s in his own Cloud Files", names(l))
	}
	_, err = f.s.Text(ctx, bob, cloudLoc("../u-alice/notes/plan.md"))
	wantCode(t, err, "path_invalid")
	// Being an administrator gives nothing.
	_, err = f.s.List(ctx, boss, Location{Space: "shared", RootID: f.sharedRoot.ID})
	wantCode(t, err, "not_found")
}

func TestListHidesAndSorts(t *testing.T) {
	f := newFixture(t)
	f.write(t, f.cloud(alice, ".env"), "x")
	f.write(t, f.cloud(alice, "app.local.toml"), "x")
	f.write(t, f.cloud(alice, "node_modules/a.js"), "x")
	f.write(t, f.cloud(alice, "b.md"), "x")
	f.write(t, f.cloud(alice, "Zeta/c.md"), "x")
	f.write(t, f.cloud(alice, "a.txt"), "x")
	l, err := f.s.List(context.Background(), alice, cloudLoc(""))
	ok(t, err)
	if names(l) != "Zeta,a.txt,b.md" {
		t.Fatalf("listing = %s", names(l))
	}
	_, err = f.s.Text(context.Background(), alice, cloudLoc(".env"))
	wantCode(t, err, "path_hidden")
	_, err = f.s.Text(context.Background(), alice, cloudLoc("app.local.toml"))
	wantCode(t, err, "not_found")
}

func TestTextPreview(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	big := strings.Repeat("a", 1<<20) + "END"
	f.write(t, f.cloud(alice, "server.log"), big)
	f.write(t, f.cloud(alice, "data.bin"), "\x00\x01\x02")
	f.write(t, f.cloud(alice, "README"), "plain text\r\nline")
	res, err := f.s.Text(ctx, alice, cloudLoc("server.log"))
	ok(t, err)
	if !res.Truncated || !res.FromEnd || !strings.HasSuffix(res.Text, "END") || res.Editable {
		t.Fatalf("log preview: truncated=%v fromEnd=%v editable=%v", res.Truncated, res.FromEnd, res.Editable)
	}
	res, err = f.s.Text(ctx, alice, cloudLoc("data.bin"))
	ok(t, err)
	if !res.Binary {
		t.Fatal("binary file shown as text")
	}
	res, err = f.s.Text(ctx, alice, cloudLoc("README"))
	ok(t, err)
	if res.Binary || res.LineEnding != "crlf" || res.Editable {
		t.Fatalf("README: %+v (unknown kinds are previewed, not edited)", res)
	}
}

func TestMakeAndNamingRules(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	_, err := f.s.MakeFile(ctx, alice, cloudLoc(""), "Report.md")
	ok(t, err)
	_, err = f.s.MakeFile(ctx, alice, cloudLoc(""), "report.md")
	wantCode(t, err, "name_taken")
	_, err = f.s.MakeFolder(ctx, alice, cloudLoc(""), "résumé")
	wantCode(t, err, "name_bad_char")
	_, err = f.s.MakeFolder(ctx, alice, cloudLoc(""), "报告")
	ok(t, err)
	item, err := f.s.Rename(ctx, alice, cloudLoc("Report.md"), "report.md")
	ok(t, err)
	if item.Name != "report.md" {
		t.Fatalf("rename = %+v", item)
	}
}

func TestSyncKeepsVersionsAndDetectsChanges(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	disk := f.cloud(alice, "plan.md")
	f.write(t, disk, "v1")
	loc := cloudLoc("plan.md")
	text, err := f.s.Text(ctx, alice, loc)
	ok(t, err)
	if !text.Editable {
		t.Fatal("plan.md should be editable")
	}
	_, err = f.s.SaveDraft(ctx, alice, loc, "v2", text.Fingerprint, "ed1", false)
	ok(t, err)
	res, err := f.s.Sync(ctx, alice, loc, "v2", text.Fingerprint, "normal")
	ok(t, err)
	if got, _ := os.ReadFile(disk); string(got) != "v2" {
		t.Fatalf("file = %q", got)
	}
	vs, err := f.s.Versions(ctx, alice, loc)
	ok(t, err)
	if len(vs) != 2 || vs[0].Source != "explorer" || vs[1].Source != "server" || !vs[0].Newest {
		t.Fatalf("versions after the first sync: %+v", vs)
	}
	if d, _ := f.s.GetDraft(ctx, alice, loc); d != nil {
		t.Fatal("the draft must be gone after a sync")
	}
	// An assistant changes the file directly; a sync from the old base is refused.
	f.write(t, disk, "v3 by assistant")
	_, err = f.s.SaveDraft(ctx, alice, loc, "v4", res.Fingerprint, "ed1", false)
	ok(t, err)
	_, err = f.s.Sync(ctx, alice, loc, "v4", res.Fingerprint, "normal")
	wantCode(t, err, "changed_meanwhile")
	if d, _ := f.s.GetDraft(ctx, alice, loc); d == nil || d.Body != "v4" {
		t.Fatal("the draft must stay after a refused sync")
	}
	// Keep both writes a conflict copy.
	kb, err := f.s.Sync(ctx, alice, loc, "v4", res.Fingerprint, "keep_both")
	ok(t, err)
	if kb.Location.Path != "plan-conflict-web-20261130-1000.md" {
		t.Fatalf("conflict copy = %s", kb.Location.Path)
	}
	// Replace keeps the assistant's text as a version.
	_, err = f.s.Sync(ctx, alice, loc, "v5", res.Fingerprint, "replace")
	ok(t, err)
	vs, _ = f.s.Versions(ctx, alice, loc)
	found := false
	for _, v := range vs {
		data, _ := os.ReadFile(f.s.blobPath(f.userRoot.ID, v.Fingerprint))
		found = found || string(data) == "v3 by assistant"
	}
	if !found || len(vs) != 4 {
		t.Fatalf("the assistant's change must be a version: %d versions", len(vs))
	}
	// Restore the first version: a new version with the old text.
	first := vs[len(vs)-1]
	_, err = f.s.RestoreVersion(ctx, alice, first.ID)
	ok(t, err)
	if got, _ := os.ReadFile(disk); string(got) != "v1" {
		t.Fatalf("restored file = %q", got)
	}
	// Bob cannot even see Alice's versions.
	_, err = f.s.RestoreVersion(ctx, bob, first.ID)
	wantCode(t, err, "not_found")
}

func TestServerVersionWindow(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	disk := f.cloud(alice, "a.txt")
	tg := func() *target {
		t.Helper()
		tt, err := f.s.resolve(ctx, alice, cloudLoc("a.txt"))
		ok(t, err)
		return tt
	}
	f.write(t, disk, "one")
	ok(t, f.s.capture(ctx, tg()))
	f.clock = f.clock.Add(5 * time.Minute)
	f.write(t, disk, "two")
	ok(t, f.s.capture(ctx, tg()))
	vs, _ := f.store.ListVersions(ctx, f.userRoot.ID, "u-alice/a.txt")
	if len(vs) != 1 {
		t.Fatalf("a change within the window must replace the version: %d", len(vs))
	}
	f.clock = f.clock.Add(6 * time.Minute)
	f.write(t, disk, "three")
	ok(t, f.s.capture(ctx, tg()))
	vs, _ = f.store.ListVersions(ctx, f.userRoot.ID, "u-alice/a.txt")
	if len(vs) != 2 {
		t.Fatalf("a change after the window must add a version: %d", len(vs))
	}
}

func TestDraftsBelongToOneWindow(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.write(t, f.cloud(alice, "a.md"), "x")
	loc := cloudLoc("a.md")
	_, err := f.s.SaveDraft(ctx, alice, loc, "one", "fp", "window-1", false)
	ok(t, err)
	_, err = f.s.SaveDraft(ctx, alice, loc, "two", "fp", "window-2", false)
	wantCode(t, err, "draft_elsewhere")
	_, err = f.s.SaveDraft(ctx, alice, loc, "two", "fp", "window-2", true)
	ok(t, err)
	d, _ := f.s.GetDraft(ctx, alice, loc)
	if d.Body != "two" || d.EditorID != "window-2" {
		t.Fatalf("draft = %+v", d)
	}
	_, err = f.s.SaveDraft(ctx, alice, cloudLoc("a.md"), strings.Repeat("x", 3<<20), "fp", "window-2", false)
	wantCode(t, err, "edit_too_large")
}

func TestBeaconSync(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	disk := f.cloud(alice, "a.md")
	f.write(t, disk, "old")
	fp := fingerprintBytes([]byte("old"))
	loc := cloudLoc("a.md")
	_, err := f.s.SaveDraft(ctx, alice, loc, "draft", fp, "w1", false)
	ok(t, err)
	latest := "latest text"
	ok(t, f.s.BeaconSync(ctx, alice, loc, &latest, "", "w1"))
	if got, _ := os.ReadFile(disk); string(got) != latest {
		t.Fatalf("file = %q", got)
	}
	// A conflict leaves the draft in place.
	_, err = f.s.SaveDraft(ctx, alice, loc, "mine", fp, "w1", false)
	ok(t, err)
	wantCode(t, f.s.BeaconSync(ctx, alice, loc, nil, "", "w1"), "changed_meanwhile")
	if d, _ := f.s.GetDraft(ctx, alice, loc); d == nil {
		t.Fatal("the draft must stay")
	}
	// Edits closed before their first draft save still reach the file.
	_ = f.s.DiscardDraft(ctx, alice, loc)
	early := "typed just before closing"
	ok(t, f.s.BeaconSync(ctx, alice, loc, &early, fingerprintBytes([]byte(latest)), "w2"))
	if got, _ := os.ReadFile(disk); string(got) != early {
		t.Fatalf("file after an early close = %q", got)
	}
}

func TestSharedAccessRules(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.write(t, f.shared("Docs/a.md"), "a")
	f.write(t, f.shared("Docs/sub/b.md"), "b")
	f.write(t, f.shared("Other/c.md"), "c")
	f.grant(t, "Docs", "user", bob.UserID, "view", false)
	top, err := f.s.SharedTop(ctx, bob)
	ok(t, err)
	if len(top) != 1 || top[0].Name != "Docs" {
		t.Fatalf("bob's shared top = %+v", top)
	}
	docs := Location{Space: "shared", RootID: f.sharedRoot.ID, Path: "Docs"}
	l, err := f.s.List(ctx, bob, docs)
	ok(t, err)
	if names(l) != "a.md" {
		t.Fatalf("a folder shared without subfolders lists %s", names(l))
	}
	_, err = f.s.List(ctx, bob, Location{Space: "shared", RootID: f.sharedRoot.ID, Path: "Docs/sub"})
	wantCode(t, err, "not_found")
	_, err = f.s.MakeFile(ctx, bob, docs, "new.md")
	wantCode(t, err, "not_allowed")
	// Edit through a role, still without subfolders: files yes, the folder itself no.
	f.grant(t, "Docs", "role", "engineer", "edit", false)
	_, err = f.s.MakeFile(ctx, bob, docs, "new.md")
	ok(t, err)
	_, err = f.s.MakeFolder(ctx, bob, docs, "newdir")
	wantCode(t, err, "not_allowed")
	wantCode(t, f.s.Delete(ctx, bob, docs), "not_allowed")
	_, err = f.s.Rename(ctx, bob, docs, "Docs2")
	wantCode(t, err, "not_allowed")
	ok(t, f.s.Delete(ctx, bob, Location{Space: "shared", RootID: f.sharedRoot.ID, Path: "Docs/new.md"}))
	_, err = f.s.Text(ctx, bob, Location{Space: "shared", RootID: f.sharedRoot.ID, Path: "Other/c.md"})
	wantCode(t, err, "not_found")
}

func TestRenameMovesGrantsVersionsAndDrafts(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.write(t, f.shared("Projects/spec/a.md"), "a")
	f.grant(t, "Projects/spec/a.md", "user", bob.UserID, "edit", false)
	a := Location{Space: "shared", RootID: f.sharedRoot.ID, Path: "Projects/spec/a.md"}
	_, err := f.s.Sync(ctx, owner, a, "a2", fingerprintBytes([]byte("a")), "normal")
	ok(t, err)
	_, err = f.s.SaveDraft(ctx, bob, a, "bob's draft", "x", "w", false)
	ok(t, err)
	_, err = f.s.Rename(ctx, owner, Location{Space: "shared", RootID: f.sharedRoot.ID, Path: "Projects/spec"}, "specification")
	ok(t, err)
	moved := Location{Space: "shared", RootID: f.sharedRoot.ID, Path: "Projects/specification/a.md"}
	if _, err := f.s.Text(ctx, bob, moved); err != nil {
		t.Fatalf("bob lost access after the rename: %v", err)
	}
	vs, err := f.s.Versions(ctx, owner, moved)
	ok(t, err)
	if len(vs) != 2 {
		t.Fatalf("versions did not follow the rename: %d", len(vs))
	}
	if d, _ := f.s.GetDraft(ctx, bob, moved); d == nil {
		t.Fatal("the draft did not follow the rename")
	}
}

func TestDeleteTrashRestore(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.write(t, f.cloud(alice, "notes/plan.md"), "keep me")
	loc := cloudLoc("notes/plan.md")
	ok(t, f.s.Delete(ctx, alice, loc))
	if _, err := os.Stat(f.cloud(alice, "notes/plan.md")); !os.IsNotExist(err) {
		t.Fatal("the file is still in place")
	}
	items, err := f.s.Trash(ctx, alice)
	ok(t, err)
	if len(items) != 1 || items[0].Location.Path != "notes/plan.md" {
		t.Fatalf("trash = %+v", items)
	}
	if other, _ := f.s.Trash(ctx, bob); len(other) != 0 {
		t.Fatal("bob sees alice's trash")
	}
	f.write(t, f.cloud(alice, "notes/PLAN.md"), "new")
	_, err = f.s.Restore(ctx, alice, items[0].ID)
	wantCode(t, err, "restore_taken")
	_ = os.Remove(f.cloud(alice, "notes/PLAN.md"))
	_, err = f.s.Restore(ctx, alice, items[0].ID)
	ok(t, err)
	if got, _ := os.ReadFile(f.cloud(alice, "notes/plan.md")); string(got) != "keep me" {
		t.Fatalf("restored = %q", got)
	}
	if items, _ := f.s.Trash(ctx, alice); len(items) != 0 {
		t.Fatal("the restored item is still in the trash")
	}
	wantCode(t, f.s.Delete(ctx, alice, cloudLoc("")), "top_fixed")
}

func TestCleanupRemovesOldTrash(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.write(t, f.cloud(alice, "a.md"), "x")
	_, err := f.s.Sync(ctx, alice, cloudLoc("a.md"), "y", fingerprintBytes([]byte("x")), "normal")
	ok(t, err)
	ok(t, f.s.Delete(ctx, alice, cloudLoc("a.md")))
	f.clock = f.clock.AddDate(0, 0, 31)
	f.s.Cleanup(ctx, loggerutil.CreateDefaultLogger("20261130-901"))
	if len(f.store.trash) != 0 || len(f.store.versions) != 0 {
		t.Fatalf("trash %d, versions %d left", len(f.store.trash), len(f.store.versions))
	}
	entries, _ := os.ReadDir(filepath.Join(f.storeDir, "1", "trash"))
	if len(entries) != 0 {
		t.Fatal("trash content left on disk")
	}
}

func TestUploadReplaceAndLimit(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	_, err := f.s.Upload(ctx, alice, cloudLoc(""), "a.txt", strings.NewReader("one"), false)
	ok(t, err)
	_, err = f.s.Upload(ctx, alice, cloudLoc(""), "a.txt", strings.NewReader("two"), false)
	wantCode(t, err, "upload_exists")
	_, err = f.s.Upload(ctx, alice, cloudLoc(""), "a.txt", strings.NewReader("two"), true)
	ok(t, err)
	vs, _ := f.s.Versions(ctx, alice, cloudLoc("a.txt"))
	if len(vs) != 2 || vs[0].Source != "upload" {
		t.Fatalf("versions = %+v", vs)
	}
	_, err = f.s.Upload(ctx, alice, cloudLoc(""), "big.bin", bytes.NewReader(make([]byte, 1<<20+1)), false)
	wantCode(t, err, "upload_too_large")
	if _, err := os.Stat(f.cloud(alice, "big.bin")); !os.IsNotExist(err) {
		t.Fatal("a refused upload left a file")
	}
}

func TestGrantsKeepAnOwner(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	top := Location{Space: "shared", RootID: f.sharedRoot.ID}
	gs, err := f.s.Grants(ctx, owner, top)
	ok(t, err)
	if len(gs) != 1 {
		t.Fatalf("grants = %+v", gs)
	}
	_, err = f.s.RemoveGrant(ctx, owner, gs[0].ID)
	wantCode(t, err, "last_owner")
	_, err = f.s.AddGrant(ctx, owner, top, "user", owner.UserID, "edit", true)
	wantCode(t, err, "last_owner")
	_, err = f.s.AddGrant(ctx, owner, top, "role", "nonsense", "view", true)
	wantCode(t, err, "role_unknown")
	_, err = f.s.AddGrant(ctx, owner, top, "user", alice.UserID, "own", true)
	ok(t, err)
	_, err = f.s.RemoveGrant(ctx, owner, gs[0].ID)
	ok(t, err)
	_, err = f.s.Grants(ctx, bob, top)
	wantCode(t, err, "not_found")
	_, err = f.s.Grants(ctx, alice, cloudLoc(""))
	wantCode(t, err, "cloud_private")
	if owns, _ := f.s.OwnsAny(ctx, bob); owns {
		t.Fatal("bob owns nothing")
	}
}

func TestCheckPaths(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.write(t, f.cloud(alice, "a.md"), "x")
	f.write(t, f.shared("Docs/b.md"), "x")
	paths := []string{f.cloud(alice, "a.md"), f.cloud(alice, "missing.md"), f.shared("Docs/b.md"), "/Users/someone/Workspace/x.go", f.cloud(alice, "") + "/"}
	_, err := f.s.SaveDraft(ctx, alice, cloudLoc("a.md"), "draft", "fp", "w", false)
	ok(t, err)
	problems, drafts, _, err := f.s.CheckPaths(ctx, alice, paths, 0)
	ok(t, err)
	if len(drafts) != 1 || drafts[0].Location.Path != "a.md" {
		t.Fatalf("drafts = %+v", drafts)
	}
	codes := []string{}
	for _, p := range problems {
		codes = append(codes, filepath.Base(p.Path)+":"+p.Code)
	}
	if strings.Join(codes, ",") != "missing.md:not_found,b.md:not_found" {
		t.Fatalf("alice's problems = %v", codes)
	}
	problems, _, _, _ = f.s.CheckPaths(ctx, bob, []string{f.cloud(alice, "a.md")}, 0)
	if len(problems) != 1 || problems[0].Code != "not_allowed" {
		t.Fatalf("bob reading alice's file: %+v", problems)
	}
}

func withUser(t *testing.T, user *ApiTypes.UserInfo) {
	t.Helper()
	old := EchoFactory.DefaultAuthenticator
	EchoFactory.DefaultAuthenticator = func(ApiTypes.RequestContext) (*ApiTypes.UserInfo, error) { return user, nil }
	t.Cleanup(func() { EchoFactory.DefaultAuthenticator = old })
}

func TestHandlerSignInAndAdminChecks(t *testing.T) {
	f := newFixture(t)
	h := &Handler{Service: f.s, Logger: loggerutil.CreateDefaultLogger("20261130-902"), ValidRoles: func() []string { return []string{"admin"} }}
	e := echo.New()
	files, admin := e.Group("/api/v1/files"), e.Group("/api/v1/system-admin/file-roots")
	RegisterRoutes(files, admin, h)
	do := func(method, target, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)
		return rec
	}
	withUser(t, nil)
	if rec := do(http.MethodGet, "/api/v1/files/top", ""); rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "MID-20261130-") {
		t.Fatalf("anonymous: %d %s", rec.Code, rec.Body.String())
	}
	withUser(t, &ApiTypes.UserInfo{UserId: "u-alice"})
	if rec := do(http.MethodGet, "/api/v1/system-admin/file-roots", ""); rec.Code != http.StatusForbidden {
		t.Fatalf("plain user on admin route: %d", rec.Code)
	}
	if rec := do(http.MethodGet, "/api/v1/files/top", ""); rec.Code != http.StatusOK {
		t.Fatalf("top: %d %s", rec.Code, rec.Body.String())
	}
	f.write(t, f.cloud(alice, "img/a.png"), "png")
	if rec := do(http.MethodGet, "/api/v1/files/raw/cloud/0/img/a.png", ""); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Header().Get("Content-Security-Policy"), "sandbox") || rec.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("raw: %d %v", rec.Code, rec.Header())
	}
	f.write(t, f.cloud(alice, "page.html"), "<script>alert(1)</script>")
	if rec := do(http.MethodGet, "/api/v1/files/raw/cloud/0/page.html", ""); !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain") {
		t.Fatalf("HTML must be served as plain text: %s", rec.Header().Get("Content-Type"))
	}
	withUser(t, &ApiTypes.UserInfo{UserId: "u-boss", Roles: []string{"admin"}})
	rec := do(http.MethodPost, "/api/v1/system-admin/file-roots", `{"name":"Bad","folder":"/does/not/exist","kind":"shared","first_owner":"u-x"}`)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "folder_missing") {
		t.Fatalf("missing folder: %d %s", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodPost, "/api/v1/system-admin/file-roots", `{"name":"Inside","folder":"`+f.storeDir+`","kind":"shared","first_owner":"u-x"}`)
	if !strings.Contains(rec.Body.String(), "folder_store") {
		t.Fatalf("storage folder as a root: %d %s", rec.Code, rec.Body.String())
	}
	extra := filepath.Join(filepath.Dir(f.storeDir), "extra")
	_ = os.MkdirAll(extra, 0o755)
	rec = do(http.MethodPost, "/api/v1/system-admin/file-roots", `{"name":"Extra","folder":"`+extra+`","kind":"shared","first_owner":"u-x"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("create root: %d %s", rec.Code, rec.Body.String())
	}
	var created Root
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	if gs, _ := f.store.GrantsForRoot(context.Background(), created.ID); len(gs) != 1 || gs[0].Principal != "u-x" || gs[0].AccessLevel != "own" {
		t.Fatalf("first owner grant = %+v", gs)
	}
}

func TestTypstPreview(t *testing.T) {
	if _, err := exec.LookPath("typst"); err != nil {
		t.Skip("typst is not installed")
	}
	f := newFixture(t)
	ctx := context.Background()
	f.write(t, f.cloud(alice, "doc/main.typ"), "#include \"part.typ\"\n= Title\nHello")
	f.write(t, f.cloud(alice, "doc/part.typ"), "Part")
	f.write(t, f.cloud(alice, "doc/bad.typ"), "= Title\n#unknownfn()")
	res, tf, err := f.s.PDF(ctx, alice, cloudLoc("doc/main.typ"))
	ok(t, err)
	if tf != nil || res == nil || !res.Temporary {
		t.Fatalf("compile: %+v %+v", res, tf)
	}
	data, _ := os.ReadFile(res.Path)
	if !bytes.HasPrefix(data, []byte("%PDF")) {
		t.Fatal("not a PDF")
	}
	os.RemoveAll(filepath.Dir(res.Path))
	_, tf, err = f.s.PDF(ctx, alice, cloudLoc("doc/bad.typ"))
	ok(t, err)
	if tf == nil || len(tf.Errors) == 0 || tf.Errors[0].File != "doc/bad.typ" || tf.Errors[0].Line != 2 {
		t.Fatalf("errors = %+v raw=%q", tf, tf.Raw)
	}
	// A draft compiles in the file's place and reports errors under the file's own name.
	_, tf, err = f.s.TypstDraftPDF(ctx, alice, cloudLoc("doc/main.typ"), "= T\n\n#nope()")
	ok(t, err)
	if tf == nil || len(tf.Errors) == 0 || tf.Errors[0].File != "doc/main.typ" || tf.Errors[0].Line != 3 {
		t.Fatalf("draft errors = %+v raw=%q", tf, tf.Raw)
	}
	entries, _ := os.ReadDir(f.cloud(alice, "doc"))
	if len(entries) != 3 {
		t.Fatalf("the draft's temporary file was left behind: %d entries", len(entries))
	}
	// Shared without subfolders: the file compiles alone, so its includes are out of reach.
	f.write(t, f.shared("Flat/main.typ"), "#include \"part.typ\"")
	f.write(t, f.shared("Flat/part.typ"), "Part")
	f.grant(t, "Flat", "user", bob.UserID, "view", false)
	_, tf, err = f.s.PDF(ctx, bob, Location{Space: "shared", RootID: f.sharedRoot.ID, Path: "Flat/main.typ"})
	ok(t, err)
	if tf == nil {
		t.Fatal("a file shared without subfolders must not reach other files")
	}
}

func TestOfficePreview(t *testing.T) {
	converter := os.Getenv("CLOUDFILES_TEST_SOFFICE")
	if converter == "" {
		t.Skip("CLOUDFILES_TEST_SOFFICE not set")
	}
	f := newFixture(t)
	settings := f.s.Settings()
	settings.Explorer.OfficeConverter = converter
	settings.Explorer.ConvertTimeoutSeconds = 120
	f.s.Settings = func() Settings { return settings }
	ctx := context.Background()
	f.write(t, f.cloud(alice, "letter.rtf"), `{\rtf1\ansi Hello from SemOS.}`)
	res, tf, err := f.s.PDF(ctx, alice, cloudLoc("letter.rtf"))
	ok(t, err)
	if tf != nil || res.Temporary {
		t.Fatalf("office preview: %+v %+v", res, tf)
	}
	data, _ := os.ReadFile(res.Path)
	if !bytes.HasPrefix(data, []byte("%PDF")) {
		t.Fatal("not a PDF")
	}
	// The second preview of the same content comes from the cache.
	again, _, err := f.s.PDF(ctx, alice, cloudLoc("letter.rtf"))
	ok(t, err)
	if again.Path != res.Path {
		t.Fatal("the cached PDF was not used")
	}
	settings.Explorer.OfficeConverter = "/no/such/soffice"
	f.write(t, f.cloud(alice, "other.rtf"), `{\rtf1\ansi Other.}`)
	_, _, err = f.s.PDF(ctx, alice, cloudLoc("other.rtf"))
	wantCode(t, err, "office_unavailable")
}

// TestHTTPContract sends requests shaped exactly as the browser client sends them.
func TestHTTPContract(t *testing.T) {
	f := newFixture(t)
	h := &Handler{Service: f.s, Logger: loggerutil.CreateDefaultLogger("20261130-903"), ValidRoles: func() []string { return nil }}
	e := echo.New()
	RegisterRoutes(e.Group("/api/v1/files"), e.Group("/api/v1/system-admin/file-roots"), h)
	withUser(t, &ApiTypes.UserInfo{UserId: alice.UserID})
	send := func(method, target, contentType string, body *bytes.Buffer) *httptest.ResponseRecorder {
		if body == nil {
			body = &bytes.Buffer{}
		}
		req := httptest.NewRequest(method, target, body)
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)
		return rec
	}
	jsonBody := func(v any) *bytes.Buffer {
		b, _ := json.Marshal(v)
		return bytes.NewBuffer(b)
	}
	decode := func(rec *httptest.ResponseRecorder, v any) {
		t.Helper()
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
		if err := json.Unmarshal(rec.Body.Bytes(), v); err != nil {
			t.Fatal(err)
		}
	}
	// Upload as FormData: space, root, path, replace, file.
	var form bytes.Buffer
	mw := multipart.NewWriter(&form)
	_ = mw.WriteField("space", "cloud")
	_ = mw.WriteField("root", "0")
	_ = mw.WriteField("path", "")
	_ = mw.WriteField("replace", "0")
	fw, _ := mw.CreateFormFile("file", "notes.md")
	_, _ = fw.Write([]byte("# Notes\n"))
	_ = mw.Close()
	var uploaded Item
	decode(send(http.MethodPost, "/api/v1/files/upload", mw.FormDataContentType(), &form), &uploaded)
	if uploaded.Name != "notes.md" || uploaded.Kind != "markdown" {
		t.Fatalf("uploaded = %+v", uploaded)
	}
	var listing Listing
	decode(send(http.MethodGet, "/api/v1/files/list?space=cloud&root=0&path=", "", nil), &listing)
	if len(listing.Items) != 1 || !listing.CanEdit {
		t.Fatalf("listing = %+v", listing)
	}
	var text TextResult
	decode(send(http.MethodGet, "/api/v1/files/text?space=cloud&root=0&path=notes.md", "", nil), &text)
	loc := map[string]any{"space": "cloud", "root": 0, "path": "notes.md"}
	draft := map[string]any{"body": "# Notes\nmore\n", "base_fingerprint": text.Fingerprint, "editor_id": "ed-1", "take_over": false}
	for k, v := range loc {
		draft[k] = v
	}
	var saved map[string]DraftView
	decode(send(http.MethodPut, "/api/v1/files/draft", "application/json", jsonBody(draft)), &saved)
	if saved["draft"].EditorID != "ed-1" {
		t.Fatalf("draft = %+v", saved)
	}
	// The beacon from a closing tab: JSON with the latest text.
	beacon := map[string]any{"editor_id": "ed-1", "base_fingerprint": text.Fingerprint, "body": "# Notes\nfinal\n"}
	for k, v := range loc {
		beacon[k] = v
	}
	var okBody map[string]bool
	decode(send(http.MethodPost, "/api/v1/files/draft/sync", "text/plain;charset=UTF-8", jsonBody(beacon)), &okBody)
	if got, _ := os.ReadFile(f.cloud(alice, "notes.md")); string(got) != "# Notes\nfinal\n" {
		t.Fatalf("file after the beacon = %q", got)
	}
	// A stale sync is refused with the current fingerprint for the conflict choices.
	stale := map[string]any{"body": "x", "base_fingerprint": text.Fingerprint, "mode": "normal"}
	for k, v := range loc {
		stale[k] = v
	}
	rec := send(http.MethodPost, "/api/v1/files/sync", "application/json", jsonBody(stale))
	var refusal apiError
	_ = json.Unmarshal(rec.Body.Bytes(), &refusal)
	if rec.Code != http.StatusConflict || refusal.Code != "changed_meanwhile" || refusal.Params["fingerprint"] == "" || refusal.Loc == "" {
		t.Fatalf("stale sync: %d %s", rec.Code, rec.Body.String())
	}
	var vs map[string][]VersionView
	decode(send(http.MethodGet, "/api/v1/files/versions?space=cloud&root=0&path=notes.md", "", nil), &vs)
	if len(vs["versions"]) != 2 {
		t.Fatalf("versions = %+v", vs)
	}
	if rec := send(http.MethodGet, "/api/v1/files/versions/"+strconv.FormatInt(vs["versions"][1].ID, 10)+"/content?download=1", "", nil); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Header().Get("Content-Disposition"), "notes.md") || rec.Body.String() != "# Notes\n" {
		t.Fatalf("version content: %d %v %q", rec.Code, rec.Header(), rec.Body.String())
	}
	var checked struct {
		Problems []PathProblem `json:"problems"`
		Drafts   []DraftRef    `json:"drafts"`
	}
	decode(send(http.MethodPost, "/api/v1/files/check-paths", "application/json", jsonBody(map[string]any{"paths": []string{listing.Items[0].AssistantPath, f.cloud(alice, "gone.md")}})), &checked)
	if len(checked.Problems) != 1 || checked.Problems[0].Code != "not_found" || checked.Problems[0].Loc == "" {
		t.Fatalf("check-paths = %+v", checked)
	}
}

func (f *fixture) workspaceRoot(t *testing.T) (Root, string) {
	t.Helper()
	dir := filepath.Join(filepath.Dir(f.storeDir), "workspaces")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	root, err := f.store.CreateRoot(context.Background(), Root{Name: "Workspaces", Folder: dir, Kind: "workspace"}, "")
	if err != nil {
		t.Fatal(err)
	}
	return root, dir
}

func TestWorkspacesLifecycle(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	list, err := f.s.Workspaces(ctx, alice)
	ok(t, err)
	if list.Ready || len(list.Workspaces) != 0 {
		t.Fatalf("without a workspace root: %+v", list)
	}
	_, dir := f.workspaceRoot(t)
	list, err = f.s.Workspaces(ctx, alice)
	ok(t, err)
	if len(list.Workspaces) != 1 || list.Workspaces[0].Name != "Main" {
		t.Fatalf("first use: %+v", list)
	}
	main := list.Workspaces[0]
	folder := filepath.Join(dir, "u-alice", "ws-"+strconv.FormatInt(main.ID, 10))
	if guide, _ := os.ReadFile(filepath.Join(folder, "CLAUDE.md")); string(guide) != "# Guide for this workspace\n" {
		t.Fatalf("CLAUDE.md = %q", guide)
	}
	for _, link := range []string{".claude/skills", ".agents/skills", ".pi/skills"} {
		if target, lerr := os.Readlink(filepath.Join(folder, link)); lerr != nil || target != filepath.Join("..", "skills") {
			t.Fatalf("%s -> %q, %v", link, target, lerr)
		}
	}
	// Listing again does not make a second Main.
	if again, _ := f.s.Workspaces(ctx, alice); len(again.Workspaces) != 1 {
		t.Fatalf("second listing made another workspace: %+v", again)
	}
	_, err = f.s.CreateWorkspace(ctx, alice, "main")
	wantCode(t, err, "name_taken")
	_, err = f.s.CreateWorkspace(ctx, alice, "Pumps")
	ok(t, err)
	_, err = f.s.CreateWorkspace(ctx, alice, "Quality")
	ok(t, err)
	_, err = f.s.CreateWorkspace(ctx, alice, "Fourth")
	wantCode(t, err, "workspace_limit")
	// Renaming keeps the folder, so the assistants' session records stay valid.
	renamed, err := f.s.RenameWorkspace(ctx, alice, main.ID, "Home")
	ok(t, err)
	if renamed.Name != "Home" {
		t.Fatalf("rename = %+v", renamed)
	}
	if _, serr := os.Stat(folder); serr != nil {
		t.Fatal("the folder moved on rename")
	}
	// Inside a workspace only basic name checks apply; other users see nothing.
	wloc := Location{Space: "workspace", RootID: main.ID}
	_, err = f.s.MakeFile(ctx, alice, wloc, "résumé.md")
	ok(t, err)
	_, err = f.s.MakeFile(ctx, alice, wloc, "a/b")
	wantCode(t, err, "name_bad_char")
	_, err = f.s.List(ctx, bob, wloc)
	wantCode(t, err, "not_found")
	_, err = f.s.ResolveWorkspace(ctx, bob, main.ID)
	wantCode(t, err, "not_found")
	// Deleting moves the workspace to the trash; restoring brings it back.
	ok(t, f.s.DeleteWorkspace(ctx, alice, main.ID))
	if list, _ := f.s.Workspaces(ctx, alice); len(list.Workspaces) != 2 {
		t.Fatalf("after delete: %+v", list)
	}
	items, err := f.s.Trash(ctx, alice)
	ok(t, err)
	if len(items) != 1 || items[0].Name != "Home" || items[0].Location.Space != "workspace" {
		t.Fatalf("trash = %+v", items)
	}
	_, err = f.s.Restore(ctx, alice, items[0].ID)
	ok(t, err)
	if _, serr := os.Stat(filepath.Join(folder, "résumé.md")); serr != nil {
		t.Fatal("restored workspace lost its files")
	}
	if list, _ := f.s.Workspaces(ctx, alice); len(list.Workspaces) != 3 {
		t.Fatalf("after restore: %+v", list)
	}
}

func TestResolveWorkspaceGuidanceAndLimit(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.workspaceRoot(t)
	f.write(t, f.shared("Docs/a.md"), "a")
	f.grant(t, "Docs", "user", alice.UserID, "view", true)
	list, err := f.s.Workspaces(ctx, alice)
	ok(t, err)
	id := list.Workspaces[0].ID
	folder, err := f.s.ResolveWorkspace(ctx, alice, id)
	ok(t, err)
	cwd, guidance := folder.Cwd, folder.Instructions
	if !folder.Server || folder.Wall != nil {
		t.Fatalf("an unwalled server workspace: %+v", folder)
	}
	if !strings.Contains(guidance, "WS="+cwd) || !strings.Contains(guidance, "CLOUD="+filepath.Join(f.userDir, "u-alice")) ||
		!strings.Contains(guidance, "Docs: "+f.shared("Docs")+" (view only)") {
		t.Fatalf("guidance = %q", guidance)
	}
	// Measured over the limit (1 GB in the fixture): no session starts.
	if err := f.store.SetWorkspaceSize(ctx, id, 2<<30); err != nil {
		t.Fatal(err)
	}
	_, err = f.s.ResolveWorkspace(ctx, alice, id)
	wantCode(t, err, "workspace_too_large")
	f.s.MeasureWorkspaces(ctx, loggerutil.CreateDefaultLogger("20261130-904"))
	if ws, _, _ := f.store.GetWorkspace(ctx, id); ws.SizeBytes > 1<<20 {
		t.Fatalf("measured size = %d", ws.SizeBytes)
	}
	_, err = f.s.ResolveWorkspace(ctx, alice, id)
	ok(t, err)
}

func TestHostWorkspaces(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	code := filepath.Join(filepath.Dir(f.storeDir), "code")
	f.write(t, filepath.Join(code, "main.go"), "package main")
	f.hosts = []appconfig.HostWorkspace{
		{Name: "SemOS", Path: code, Owner: alice.UserID},
		{Name: "Overlaps", Path: filepath.Dir(f.userDir), Owner: alice.UserID},
		{Name: "Nobody", Path: code},
	}
	logger := loggerutil.CreateDefaultLogger("20261130-905")
	f.s.SyncHostWorkspaces(ctx, logger)
	list, err := f.s.Workspaces(ctx, alice)
	ok(t, err)
	if len(list.Workspaces) != 1 || list.Workspaces[0].Name != "SemOS" || list.Workspaces[0].Kind != "host" {
		t.Fatalf("alice's workspaces = %+v", list.Workspaces)
	}
	host := list.Workspaces[0]
	l, err := f.s.List(ctx, alice, Location{Space: "workspace", RootID: host.ID})
	ok(t, err)
	if names(l) != "main.go" {
		t.Fatalf("host workspace lists %s", names(l))
	}
	if other, _ := f.s.Workspaces(ctx, bob); len(other.Workspaces) != 0 {
		t.Fatalf("bob sees %+v", other.Workspaces)
	}
	_, err = f.s.RenameWorkspace(ctx, alice, host.ID, "Other")
	wantCode(t, err, "host_workspace_fixed")
	// Removed from the configuration: gone at the next start.
	f.hosts = nil
	f.s.SyncHostWorkspaces(ctx, logger)
	if list, _ := f.s.Workspaces(ctx, alice); len(list.Workspaces) != 0 {
		t.Fatalf("after removal: %+v", list.Workspaces)
	}
}

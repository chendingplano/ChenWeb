package cloudfiles

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chendingplano/shared/go/api/loggerutil"

	"github.com/chendingplano/deepdoc/server/syncdriver/client"
	"github.com/chendingplano/deepdoc/server/syncdriver/engine"
	"github.com/chendingplano/deepdoc/server/syncdriver/localfs"
	"github.com/chendingplano/deepdoc/server/syncdriver/state"
)

// testDriver is a Cloud File driver engine on a temporary folder, talking to the real sync API
// (openspec cloud-file-driver, task 7.1). Its clock moves only when a step says so.
type testDriver struct {
	t      *testing.T
	ctx    context.Context
	e      *engine.Engine
	db     *state.DB
	api    *client.Client
	folder string
	trash  string
	clock  time.Time
	device int64
}

func newTestDriver(t *testing.T, ss *syncServer, c Caller, name string) *testDriver {
	t.Helper()
	sc := ss.client(t, c, name)
	dir := t.TempDir()
	db, err := state.Open(filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	d := &testDriver{t: t, ctx: context.Background(), db: db, folder: filepath.Join(dir, "SemOS"), trash: filepath.Join(dir, "trash"),
		clock: time.Now().Add(time.Hour), device: sc.device, api: &client.Client{BaseURL: ss.srv.URL, Key: sc.key}}
	n := 0
	d.e = engine.New(engine.Options{API: d.api, DB: db, Folder: d.folder, DeviceName: name, TrashDir: d.trash,
		Log: loggerutil.CreateDefaultLogger("20261207-952"), Now: func() time.Time { return d.clock },
		Trash: func(p, to string) (string, error) {
			n++
			if err := os.MkdirAll(to, 0o700); err != nil {
				return "", err
			}
			dest := filepath.Join(to, fmt.Sprintf("%d-%s", n, filepath.Base(p)))
			return dest, os.Rename(p, dest)
		}})
	if err := d.e.Prepare(d.ctx); err != nil {
		t.Fatal(err)
	}
	return d
}

func (d *testDriver) path(rel string) string { return filepath.Join(d.folder, filepath.FromSlash(rel)) }

func (d *testDriver) sync() {
	d.t.Helper()
	if err := d.e.SyncOnce(d.ctx); err != nil {
		d.t.Fatal(err)
	}
}

func (d *testDriver) pull() {
	d.t.Helper()
	if err := d.e.PullChanges(d.ctx); err != nil {
		d.t.Fatal(err)
	}
}

// write saves a file with an old, unique modified time, so it is stable at once.
func (d *testDriver) write(rel, body string) {
	d.t.Helper()
	p := d.path(rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		d.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		d.t.Fatal(err)
	}
	at := d.clock.Add(-time.Minute).Add(time.Duration(len(body)) * time.Millisecond)
	if err := os.Chtimes(p, at, at); err != nil {
		d.t.Fatal(err)
	}
}

func (d *testDriver) read(rel string) string {
	d.t.Helper()
	b, err := os.ReadFile(d.path(rel))
	if err != nil {
		d.t.Fatalf("%s: %v", rel, err)
	}
	return string(b)
}

func (d *testDriver) exists(rel string) bool { _, err := os.Lstat(d.path(rel)); return err == nil }

// send notes paths as changed and lets enough time pass to send them (stable wait, rename wait).
func (d *testDriver) send(rels ...string) {
	d.t.Helper()
	for _, r := range rels {
		d.e.NoteLocal(d.ctx, r)
	}
	for i := 0; i < 3; i++ {
		d.clock = d.clock.Add(10 * time.Second)
		if err := d.e.ProcessDirty(d.ctx, true); err != nil {
			d.t.Fatal(err)
		}
	}
}

func (d *testDriver) activityKinds() string {
	list, _ := d.db.Activity(d.ctx, 0, 500)
	var kinds []string
	for _, a := range list {
		kinds = append(kinds, a.Kind+":"+a.Path)
	}
	return strings.Join(kinds, " ")
}

func TestDriverEnginesAgainstSyncServer(t *testing.T) {
	ss := newSyncServer(t)
	ctx := context.Background()
	ss.upload(t, alice, "", "plan.md", "v1")
	mac := newTestDriver(t, ss, alice, "mac")
	linux := newTestDriver(t, ss, alice, "linux")

	// First sync brings the Explorer's file to both computers.
	mac.sync()
	linux.sync()
	if mac.read("cloud_files/plan.md") != "v1" || linux.read("cloud_files/plan.md") != "v1" {
		t.Fatal("first sync did not fetch plan.md")
	}

	// An edit on one computer reaches the other.
	mac.write("cloud_files/plan.md", "v2 from the mac")
	mac.send("cloud_files/plan.md")
	linux.pull()
	if got := linux.read("cloud_files/plan.md"); got != "v2 from the mac" {
		t.Fatalf("linux plan.md = %q", got)
	}

	// Both edit: the second sender keeps a conflict copy, and every device ends with both.
	mac.write("cloud_files/plan.md", "mac edit three")
	linux.write("cloud_files/plan.md", "linux edit three")
	mac.send("cloud_files/plan.md")
	linux.send("cloud_files/plan.md")
	if got := linux.read("cloud_files/plan.md"); got != "mac edit three" {
		t.Fatalf("after the conflict linux plan.md = %q", got)
	}
	mac.pull()
	copies, _ := filepath.Glob(mac.path("cloud_files/plan-conflict-linux-*.md"))
	if len(copies) != 1 {
		t.Fatalf("conflict copy on the mac: %v", copies)
	}
	if b, _ := os.ReadFile(copies[0]); string(b) != "linux edit three" {
		t.Fatalf("conflict copy = %q", b)
	}

	// A folder renamed on one computer is one move, repeated by renaming on the other.
	mac.write("cloud_files/notes/a.md", "alpha")
	mac.write("cloud_files/notes/b.md", "beta!")
	mac.send("cloud_files/notes", "cloud_files/notes/a.md", "cloud_files/notes/b.md")
	linux.pull()
	if linux.read("cloud_files/notes/a.md") != "alpha" {
		t.Fatal("notes not fetched")
	}
	if err := os.Rename(mac.path("cloud_files/notes"), mac.path("cloud_files/notes-2026")); err != nil {
		t.Fatal(err)
	}
	mac.send("cloud_files/notes", "cloud_files/notes-2026", "cloud_files/notes-2026/a.md", "cloud_files/notes-2026/b.md")
	linux.pull()
	if linux.exists("cloud_files/notes") || linux.read("cloud_files/notes-2026/b.md") != "beta!" {
		t.Fatal("rename not repeated on linux")
	}
	if !strings.Contains(linux.activityKinds(), "moved:cloud_files/notes-2026") {
		t.Fatalf("linux fetched instead of moving: %s", linux.activityKinds())
	}

	// A delete reaches the other computer's trash.
	if err := os.Remove(mac.path("cloud_files/notes-2026/a.md")); err != nil {
		t.Fatal(err)
	}
	mac.send("cloud_files/notes-2026/a.md")
	linux.pull()
	if linux.exists("cloud_files/notes-2026/a.md") {
		t.Fatal("delete not applied on linux")
	}
	if list, _ := os.ReadDir(linux.trash); len(list) != 1 {
		t.Fatalf("linux trash: %v", list)
	}

	// A shared folder: synced, made read-only by someone else's lock, turned off and on.
	_, aerr := ss.s.MakeFolder(ctx, owner, Location{Space: "shared", RootID: ss.sharedRoot.ID}, "plan")
	ok(t, aerr)
	_, aerr = ss.s.Upload(ctx, owner, Location{Space: "shared", RootID: ss.sharedRoot.ID, Path: "plan"}, "spec.md", strings.NewReader("spec"), true)
	ok(t, aerr)
	ss.grant(t, "plan", "user", alice.UserID, "edit", true)
	if err := mac.e.ApplyFolderChoices(ctx); err != nil {
		t.Fatal(err)
	}
	mac.sync()
	if !mac.exists("shared_files/plan/spec.md") {
		tree, terr := mac.api.Tree(ctx, client.Loc{Space: "shared", Root: ss.sharedRoot.ID, Path: "plan"}, "")
		t.Fatalf("shared folder not fetched; folders %+v roots %+v tree %+v %v", mac.e.SharedFolders(), mac.e.Roots(), tree, terr)
	}
	if _, err := ss.sync.InsertLock(ctx, Lock{RootID: ss.sharedRoot.ID, Path: "plan/spec.md", UserID: owner.UserID, ExpiresAt: ss.clock.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := mac.e.ReadLocks(ctx); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(mac.path("shared_files/plan/spec.md")); err != nil || !localfs.IsReadOnly(fi) {
		t.Fatalf("locked file writable: %v", err)
	}
	if _, err := mac.api.SetSharedFolder(ctx, ss.sharedRoot.ID, "plan", false); err != nil {
		t.Fatal(err)
	}
	if err := mac.e.ApplyFolderChoices(ctx); err != nil {
		t.Fatal(err)
	}
	if mac.exists("shared_files/plan") {
		t.Fatal("folder turned off but still on the mac")
	}
	if _, err := mac.api.SetSharedFolder(ctx, ss.sharedRoot.ID, "plan", true); err != nil {
		t.Fatal(err)
	}
	if err := mac.e.ApplyFolderChoices(ctx); err != nil {
		t.Fatal(err)
	}
	mac.sync()
	if mac.read("shared_files/plan/spec.md") != "spec" {
		t.Fatal("folder turned on again but not fetched")
	}

	// A device removed in the Explorer is refused at once.
	ok(t, ss.s.RemoveDevice(ctx, alice, linux.device))
	if err := linux.e.SyncOnce(ctx); client.StatusOf(err) != 401 {
		t.Fatalf("removed device: %v", err)
	}
}

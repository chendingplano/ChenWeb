package cloudfiles

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/chendingplano/shared/go/api/loggerutil"
)

// startWatcher runs the root watcher with short waits and returns once its first scan is done.
func (f *syncFixture) startWatcher(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	w := f.s.NewWatcher(loggerutil.CreateDefaultLogger("MID_TEST_WATCHER"))
	w.Stable, w.Tick, w.Scan = 150*time.Millisecond, 20*time.Millisecond, time.Hour
	done := make(chan struct{})
	go func() { w.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	select {
	case <-w.scanned:
	case <-time.After(5 * time.Second):
		t.Fatal("the watcher's first scan did not finish")
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (f *syncFixture) waitChanges(t *testing.T, want string) {
	t.Helper()
	got := ""
	waitFor(t, "changes "+want, func() bool { got = kinds(f.changes(t, alice, 0)); return got == want })
	// Nothing more may follow once the wait has passed again.
	time.Sleep(400 * time.Millisecond)
	if got = kinds(f.changes(t, alice, 0)); got != want {
		t.Fatalf("changes = %q, want %q", got, want)
	}
}

func TestWatcherRecordsAssistantWrites(t *testing.T) {
	f := newSyncFixture(t)
	ctx := context.Background()
	_ = os.MkdirAll(f.cloud(alice, ""), 0o755)
	base := f.s.Settings
	f.s.Settings = func() Settings { s := base(); s.Files.VersionWindowMinutes = 0; return s } // one version per write
	f.startWatcher(t)

	f.write(t, f.cloud(alice, "notes/plan.md"), "first")
	f.waitChanges(t, "put:notes put:notes/plan.md")
	ev, _ := f.sync.FileEvents(ctx, f.userRoot.ID, alice.UserID+"/notes/plan.md", 0, 10)
	if len(ev) != 1 || ev[0].Source != SourceWatcher || ev[0].UserID != alice.UserID {
		t.Fatalf("history = %+v", ev)
	}
	// The content found is kept as a version, so the next disk write cannot lose it.
	f.write(t, f.cloud(alice, "notes/plan.md"), "second, longer")
	f.waitChanges(t, "put:notes put:notes/plan.md put:notes/plan.md")
	vs, _ := f.store.ListVersions(ctx, f.userRoot.ID, alice.UserID+"/notes/plan.md")
	if len(vs) != 2 || vs[0].Source != "server" {
		t.Fatalf("versions = %+v", vs)
	}
	if err := os.RemoveAll(f.cloud(alice, "notes")); err != nil {
		t.Fatal(err)
	}
	f.waitChanges(t, "put:notes put:notes/plan.md put:notes/plan.md delete:notes")
}

func TestWatcherScanFindsChangesMadeWhileStopped(t *testing.T) {
	f := newSyncFixture(t)
	ctx := context.Background()
	_, err := f.s.MakeFolder(ctx, alice, cloudLoc(""), "old")
	ok(t, err)
	f.upload(t, alice, "old", "a.md", "a")
	f.upload(t, alice, "", "keep.md", "k")
	before := kinds(f.changes(t, alice, 0))
	// While the server is down: a folder goes, a file changes, a file appears.
	_ = os.RemoveAll(f.cloud(alice, "old"))
	f.write(t, f.cloud(alice, "keep.md"), "changed")
	f.write(t, f.cloud(alice, "new/b.md"), "b")
	f.startWatcher(t)
	got := strings.TrimPrefix(kinds(f.changes(t, alice, 0)), before+" ")
	// The scan walks the disk first, then records what is gone.
	if got != "put:keep.md put:new put:new/b.md delete:old" {
		t.Fatalf("scan recorded %q", got)
	}
	// A second scan with nothing changed records nothing.
	w := f.s.NewWatcher(loggerutil.CreateDefaultLogger("MID_TEST_WATCHER"))
	w.refreshRoots(ctx)
	w.reconcile(ctx)
	if again := strings.TrimPrefix(kinds(f.changes(t, alice, 0)), before+" "); again != got {
		t.Fatalf("second scan recorded more: %q", again)
	}
}

func TestWatcherMarksBadNamesUntilRenamed(t *testing.T) {
	f := newSyncFixture(t)
	ctx := context.Background()
	_ = os.MkdirAll(f.cloud(alice, ""), 0o755)
	f.startWatcher(t)
	f.write(t, f.cloud(alice, "résumé.md"), "cv")
	waitFor(t, "the bad name in the index", func() bool {
		rec, found, _ := f.sync.GetFile(ctx, f.userRoot.ID, alice.UserID+"/résumé.md")
		return found && rec.NotAllowedReason != ""
	})
	if got := kinds(f.changes(t, alice, 0)); got != "" {
		t.Fatalf("a bad name was announced: %s", got)
	}
	l, err := f.s.List(ctx, alice, cloudLoc(""))
	ok(t, err)
	if len(l.Items) != 1 || !strings.Contains(l.Items[0].NotSynced, "not allowed") {
		t.Fatalf("the Explorer should show the notice: %+v", l.Items)
	}
	// An assistant renames it on disk: the mark goes and the file is offered.
	if err := os.Rename(f.cloud(alice, "résumé.md"), f.cloud(alice, "resume.md")); err != nil {
		t.Fatal(err)
	}
	f.waitChanges(t, "put:resume.md")
	if _, found, _ := f.sync.GetFile(ctx, f.userRoot.ID, alice.UserID+"/résumé.md"); found {
		t.Fatal("the old mark remains")
	}
	l, _ = f.s.List(ctx, alice, cloudLoc(""))
	if l.Items[0].NotSynced != "" {
		t.Fatalf("notice after rename: %+v", l.Items[0])
	}
}

func TestWatcherSkipsIgnoredFiles(t *testing.T) {
	f := newSyncFixture(t)
	ctx := context.Background()
	_ = os.MkdirAll(f.cloud(alice, ""), 0o755)
	f.startWatcher(t)
	for _, n := range []string{"~$report.docx", "scratch.tmp", ".DS_Store", ".git/config"} {
		f.write(t, f.cloud(alice, n), "x")
	}
	f.write(t, f.cloud(alice, "real.md"), "x")
	f.waitChanges(t, "put:real.md")
	all, _ := f.sync.ListFiles(ctx, f.userRoot.ID, "", "", 100)
	if len(all) != 1 {
		t.Fatalf("index = %+v", all)
	}
}

func TestWatcherDoesNotAnnounceExplorerWritesTwice(t *testing.T) {
	f := newSyncFixture(t)
	ctx := context.Background()
	_ = os.MkdirAll(f.cloud(alice, ""), 0o755)
	_ = os.MkdirAll(f.shared(""), 0o755)
	f.startWatcher(t)
	f.upload(t, alice, "", "doc.md", "one")
	f.upload(t, alice, "", "doc.md", "two")
	f.waitChanges(t, "put:doc.md put:doc.md")
	vs, _ := f.store.ListVersions(ctx, f.userRoot.ID, alice.UserID+"/doc.md")
	for _, v := range vs {
		if v.Source == "server" {
			t.Fatalf("the watcher kept an Explorer write as a server version: %+v", vs)
		}
	}
}

func TestWatcherWatchesRootsAddedWhileRunning(t *testing.T) {
	f := newSyncFixture(t)
	ctx := context.Background()
	f.startWatcher(t)

	// A shared root added on the File roots page, with a file already in its folder.
	dir := t.TempDir()
	f.write(t, dir+"/plan/old.md", "there before")
	r, err := f.store.CreateRoot(ctx, Root{Name: "Added", Folder: dir, Kind: "shared", CreatedBy: owner.UserID}, owner.UserID)
	if err != nil {
		t.Fatal(err)
	}
	f.s.Hub.Publish(Notice{Kind: NoticeResync, RootID: r.ID})
	indexed := func(p string) func() bool {
		return func() bool { ev, _ := f.sync.FileEvents(ctx, r.ID, p, 0, 10); return len(ev) > 0 }
	}
	waitFor(t, "the file already there", indexed("plan/old.md"))
	f.write(t, dir+"/plan/new.md", "written later")
	waitFor(t, "a file written after", indexed("plan/new.md"))
}

package cloudfiles

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/chendingplano/shared/go/api/loggerutil"
)

// scan runs the watcher's reconcile scan once.
func (f *syncFixture) scan(ctx context.Context) {
	w := f.s.NewWatcher(loggerutil.CreateDefaultLogger("MID_TEST_WATCHER"))
	w.refreshRoots(ctx)
	w.reconcile(ctx)
}

func historyKinds(p *HistoryPage) string {
	out := []string{}
	for _, e := range p.Events {
		out = append(out, e.Kind+"/"+e.Source)
	}
	return strings.Join(out, " ")
}

// A shared file's history lists everyone's sends, conflicts, restores, deletes and lock changes,
// newest first, to anyone who may see the file and to nobody else.
func TestFileHistoryKindsAndAccess(t *testing.T) {
	f := newLockFixture(t)
	ctx := context.Background()
	f.s.UserNames = func(_ context.Context, ids []string) map[string]string {
		out := map[string]string{}
		for _, id := range ids {
			out[id] = strings.ToUpper(id)
		}
		return out
	}
	a := sharedLoc(f, "plan/a.md")
	_, err := f.s.Sync(ctx, owner, a, "v2", fingerprintBytes([]byte("plan")), "normal")
	ok(t, err)
	_, err = f.s.Sync(ctx, bob, a, "stale", fingerprintBytes([]byte("plan")), "normal")
	wantStatus(t, err, http.StatusConflict, "changed_meanwhile")
	vs, err := f.s.Versions(ctx, owner, a)
	ok(t, err)
	_, err = f.s.RestoreVersion(ctx, owner, vs[len(vs)-1].ID)
	ok(t, err)
	_, err = f.s.LockFile(ctx, bob, a, 0)
	ok(t, err)
	ok(t, f.s.UnlockFile(ctx, bob, a))
	ok(t, f.s.Delete(ctx, owner, a))
	trash, err := f.s.Trash(ctx, owner)
	ok(t, err)
	_, err = f.s.Restore(ctx, owner, trash[0].ID)
	ok(t, err)

	page, err := f.s.FileHistory(ctx, alice, a, 0, 0)
	ok(t, err)
	// The file was put on disk by the test without the watch, so the first save is its creation.
	want := "restore/explorer delete/explorer unlock/explorer lock/explorer restore/explorer conflict/explorer create/explorer"
	if got := historyKinds(page); got != want {
		t.Fatalf("history = %q, want %q", got, want)
	}
	if e := page.Events[5]; e.UserID != bob.UserID || e.UserName != "U-BOB" || e.Mine || e.Space != "shared" || e.Path != "plan/a.md" {
		t.Fatalf("conflict event = %+v", e)
	}
	// Paging: two at a time, continuing below the last one.
	p1, err := f.s.FileHistory(ctx, alice, a, 0, 2)
	ok(t, err)
	p2, err := f.s.FileHistory(ctx, alice, a, p1.NextBefore, 2)
	ok(t, err)
	if len(p1.Events) != 2 || p1.NextBefore == 0 || p2.Events[0].ID != page.Events[2].ID {
		t.Fatalf("paging: %+v then %+v", p1, p2)
	}
	// Someone who may not see the file, an administrator included, gets 404.
	_, err = f.s.FileHistory(ctx, admin, a, 0, 0)
	wantStatus(t, err, http.StatusNotFound, "not_found")
	// A user's own history lists what they did, wherever it was.
	mine, err := f.s.UserHistory(ctx, bob, 0, 0)
	ok(t, err)
	if got := historyKinds(mine); got != "unlock/explorer lock/explorer conflict/explorer" {
		t.Fatalf("bob's history = %q", got)
	}
	if e := mine.Events[0]; !e.Mine || e.RootName != f.sharedRoot.Name || e.Root != f.sharedRoot.ID {
		t.Fatalf("bob's event = %+v", e)
	}
}

// A device's events carry its name for its owner only.
func TestHistoryNamesOwnDevices(t *testing.T) {
	f := newLockFixture(t)
	ctx := context.Background()
	d, err := f.sync.CreateDevice(ctx, Device{UserID: bob.UserID, Name: "Laptop", OS: "linux", KeyHash: "h"})
	if err != nil {
		t.Fatal(err)
	}
	_, aerr := f.s.LockFile(withDevice(ctx, d.ID), bob, sharedLoc(f, "plan/a.md"), 0)
	ok(t, aerr)
	mine, aerr := f.s.UserHistory(ctx, bob, 0, 0)
	ok(t, aerr)
	if e := mine.Events[0]; e.Source != SourceDevice || e.DeviceID != d.ID || e.DeviceName != "Laptop" {
		t.Fatalf("bob sees %+v", e)
	}
	theirs, aerr := f.s.FileHistory(ctx, owner, sharedLoc(f, "plan/a.md"), 0, 0)
	ok(t, aerr)
	if e := theirs.Events[0]; e.Source != SourceDevice || e.DeviceID != 0 || e.DeviceName != "" {
		t.Fatalf("owner sees %+v", e)
	}
}

// An assistant's write found by the file watch on a file someone has locked is marked as changed
// while locked; when the watch finds the file gone, the delete is marked and the lock ends.
func TestWatcherMarksChangesWhileLocked(t *testing.T) {
	f := newLockFixture(t)
	ctx := context.Background()
	f.startWatcher(t)
	a := sharedLoc(f, "plan/a.md")
	_, err := f.s.LockFile(ctx, bob, a, 0)
	ok(t, err)
	f.write(t, f.shared("plan/a.md"), "written by an assistant")
	var page *HistoryPage
	waitFor(t, "the watcher's send", func() bool {
		page, _ = f.s.FileHistory(ctx, owner, a, 0, 0)
		return len(page.Events) > 0 && page.Events[0].Kind == EventSend && page.Events[0].Source == SourceWatcher && page.Events[0].LockedBy != ""
	})
	if page.Events[0].LockedBy != bob.UserID {
		t.Fatalf("marked for %q", page.Events[0].LockedBy)
	}
	// An unlocked file's change carries no mark.
	f.write(t, f.shared("plan/b.md"), "b changed")
	waitFor(t, "the unlocked send", func() bool {
		p, _ := f.s.FileHistory(ctx, owner, sharedLoc(f, "plan/b.md"), 0, 0)
		return len(p.Events) > 1 && p.Events[0].Source == SourceWatcher
	})
	if p, _ := f.s.FileHistory(ctx, owner, sharedLoc(f, "plan/b.md"), 0, 0); p.Events[0].LockedBy != "" {
		t.Fatalf("unlocked file marked: %+v", p.Events[0])
	}
	if err := os.Remove(f.shared("plan/a.md")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the watcher's delete", func() bool {
		page, _ = f.s.FileHistory(ctx, owner, a, 0, 0)
		return strings.HasPrefix(historyKinds(page), "unlock/server delete/watcher")
	})
	if page.Events[1].LockedBy != bob.UserID || page.Events[0].Reason != "The file was deleted" {
		t.Fatalf("history = %+v", page.Events[:2])
	}
	if _, found, _ := f.sync.ActiveLock(ctx, f.sharedRoot.ID, "plan/a.md", f.clock); found {
		t.Fatal("the lock outlived the file")
	}
}

func TestHistoryOverTheSyncAPI(t *testing.T) {
	ss := newSyncServer(t)
	ss.write(t, ss.shared("plan/a.md"), "plan")
	ss.grant(t, "plan", "user", bob.UserID, "edit", true)
	bobDev := ss.client(t, bob, "Laptop")
	aliceDev := ss.client(t, alice, "Desk")
	if r := bobDev.put("shared", ss.sharedRoot.ID, "plan/a.md", sum("plan"), "bob"); r.status != 200 {
		t.Fatalf("put: %d %s", r.status, r.body)
	}
	r := bobDev.do(http.MethodGet, "/history/file"+q("shared", ss.sharedRoot.ID, "plan/a.md"), nil, nil)
	var page HistoryPage
	if r.status != 200 || json.Unmarshal(r.body, &page) != nil || len(page.Events) == 0 || page.Events[0].Kind != EventCreate || page.Events[0].DeviceName != "Laptop" {
		t.Fatalf("file history: %d %s", r.status, r.body)
	}
	r = bobDev.do(http.MethodGet, "/history/mine?limit=1", nil, nil)
	page = HistoryPage{}
	if r.status != 200 || json.Unmarshal(r.body, &page) != nil || len(page.Events) != 1 || page.NextBefore == 0 {
		t.Fatalf("own history: %d %s", r.status, r.body)
	}
	if r = aliceDev.do(http.MethodGet, "/history/file"+q("shared", ss.sharedRoot.ID, "plan/a.md"), nil, nil); r.status != http.StatusNotFound {
		t.Fatalf("hidden file: %d %s", r.status, r.body)
	}
}

// A file's history follows it through its renames, the renames of folders above it, and a delete
// followed by a restore, back to its creation; a new file at a reused path starts its own.
func TestHistoryFollowsRenamesToCreation(t *testing.T) {
	f := newSyncFixture(t)
	ctx := context.Background()
	_, err := f.s.MakeFolder(ctx, alice, cloudLoc(""), "drafts")
	ok(t, err)
	f.upload(t, alice, "drafts", "report-1.md", "one")
	_, err = f.s.Rename(ctx, alice, cloudLoc("drafts/report-1.md"), "report-2.md")
	ok(t, err)
	_, err = f.s.Sync(ctx, alice, cloudLoc("drafts/report-2.md"), "two", fingerprintBytes([]byte("one")), "normal")
	ok(t, err)
	_, err = f.s.Rename(ctx, alice, cloudLoc("drafts"), "final")
	ok(t, err)
	ok(t, f.s.Delete(ctx, alice, cloudLoc("final/report-2.md")))
	trash, err := f.s.Trash(ctx, alice)
	ok(t, err)
	_, err = f.s.Restore(ctx, alice, trash[0].ID)
	ok(t, err)

	page, err := f.s.FileHistory(ctx, alice, cloudLoc("final/report-2.md"), 0, 0)
	ok(t, err)
	got := []string{}
	for _, e := range page.Events {
		got = append(got, e.Kind+":"+e.Path+"<"+e.OldPath)
	}
	want := "restore:final/report-2.md< delete:final/report-2.md< rename:final<drafts send:drafts/report-2.md< " +
		"rename:drafts/report-2.md<drafts/report-1.md create:drafts/report-1.md<"
	if strings.Join(got, " ") != want {
		t.Fatalf("history =\n%s\nwant\n%s", strings.Join(got, " "), want)
	}
	// Paging walks the same list.
	p2, err := f.s.FileHistory(ctx, alice, cloudLoc("final/report-2.md"), page.Events[3].ID, 10)
	ok(t, err)
	if len(p2.Events) != 2 || p2.Events[1].Kind != EventCreate {
		t.Fatalf("second page = %+v", p2.Events)
	}

	// A new file where another was deleted starts its own history.
	f.upload(t, alice, "", "a.md", "first")
	ok(t, f.s.Delete(ctx, alice, cloudLoc("a.md")))
	f.upload(t, alice, "", "a.md", "second")
	fresh, err := f.s.FileHistory(ctx, alice, cloudLoc("a.md"), 0, 0)
	ok(t, err)
	if historyKinds(fresh) != "create/explorer" {
		t.Fatalf("reused path history = %q", historyKinds(fresh))
	}
}

// Views (once per ten minutes), downloads, sharing, version keeping, trash viewing and purges are
// logged.
func TestEveryOperationIsLogged(t *testing.T) {
	f := newLockFixture(t)
	ctx := context.Background()
	f.scan(ctx) // the files the fixture put on disk are indexed, as at a server start
	a := sharedLoc(f, "plan/a.md")
	_, err := f.s.Text(ctx, alice, a)
	ok(t, err)
	_, err = f.s.Text(ctx, alice, a)
	ok(t, err)
	_, _, err = f.s.File(ctx, alice, a, true)
	ok(t, err)
	g := f.grant(t, "plan/a.md", "user", alice.UserID, "edit", false)
	_, err = f.s.RemoveGrant(ctx, owner, g.ID)
	ok(t, err)
	_, err = f.s.AddGrant(ctx, owner, a, "user", bob.UserID, "view", false)
	ok(t, err)
	_, err = f.s.Sync(ctx, owner, a, "v2", fingerprintBytes([]byte("plan")), "normal")
	ok(t, err)
	vs, err := f.s.Versions(ctx, owner, a)
	ok(t, err)
	ok(t, f.s.KeepVersion(ctx, owner, vs[0].ID, true))
	ok(t, f.s.Delete(ctx, owner, a))
	trash, err := f.s.Trash(ctx, owner)
	ok(t, err)
	disk, name, err := f.s.TrashFile(ctx, owner, trash[0].ID, false)
	ok(t, err)
	if b, _ := os.ReadFile(disk); string(b) != "v2" || name != "a.md" {
		t.Fatalf("trash content %q %q", b, name)
	}
	if _, _, err = f.s.TrashFile(ctx, alice, trash[0].ID, false); err == nil {
		t.Fatal("alice, who may not restore it, read the deleted file")
	}
	f.clock = f.clock.Add(31 * 24 * time.Hour)
	f.s.Cleanup(ctx, loggerutil.CreateDefaultLogger("MID_TEST_CLEANUP"))

	page, err := f.s.FileHistory(ctx, owner, a, 0, 0)
	ok(t, err)
	want := "purge/server view/explorer delete/explorer keep/explorer send/explorer share/explorer unshare/explorer download/explorer view/explorer create/watcher"
	if got := historyKinds(page); got != want {
		t.Fatalf("history = %q\nwant      %q", got, want)
	}
	if page.Events[1].Reason != "In the trash" || !strings.Contains(page.Events[5].Reason, "view") {
		t.Fatalf("reasons: %+v", page.Events)
	}
}

// Version pruning logs one purge per file with the count.
func TestPrunedVersionsAreLogged(t *testing.T) {
	f := newLockFixture(t)
	ctx := context.Background()
	base := f.s.Settings
	f.s.Settings = func() Settings { s := base(); s.Files.VersionWindowMinutes, s.Files.VersionMax = 0, 2; return s }
	a := sharedLoc(f, "plan/a.md")
	body := "plan"
	for _, next := range []string{"v2", "v3", "v4", "v5"} {
		_, err := f.s.Sync(ctx, owner, a, next, fingerprintBytes([]byte(body)), "normal")
		ok(t, err)
		body = next
	}
	f.s.Cleanup(ctx, loggerutil.CreateDefaultLogger("MID_TEST_CLEANUP"))
	page, err := f.s.FileHistory(ctx, owner, a, 0, 1)
	ok(t, err)
	if e := page.Events[0]; e.Kind != EventPurge || !strings.HasPrefix(e.Reason, "3 older versions removed") {
		t.Fatalf("purge entry = %+v", e)
	}
}

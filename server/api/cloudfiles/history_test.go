package cloudfiles

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
)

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
	want := "restore/explorer delete/explorer unlock/explorer lock/explorer restore/explorer conflict/explorer send/explorer"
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
	if r.status != 200 || json.Unmarshal(r.body, &page) != nil || len(page.Events) == 0 || page.Events[0].Kind != EventSend || page.Events[0].DeviceName != "Laptop" {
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

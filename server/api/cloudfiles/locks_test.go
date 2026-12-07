package cloudfiles

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/chendingplano/shared/go/api/loggerutil"
)

var admin = Caller{UserID: "u-admin", Admin: true, ValidRoles: []string{"engineer", "admin"}}

// newLockFixture has a shared file plan/a.md owned by owner, which bob may edit and alice may view.
func newLockFixture(t *testing.T) *syncFixture {
	t.Helper()
	f := newSyncFixture(t)
	base := f.s.Settings
	f.s.Settings = func() Settings {
		s := base()
		s.Files.LockDefaultMinutes, s.Files.LockMaxHours, s.Files.LockWarningMinutes = 60, 24, 5
		return s
	}
	f.write(t, f.shared("plan/a.md"), "plan")
	f.write(t, f.shared("plan/b.md"), "b")
	f.grant(t, "plan", "user", bob.UserID, "edit", true)
	f.grant(t, "plan", "user", alice.UserID, "view", true)
	return f
}

func sharedLoc(f *syncFixture, p string) Location {
	return Location{Space: "shared", RootID: f.sharedRoot.ID, Path: p}
}

func wantStatus(t *testing.T, err *apiError, status int, code string) {
	t.Helper()
	if err == nil || err.Status != status || (code != "" && err.Code != code) {
		t.Fatalf("got %v, want %d %s", err, status, code)
	}
	if !strings.Contains(err.Msg, "(MID-") {
		t.Fatalf("message %q has no message ID", err.Msg)
	}
}

func TestLockRules(t *testing.T) {
	f := newLockFixture(t)
	ctx := context.Background()
	v, err := f.s.LockFile(ctx, bob, sharedLoc(f, "plan/a.md"), 0)
	ok(t, err)
	if !v.ExpiresAt.Equal(f.clock.Add(time.Hour)) || !v.Mine || v.Holder != bob.UserID {
		t.Fatalf("lock = %+v", v)
	}
	_, err = f.s.LockFile(ctx, owner, sharedLoc(f, "plan/a.md"), 0)
	wantStatus(t, err, http.StatusLocked, "locked")
	if err.Params["holder"] != bob.UserID || err.Params["until"] == "" {
		t.Fatalf("refusal params %v", err.Params)
	}
	_, err = f.s.LockFile(ctx, bob, sharedLoc(f, "plan/b.md"), 25*60)
	wantStatus(t, err, http.StatusBadRequest, "lock_too_long")
	if err.Params["max_hours"] != "24" {
		t.Fatalf("max = %v", err.Params)
	}
	_, err = f.s.LockFile(ctx, alice, sharedLoc(f, "plan/b.md"), 0)
	wantStatus(t, err, http.StatusForbidden, "not_allowed")
	_, err = f.s.LockFile(ctx, bob, sharedLoc(f, "plan"), 0)
	wantStatus(t, err, http.StatusBadRequest, "lock_file_only")
	f.write(t, f.cloud(alice, "mine.md"), "x")
	_, err = f.s.LockFile(ctx, alice, cloudLoc("mine.md"), 0)
	wantStatus(t, err, http.StatusBadRequest, "lock_shared_only")
}

func TestLockStopsOthers(t *testing.T) {
	f := newLockFixture(t)
	ctx := context.Background()
	fp := fingerprintBytes([]byte("plan"))
	// A version to restore later.
	_, err := f.s.Sync(ctx, owner, sharedLoc(f, "plan/a.md"), "plan v2", fp, "normal")
	ok(t, err)
	vs, _ := f.s.Versions(ctx, owner, sharedLoc(f, "plan/a.md"))
	fp = fingerprintBytes([]byte("plan v2"))
	_, err = f.s.LockFile(ctx, bob, sharedLoc(f, "plan/a.md"), 30)
	ok(t, err)

	_, err = f.s.Sync(ctx, owner, sharedLoc(f, "plan/a.md"), "owner edit", fp, "normal")
	wantStatus(t, err, http.StatusLocked, "locked")
	_, err = f.s.Upload(ctx, owner, sharedLoc(f, "plan"), "a.md", strings.NewReader("upload"), true)
	wantStatus(t, err, http.StatusLocked, "locked")
	_, err = f.s.Rename(ctx, owner, sharedLoc(f, "plan/a.md"), "c.md")
	wantStatus(t, err, http.StatusLocked, "locked")
	wantStatus(t, f.s.Delete(ctx, owner, sharedLoc(f, "plan/a.md")), http.StatusLocked, "locked")
	_, err = f.s.RestoreVersion(ctx, owner, vs[len(vs)-1].ID)
	wantStatus(t, err, http.StatusLocked, "locked")
	// A folder holding the locked file can be neither renamed nor deleted by others.
	_, err = f.s.Rename(ctx, owner, sharedLoc(f, "plan"), "plans")
	wantStatus(t, err, http.StatusLocked, "locked")
	wantStatus(t, f.s.Delete(ctx, owner, sharedLoc(f, "plan")), http.StatusLocked, "locked")
	// Others still read it; the listing shows the lock and offers no edit.
	tr, err := f.s.Text(ctx, alice, sharedLoc(f, "plan/a.md"))
	ok(t, err)
	if tr.Text != "plan v2" {
		t.Fatalf("text = %q", tr.Text)
	}
	l, err := f.s.List(ctx, owner, sharedLoc(f, "plan"))
	ok(t, err)
	row := l.Items[0]
	if row.Name != "a.md" || row.Lock == nil || row.Lock.Holder != bob.UserID || row.Lock.Mine || row.CanEdit {
		t.Fatalf("owner's row = %+v %+v", row, row.Lock)
	}
	if l.Items[1].Lock != nil || !l.Items[1].CanEdit {
		t.Fatalf("unlocked row = %+v", l.Items[1])
	}
	l, _ = f.s.List(ctx, bob, sharedLoc(f, "plan"))
	if !l.Items[0].Lock.Mine || !l.Items[0].CanEdit {
		t.Fatalf("holder's row = %+v", l.Items[0])
	}
	// The holder works on.
	_, err = f.s.Sync(ctx, bob, sharedLoc(f, "plan/a.md"), "bob edit", fp, "normal")
	ok(t, err)
}

func TestLockExtendUnlockExpire(t *testing.T) {
	f := newLockFixture(t)
	ctx := context.Background()
	logger := loggerutil.CreateDefaultLogger("20261207-904")
	notices, stop := f.s.Hub.Subscribe()
	defer stop()
	_, err := f.s.LockFile(ctx, bob, sharedLoc(f, "plan/a.md"), 30)
	ok(t, err)
	f.clock = f.clock.Add(20 * time.Minute)
	v, err := f.s.ExtendLock(ctx, bob, sharedLoc(f, "plan/a.md"), 60)
	ok(t, err)
	if !v.ExpiresAt.Equal(f.clock.Add(time.Hour)) {
		t.Fatalf("extended to %v", v.ExpiresAt)
	}
	_, err = f.s.ExtendLock(ctx, bob, sharedLoc(f, "plan/a.md"), 24*60+1)
	wantStatus(t, err, http.StatusBadRequest, "lock_too_long")
	_, err = f.s.ExtendLock(ctx, owner, sharedLoc(f, "plan/a.md"), 10)
	wantStatus(t, err, http.StatusLocked, "locked")
	wantStatus(t, f.s.UnlockFile(ctx, owner, sharedLoc(f, "plan/a.md")), http.StatusLocked, "locked")

	// Five minutes before the end the holder, and only the holder, is told once.
	drain(notices)
	f.clock = f.clock.Add(56 * time.Minute)
	f.s.SweepLocks(ctx, logger)
	f.s.SweepLocks(ctx, logger)
	got := drain(notices)
	if len(got) != 1 || got[0].Detail != "ending" || got[0].UserID != bob.UserID {
		t.Fatalf("warning notices = %+v", got)
	}
	// At the end others may change the file with nobody doing anything.
	f.clock = f.clock.Add(5 * time.Minute)
	_, err = f.s.Sync(ctx, owner, sharedLoc(f, "plan/a.md"), "owner edit", fingerprintBytes([]byte("plan")), "normal")
	ok(t, err)
	f.s.SweepLocks(ctx, logger)
	if got = drain(notices); len(got) == 0 || got[len(got)-1].Detail != "expired" {
		t.Fatalf("expiry notices = %+v", got)
	}
	if ls, _ := f.sync.ListActiveLocks(ctx, f.clock.Add(-time.Hour)); len(ls) != 0 {
		t.Fatalf("lock not released: %+v", ls)
	}
	// A new lock after an ended one, and unlock by the holder.
	_, err = f.s.LockFile(ctx, owner, sharedLoc(f, "plan/a.md"), 10)
	ok(t, err)
	ok(t, f.s.UnlockFile(ctx, owner, sharedLoc(f, "plan/a.md")))
	wantStatus(t, f.s.UnlockFile(ctx, owner, sharedLoc(f, "plan/a.md")), http.StatusNotFound, "not_locked")
	kinds := map[string]int{}
	for _, e := range f.sync.events {
		kinds[e.Kind]++
	}
	if kinds[EventLock] != 2 || kinds[EventExtend] != 1 || kinds[EventUnlock] != 2 {
		t.Fatalf("history = %v", kinds)
	}
}

// An ended lock the sweep has not released yet does not block a new lock.
func TestLockOverUnsweptLock(t *testing.T) {
	f := newLockFixture(t)
	ctx := context.Background()
	_, err := f.s.LockFile(ctx, bob, sharedLoc(f, "plan/a.md"), 10)
	ok(t, err)
	f.clock = f.clock.Add(11 * time.Minute)
	v, err := f.s.LockFile(ctx, owner, sharedLoc(f, "plan/a.md"), 10)
	ok(t, err)
	if v.Holder != owner.UserID {
		t.Fatalf("lock = %+v", v)
	}
}

func drain(ch <-chan Notice) []Notice {
	out := []Notice{}
	for {
		select {
		case n := <-ch:
			if n.Kind == NoticeLock {
				out = append(out, n)
			}
		default:
			return out
		}
	}
}

func TestLockFollowsFile(t *testing.T) {
	f := newLockFixture(t)
	ctx := context.Background()
	_, err := f.s.LockFile(ctx, owner, sharedLoc(f, "plan/a.md"), 0)
	ok(t, err)
	_, err = f.s.Rename(ctx, owner, sharedLoc(f, "plan/a.md"), "c.md")
	ok(t, err)
	_, err = f.s.Rename(ctx, owner, sharedLoc(f, "plan"), "plans")
	ok(t, err)
	if l, found, _ := f.sync.ActiveLock(ctx, f.sharedRoot.ID, "plans/c.md", f.clock); !found || l.UserID != owner.UserID {
		t.Fatal("lock did not follow the renames")
	}
	ok(t, f.s.Delete(ctx, owner, sharedLoc(f, "plans/c.md")))
	if _, found, _ := f.sync.ActiveLock(ctx, f.sharedRoot.ID, "plans/c.md", f.clock); found {
		t.Fatal("lock survived the delete")
	}
}

func TestLockAdminForceRelease(t *testing.T) {
	f := newLockFixture(t)
	ctx := context.Background()
	_, err := f.s.LockFile(ctx, bob, sharedLoc(f, "plan/a.md"), 0)
	ok(t, err)
	list, err := f.s.AdminLocks(ctx)
	ok(t, err)
	if len(list) != 1 || list[0].Path != "plan/a.md" || list[0].Holder != bob.UserID || list[0].RootName != "Team" {
		t.Fatalf("admin list = %+v", list)
	}
	wantStatus(t, f.s.ForceRelease(ctx, owner, list[0].ID), http.StatusForbidden, "admin_only")
	ok(t, f.s.ForceRelease(ctx, admin, list[0].ID))
	wantStatus(t, f.s.ForceRelease(ctx, admin, list[0].ID), http.StatusNotFound, "not_found")
	released := false
	for _, e := range f.sync.events {
		released = released || (e.Kind == EventForce && e.UserID == bob.UserID && e.Path == "plan/a.md")
	}
	if !released {
		t.Fatal("holder not told in the history")
	}
	// The administrator still cannot open the file.
	_, err = f.s.Text(ctx, admin, sharedLoc(f, "plan/a.md"))
	wantStatus(t, err, http.StatusNotFound, "not_found")
	// Others may change it again.
	_, err = f.s.Sync(ctx, owner, sharedLoc(f, "plan/a.md"), "owner edit", fingerprintBytes([]byte("plan")), "normal")
	ok(t, err)
}

func TestLocksOverTheSyncAPI(t *testing.T) {
	ss := newSyncServer(t)
	ss.write(t, ss.shared("plan/a.md"), "plan")
	ss.grant(t, "plan", "user", bob.UserID, "edit", true)
	base := ss.s.Settings
	ss.s.Settings = func() Settings {
		s := base()
		s.Files.LockMaxHours, s.Files.LockWarningMinutes = 24, 5
		return s
	}
	bobLaptop := ss.client(t, bob, "Laptop")
	bobDesk := ss.client(t, bob, "Desk")
	ownerDev := ss.client(t, owner, "Owner's")
	events, stop := ownerDev.stream(0)
	defer stop()
	waitEvent(t, events, NoticeSettings)
	r := bobLaptop.send(http.MethodPost, "/lock", map[string]any{"space": "shared", "root": ss.sharedRoot.ID, "path": "plan/a.md"})
	if r.status != 200 || r.json()["mine"] != true {
		t.Fatalf("lock: %d %s", r.status, r.body)
	}
	waitEvent(t, events, NoticeLock)
	r = ownerDev.do(http.MethodGet, "/locks", nil, nil)
	if r.status != 200 || !strings.Contains(string(r.body), `"path":"plan/a.md"`) || !strings.Contains(string(r.body), `"mine":false`) {
		t.Fatalf("locks: %d %s", r.status, r.body)
	}
	// A change made before the lock reached the owner's device is refused; the holder's other device works on.
	if r = ownerDev.put("shared", ss.sharedRoot.ID, "plan/a.md", sum("plan"), "late"); r.status != http.StatusLocked {
		t.Fatalf("late change: %d %s", r.status, r.body)
	}
	if r = bobDesk.put("shared", ss.sharedRoot.ID, "plan/a.md", sum("plan"), "bob"); r.status != 200 {
		t.Fatalf("holder's desk: %d %s", r.status, r.body)
	}
	if r = bobDesk.send(http.MethodPost, "/unlock", map[string]any{"space": "shared", "root": ss.sharedRoot.ID, "path": "plan/a.md"}); r.status != 200 {
		t.Fatalf("unlock: %d %s", r.status, r.body)
	}
	waitEvent(t, events, NoticeLock)
}

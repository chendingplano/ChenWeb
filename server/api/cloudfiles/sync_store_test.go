package cloudfiles

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"testing"
	"time"

	_ "github.com/lib/pq"
)

var (
	_ SyncStore = SQLSyncStore{}
	_ SyncStore = (*memSyncStore)(nil)
)

func TestMemSyncStore(t *testing.T) {
	clock := time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)
	m := newMemSyncStore(func() time.Time { return clock })
	syncStoreContract(t, m, 1, "mem-u1", "mem-u2", clock, true)
}

// TestSQLSyncStoreAgainstPostgres runs the same contract on the real tables. It runs only with
// CLOUDFILES_TEST_PG=1 and the database given by the PG* variables, makes its own shared root
// and users, and removes every row it made. It does not test pruning, which is database-wide.
func TestSQLSyncStoreAgainstPostgres(t *testing.T) {
	if os.Getenv("CLOUDFILES_TEST_PG") != "1" {
		t.Skip("CLOUDFILES_TEST_PG=1 not set")
	}
	db, err := sql.Open("postgres", "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := db.Ping(); err != nil {
		t.Fatal(err)
	}
	store := Store(SQLStore{DB: func() *sql.DB { return db }})
	suffix := randomHex(4)
	root, err := store.CreateRoot(context.Background(), Root{Name: "it-sync-" + suffix, Folder: t.TempDir(), Kind: "shared", CreatedBy: "it"}, "it-sync-owner-"+suffix)
	if err != nil {
		t.Fatal(err)
	}
	u1, u2 := "it-sync-u1-"+suffix, "it-sync-u2-"+suffix
	t.Cleanup(func() {
		_, _ = db.Exec(`DELETE FROM kb.file_root_dirs WHERE id=$1`, root.ID)
		_, _ = db.Exec(`DELETE FROM kb.file_sync_devices WHERE user_id IN ($1,$2)`, u1, u2)
		_, _ = db.Exec(`DELETE FROM kb.file_sync_codes WHERE user_id IN ($1,$2)`, u1, u2)
		_, _ = db.Exec(`DELETE FROM kb.file_sync_events WHERE user_id IN ($1,$2)`, u1, u2)
		_, _ = db.Exec(`DELETE FROM kb.file_sync_folder_choices WHERE user_id IN ($1,$2)`, u1, u2)
	})
	syncStoreContract(t, SQLSyncStore{DB: func() *sql.DB { return db }}, root.ID, u1, u2, time.Now(), false)
}

// syncStoreContract checks one SyncStore. now is the clock the store uses for new rows; global is
// true when the store holds only this test's rows, so whole-store answers can be checked exactly.
func syncStoreContract(t *testing.T, st SyncStore, root int64, u1, u2 string, now time.Time, global bool) {
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	t.Run("index", func(t *testing.T) {
		for _, f := range []FileRec{{RootID: root, Path: "a", IsFolder: true}, {RootID: root, Path: "a/x.md", Fingerprint: "f1", Size: 3, ModifiedAt: now},
			{RootID: root, Path: "a/b", IsFolder: true}, {RootID: root, Path: "a/b/y.md", Fingerprint: "f2", Size: 4, ModifiedAt: now}, {RootID: root, Path: "ab.md", Fingerprint: "f3", ModifiedAt: now}} {
			must(st.UpsertFile(ctx, f))
		}
		must(st.UpsertFile(ctx, FileRec{RootID: root, Path: "a/x.md", Fingerprint: "f1b", Size: 5, ModifiedAt: now, NotAllowedReason: "bad"}))
		f, ok, err := st.GetFile(ctx, root, "a/x.md")
		must(err)
		if !ok || f.Fingerprint != "f1b" || f.Size != 5 || f.NotAllowedReason != "bad" {
			t.Fatalf("upsert did not update: %+v", f)
		}
		if _, ok, _ := st.GetFile(ctx, root, "nope"); ok {
			t.Fatal("missing file found")
		}
		// 'a' covers a/..., not ab.md.
		ls, err := st.ListFiles(ctx, root, "a", "", 100)
		must(err)
		if len(ls) != 4 {
			t.Fatalf("prefix a: want 4 entries, got %d: %+v", len(ls), ls)
		}
		all, _ := st.ListFiles(ctx, root, "", "", 100)
		if len(all) != 5 {
			t.Fatalf("all: want 5, got %d", len(all))
		}
		page, _ := st.ListFiles(ctx, root, "", all[1].Path, 2)
		if len(page) != 2 || page[0].Path != all[2].Path {
			t.Fatalf("paging wrong: %+v", page)
		}
		must(st.MoveFiles(ctx, root, "a", "z"))
		if _, ok, _ := st.GetFile(ctx, root, "z/b/y.md"); !ok {
			t.Fatal("move did not carry children")
		}
		if _, ok, _ := st.GetFile(ctx, root, "a/x.md"); ok {
			t.Fatal("old path remains")
		}
		if _, ok, _ := st.GetFile(ctx, root, "ab.md"); !ok {
			t.Fatal("move touched a sibling that only shares a name prefix")
		}
		must(st.DeleteFiles(ctx, root, "z"))
		left, _ := st.ListFiles(ctx, root, "", "", 100)
		if len(left) != 1 || left[0].Path != "ab.md" {
			t.Fatalf("delete should leave only ab.md: %+v", left)
		}
		// Paths are ordered by bytes ("Zed" before "alpha"), and paging continues in that order.
		must(st.UpsertFile(ctx, FileRec{RootID: root, Path: "Zed.md", ModifiedAt: now}))
		must(st.UpsertFile(ctx, FileRec{RootID: root, Path: "alpha.md", ModifiedAt: now}))
		first, _ := st.ListFiles(ctx, root, "", "", 1)
		rest, _ := st.ListFiles(ctx, root, "", first[0].Path, 10)
		if first[0].Path != "Zed.md" || len(rest) != 2 || rest[0].Path != "ab.md" || rest[1].Path != "alpha.md" {
			t.Fatalf("byte order paging: %v then %+v", first, rest)
		}
	})

	t.Run("changes", func(t *testing.T) {
		c1, err := st.AppendChange(ctx, Change{RootID: root, Path: "p", Kind: ChangePut, Fingerprint: "f", Size: 1, UserID: u1})
		must(err)
		c2, _ := st.AppendChange(ctx, Change{RootID: root, Path: "q", OldPath: "p", Kind: ChangeMove, UserID: u1})
		c3, _ := st.AppendChange(ctx, Change{RootID: root, Path: "q", Kind: ChangeDelete, UserID: u2})
		if !(c1.ID < c2.ID && c2.ID < c3.ID) {
			t.Fatalf("ids must grow: %d %d %d", c1.ID, c2.ID, c3.ID)
		}
		got, err := st.ChangesAfter(ctx, []int64{root}, c1.ID, 10)
		must(err)
		if len(got) != 2 || got[0].ID != c2.ID || got[0].OldPath != "p" || got[1].Kind != ChangeDelete {
			t.Fatalf("after c1: %+v", got)
		}
		if got, _ := st.ChangesAfter(ctx, []int64{root}, c1.ID, 1); len(got) != 1 {
			t.Fatal("limit ignored")
		}
		if got, _ := st.ChangesAfter(ctx, []int64{root + 999999}, 0, 10); len(got) != 0 {
			t.Fatal("changes of a root not asked for were returned")
		}
		lo, hi, ok, err := st.ChangeRange(ctx)
		must(err)
		if !ok || lo > c1.ID || hi < c3.ID {
			t.Fatalf("range %d..%d does not cover %d..%d", lo, hi, c1.ID, c3.ID)
		}
		if global {
			if n, _ := st.PruneChanges(ctx, now.Add(time.Hour)); n != 3 {
				t.Fatalf("prune removed %d, want 3", n)
			}
			if _, _, ok, _ := st.ChangeRange(ctx); ok {
				t.Fatal("range after prune should be empty")
			}
		}
	})

	t.Run("devices and codes", func(t *testing.T) {
		d, err := st.CreateDevice(ctx, Device{UserID: u1, Name: "laptop", OS: "darwin", KeyHash: "hash-" + u1})
		must(err)
		got, ok, _ := st.DeviceByKeyHash(ctx, "hash-"+u1)
		if !ok || got.ID != d.ID || got.Name != "laptop" {
			t.Fatalf("lookup by hash: %+v %v", got, ok)
		}
		if _, ok, _ := st.DeviceByKeyHash(ctx, "other"); ok {
			t.Fatal("unknown hash matched")
		}
		if _, err := st.CreateDevice(ctx, Device{UserID: u1, Name: "dup", KeyHash: "hash-" + u1}); err == nil {
			t.Fatal("two devices with one key hash")
		}
		at := now.Add(time.Minute)
		must(st.TouchDevice(ctx, d.ID, at))
		if ds, _ := st.ListDevices(ctx, u1); len(ds) != 1 || !ds[0].LastSeenAt.Equal(at) {
			t.Fatalf("touch/list: %+v", ds)
		}
		if ok, _ := st.DeleteDevice(ctx, u2, d.ID); ok {
			t.Fatal("another user removed the device")
		}
		if ok, _ := st.DeleteDevice(ctx, u1, d.ID); !ok {
			t.Fatal("owner could not remove the device")
		}
		if _, ok, _ := st.DeviceByKeyHash(ctx, "hash-"+u1); ok {
			t.Fatal("removed device's key still found")
		}

		must(st.SaveCode(ctx, SignInCode{UserID: u1, CodeHash: "code-" + u1, Challenge: "ch", ExpiresAt: now.Add(5 * time.Minute)}))
		c, ok, err := st.UseCode(ctx, "code-"+u1, now)
		must(err)
		if !ok || c.UserID != u1 || c.Challenge != "ch" {
			t.Fatalf("code not usable: %+v %v", c, ok)
		}
		if _, ok, _ := st.UseCode(ctx, "code-"+u1, now); ok {
			t.Fatal("code used twice")
		}
		must(st.SaveCode(ctx, SignInCode{UserID: u1, CodeHash: "old-" + u1, Challenge: "ch", ExpiresAt: now.Add(5 * time.Minute)}))
		if _, ok, _ := st.UseCode(ctx, "old-"+u1, now.Add(6*time.Minute)); ok {
			t.Fatal("expired code accepted")
		}
		if _, ok, _ := st.UseCode(ctx, "nothing", now); ok {
			t.Fatal("unknown code accepted")
		}
	})

	t.Run("history", func(t *testing.T) {
		for i, k := range []string{"send", "fetch", "conflict"} {
			_, err := st.InsertEvent(ctx, SyncEvent{UserID: u1, RootID: root, Path: "doc.md", Kind: k, Reason: map[bool]string{true: "both changed"}[i == 2]})
			must(err)
		}
		_, err := st.InsertEvent(ctx, SyncEvent{UserID: u2, RootID: root, Path: "doc.md", Kind: "send", Source: "watcher", LockedBy: u1})
		must(err)
		_, err = st.InsertEvent(ctx, SyncEvent{UserID: u1, Kind: "sign_in"})
		must(err)
		fe, _ := st.FileEvents(ctx, root, "doc.md", 0, 10)
		if len(fe) != 4 || fe[0].Source != "watcher" || fe[0].LockedBy != u1 || fe[3].Kind != "send" || fe[3].Source != "device" || fe[3].LockedBy != "" {
			t.Fatalf("file events newest first: %+v", fe)
		}
		if fe, _ := st.FileEvents(ctx, root, "doc.md", 0, 2); len(fe) != 2 {
			t.Fatal("limit ignored")
		}
		if older, _ := st.FileEvents(ctx, root, "doc.md", fe[1].ID, 10); len(older) != 2 || older[0].ID != fe[2].ID {
			t.Fatalf("before cursor: %+v", older)
		}
		// The user's own events, and the change found on a file they had locked.
		ue, _ := st.UserEvents(ctx, u1, 0, 10)
		if len(ue) != 5 || ue[0].Kind != "sign_in" || ue[0].RootID != 0 || ue[1].LockedBy != u1 {
			t.Fatalf("user events: %+v", ue)
		}
		if older, _ := st.UserEvents(ctx, u1, ue[1].ID, 10); len(older) != 3 || older[0].Kind != "conflict" {
			t.Fatalf("user events before cursor: %+v", older)
		}
		// The trail of d/x.md: its own entries and renames of the folders above it, not of look-alikes.
		for _, e := range []SyncEvent{
			{RootID: root, Path: "c/x.md", Kind: "create"},
			{RootID: root, Path: "d", OldPath: "c", Kind: "rename"},
			{RootID: root, Path: "dd/x.md", Kind: "create"},
			{RootID: root, Path: "d_/x.md", Kind: "send"},
			{RootID: root, Path: "dd", OldPath: "e", Kind: "move"},
			{RootID: root, Path: "d/x.md", Kind: "send", Assistant: "codex", SessionID: "s-1", Attribution: "exact"},
		} {
			_, err := st.InsertEvent(ctx, e)
			must(err)
		}
		trail, err := st.TrailEvents(ctx, root, "d/x.md", 0, 10)
		must(err)
		if len(trail) != 2 || trail[0].Kind != "send" || trail[0].Attribution != "exact" || trail[0].SessionID != "s-1" ||
			trail[1].Kind != "rename" || trail[1].OldPath != "c" {
			t.Fatalf("trail = %+v", trail)
		}
		if older, _ := st.TrailEvents(ctx, root, "c/x.md", trail[1].ID, 10); len(older) != 1 || older[0].Kind != "create" {
			t.Fatalf("trail before the rename = %+v", older)
		}
		if global {
			if n, _ := st.PruneEvents(ctx, now.Add(time.Hour)); n != 11 {
				t.Fatalf("prune removed %d, want 11", n)
			}
		}
	})

	t.Run("locks", func(t *testing.T) {
		l, err := st.InsertLock(ctx, Lock{RootID: root, Path: "s.md", UserID: u1, ExpiresAt: now.Add(time.Hour)})
		must(err)
		if _, err := st.InsertLock(ctx, Lock{RootID: root, Path: "s.md", UserID: u2, ExpiresAt: now.Add(time.Hour)}); !errors.Is(err, ErrLockHeld) {
			t.Fatalf("second lock: want ErrLockHeld, got %v", err)
		}
		got, ok, _ := st.ActiveLock(ctx, root, "s.md", now)
		if !ok || got.UserID != u1 || got.ID != l.ID {
			t.Fatalf("active lock: %+v %v", got, ok)
		}
		if _, ok, _ := st.ActiveLock(ctx, root, "s.md", now.Add(2*time.Hour)); ok {
			t.Fatal("expired lock reported active")
		}
		// An expired lock still blocks a new one until it is released.
		if _, err := st.InsertLock(ctx, Lock{RootID: root, Path: "s.md", UserID: u2, ExpiresAt: now.Add(3 * time.Hour)}); !errors.Is(err, ErrLockHeld) {
			t.Fatal("unreleased expired lock should still block")
		}
		mine := func(ls []Lock) (n int) {
			for _, x := range ls {
				if x.RootID == root {
					n++
				}
			}
			return
		}
		all, _ := st.ListActiveLocks(ctx, now)
		inRoots, _ := st.LocksInRoots(ctx, []int64{root}, now)
		if mine(all) != 1 || len(inRoots) != 1 {
			t.Fatalf("list: %d / %d", mine(all), len(inRoots))
		}
		if none, _ := st.LocksInRoots(ctx, []int64{root + 999999}, now); len(none) != 0 {
			t.Fatal("locks of other roots listed")
		}

		must(st.MoveLock(ctx, root, "s.md", "t.md"))
		if _, ok, _ := st.ActiveLock(ctx, root, "t.md", now); !ok {
			t.Fatal("lock did not follow the move")
		}
		// A folder's move takes the locks below it along, and not those of a folder with a longer name.
		inner, err := st.InsertLock(ctx, Lock{RootID: root, Path: "d/x.md", UserID: u1, ExpiresAt: now.Add(time.Hour)})
		must(err)
		other, err := st.InsertLock(ctx, Lock{RootID: root, Path: "d2/x.md", UserID: u1, ExpiresAt: now.Add(time.Hour)})
		must(err)
		must(st.MoveLock(ctx, root, "d", "e"))
		if _, ok, _ := st.ActiveLock(ctx, root, "e/x.md", now); !ok {
			t.Fatal("lock below a folder did not follow its move")
		}
		if _, ok, _ := st.ActiveLock(ctx, root, "d2/x.md", now); !ok {
			t.Fatal("lock of another folder moved")
		}
		must(st.ReleaseLock(ctx, inner.ID, u1, now))
		must(st.ReleaseLock(ctx, other.ID, u1, now))
		// Due: 5 minutes before the end, once.
		end := now.Add(time.Hour)
		_, warning, _ := st.DueLocks(ctx, end.Add(-4*time.Minute), 5*time.Minute)
		if mine(warning) != 1 {
			t.Fatalf("want one warning, got %d", mine(warning))
		}
		must(st.MarkLockWarned(ctx, l.ID))
		if _, warning, _ := st.DueLocks(ctx, end.Add(-4*time.Minute), 5*time.Minute); mine(warning) != 0 {
			t.Fatal("warned twice")
		}
		must(st.ExtendLock(ctx, l.ID, end.Add(time.Hour)))
		if _, warning, _ := st.DueLocks(ctx, end.Add(-4*time.Minute), 5*time.Minute); mine(warning) != 0 {
			t.Fatal("an extended lock is not due yet")
		}
		expired, _, _ := st.DueLocks(ctx, end.Add(2*time.Hour), time.Minute)
		if mine(expired) != 1 {
			t.Fatalf("want one expired lock, got %d", mine(expired))
		}
		must(st.ReleaseLock(ctx, l.ID, u2, now))
		if _, ok, _ := st.ActiveLock(ctx, root, "t.md", now); ok {
			t.Fatal("released lock still active")
		}
		if _, err := st.InsertLock(ctx, Lock{RootID: root, Path: "t.md", UserID: u2, ExpiresAt: now.Add(time.Hour)}); err != nil {
			t.Fatalf("lock after release: %v", err)
		}
	})

	t.Run("folder choices", func(t *testing.T) {
		must(st.SetFolderChoice(ctx, u1, FolderChoice{RootID: root, Path: "Projects", Enabled: false}, now))
		must(st.SetFolderChoice(ctx, u1, FolderChoice{RootID: root, Path: "Docs", Enabled: true}, now))
		must(st.SetFolderChoice(ctx, u1, FolderChoice{RootID: root, Path: "Projects", Enabled: true}, now))
		cs, _ := st.ListFolderChoices(ctx, u1)
		if len(cs) != 2 || cs[0].Path != "Docs" || cs[1].Path != "Projects" || !cs[1].Enabled {
			t.Fatalf("choices: %+v", cs)
		}
		if cs, _ := st.ListFolderChoices(ctx, u2); len(cs) != 0 {
			t.Fatal("choices leaked to another user")
		}
	})
}

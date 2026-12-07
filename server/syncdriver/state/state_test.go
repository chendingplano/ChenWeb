package state

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func open(t *testing.T) *DB {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestEntriesAndMoveTree(t *testing.T) {
	ctx := context.Background()
	db := open(t)
	for _, p := range []string{"报告", "报告/一.md", "报告/sub/二.md", "报告2/x.md", "other.md"} {
		if err := db.PutEntry(ctx, Entry{Key: Key{"cloud", 0, p}, Fingerprint: "f-" + p, Size: 1}); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.MoveTree(ctx, Key{"cloud", 0, "报告"}, "归档/报告"); err != nil {
		t.Fatal(err)
	}
	list, err := db.Entries(ctx, "cloud", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, e := range list {
		got[e.Path] = e.Fingerprint
	}
	want := map[string]string{"归档/报告": "f-报告", "归档/报告/一.md": "f-报告/一.md", "归档/报告/sub/二.md": "f-报告/sub/二.md", "报告2/x.md": "f-报告2/x.md", "other.md": "f-other.md"}
	if len(got) != len(want) {
		t.Fatalf("entries = %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("entries = %v, want %v", got, want)
		}
	}
	// LIKE wildcards in names are not wildcards.
	_ = db.PutEntry(ctx, Entry{Key: Key{"cloud", 0, "a_b/x"}})
	_ = db.PutEntry(ctx, Entry{Key: Key{"cloud", 0, "aXb/y"}})
	if err := db.DeleteTree(ctx, Key{"cloud", 0, "a_b"}); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := db.Entry(ctx, Key{"cloud", 0, "aXb/y"}); !ok {
		t.Fatal("DeleteTree treated _ as a wildcard")
	}
}

func TestDirtyQueue(t *testing.T) {
	ctx := context.Background()
	db := open(t)
	k := Key{"shared", 7, "Projects/spec.md"}
	_ = db.MarkDirty(ctx, k)
	_ = db.MarkDirty(ctx, k)
	due, _ := db.DirtyDue(ctx, time.Now(), 10)
	if len(due) != 1 {
		t.Fatalf("due = %v", due)
	}
	_ = db.DeferDirty(ctx, k, time.Now().Add(time.Minute), "offline")
	if due, _ := db.DirtyDue(ctx, time.Now(), 10); len(due) != 0 {
		t.Fatal("deferred path is due")
	}
	_ = db.MarkDirty(ctx, k) // keeps the deferral
	total, failing, _ := db.DirtyCount(ctx)
	if total != 1 || failing != 1 {
		t.Fatalf("count = %d %d", total, failing)
	}
	if below, _ := db.DirtyBelow(ctx, "shared", 7, "Projects"); !below {
		t.Fatal("DirtyBelow")
	}
	_ = db.ClearDirtyTree(ctx, Key{"shared", 7, "Projects"})
	if total, _, _ := db.DirtyCount(ctx); total != 0 {
		t.Fatal("ClearDirtyTree")
	}
}

func TestMetaUploadsActivityReopen(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "state.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	_ = db.SetCursor(ctx, 42)
	_ = db.PutUpload(ctx, Upload{Key: Key{"cloud", 0, "big.bin"}, ID: "u1", SHA256: "s", Size: 9})
	_ = db.AddActivity(ctx, "sent", "cloud_files/a.md", "")
	_ = db.AddNotice(ctx, "warn", "x (MID-1)", "cloud_files/résumé.md")
	db.Close()

	db, err = Open(path) // migrations run once
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if c, _ := db.Cursor(ctx); c != 42 {
		t.Fatalf("cursor = %d", c)
	}
	if u, ok, _ := db.Upload(ctx, Key{"cloud", 0, "big.bin"}); !ok || u.ID != "u1" || u.Size != 9 {
		t.Fatalf("upload = %+v %v", u, ok)
	}
	if a, _ := db.Activity(ctx, 0, 10); len(a) != 1 || a[0].Kind != "sent" {
		t.Fatalf("activity = %v", a)
	}
	if n, _ := db.Notices(ctx, 10); len(n) != 1 || n[0].Level != "warn" {
		t.Fatalf("notices = %v", n)
	}
	_ = db.Reset(ctx)
	if c, _ := db.Cursor(ctx); c != 0 {
		t.Fatal("Reset keeps the cursor")
	}
	if n, _ := db.Notices(ctx, 10); len(n) != 1 {
		t.Fatal("Reset must keep notices")
	}
}

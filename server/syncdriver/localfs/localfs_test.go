package localfs

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestFingerprintAndReadOnly(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(p, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	fp, size, mt, err := Fingerprint(p)
	if err != nil || fp != "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824" || size != 5 || mt == 0 {
		t.Fatalf("Fingerprint = %s %d %d %v", fp, size, mt, err)
	}
	if err := SetReadOnly(p, true); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(p)
	if !IsReadOnly(info) {
		t.Fatal("not read-only")
	}
	if err := SetReadOnly(p, false); err != nil {
		t.Fatal(err)
	}
	info, _ = os.Stat(p)
	if IsReadOnly(info) {
		t.Fatal("still read-only")
	}
}

func TestTrashFallback(t *testing.T) {
	dir := t.TempDir()
	fallback := filepath.Join(dir, "trash")
	for i := 0; i < 2; i++ {
		p := filepath.Join(dir, "x.md")
		_ = os.WriteFile(p, []byte{byte(i)}, 0o644)
		dest, err := moveToFolder(p, fallback)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(dest); err != nil {
			t.Fatalf("not in trash: %v", err)
		}
	}
	entries, _ := os.ReadDir(fallback)
	if len(entries) != 2 {
		t.Fatalf("trash holds %d files, want 2 (no overwrite)", len(entries))
	}
}

func TestLinuxTrashInfo(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("freedesktop trash is Linux only")
	}
	data := t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	p := filepath.Join(data, "doc one.md")
	_ = os.WriteFile(p, []byte("x"), 0o644)
	dest, err := Trash(p, filepath.Join(data, "fallback"))
	if err != nil || filepath.Dir(dest) != filepath.Join(data, "Trash", "files") {
		t.Fatalf("Trash = %s %v", dest, err)
	}
	info, err := os.ReadFile(filepath.Join(data, "Trash", "info", "doc one.md.trashinfo"))
	if err != nil || len(info) == 0 {
		t.Fatalf("trashinfo: %v", err)
	}
}

func TestWatcherReportsNewFolderContents(t *testing.T) {
	root := t.TempDir()
	w, err := Watch(root)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	// A folder moved in with a file already inside.
	src := filepath.Join(t.TempDir(), "notes")
	_ = os.MkdirAll(filepath.Join(src, "sub"), 0o755)
	_ = os.WriteFile(filepath.Join(src, "sub", "plan.md"), []byte("x"), 0o644)
	if err := os.Rename(src, filepath.Join(root, "notes")); err != nil {
		t.Skipf("cannot move across temp folders here: %v", err)
	}
	want := map[string]bool{"notes": false, "notes/sub/plan.md": false}
	deadline := time.After(5 * time.Second)
	for {
		select {
		case p := <-w.Paths:
			if _, ok := want[p]; ok {
				want[p] = true
			}
		case <-deadline:
			t.Fatalf("paths seen: %v", want)
		}
		if want["notes"] && want["notes/sub/plan.md"] {
			break
		}
	}
	// A file written in the new folder afterwards is seen too.
	_ = os.WriteFile(filepath.Join(root, "notes", "sub", "later.md"), []byte("y"), 0o644)
	deadline = time.After(5 * time.Second)
	for {
		select {
		case p := <-w.Paths:
			if p == "notes/sub/later.md" {
				return
			}
		case <-deadline:
			t.Fatal("write in a new folder not seen")
		}
	}
}

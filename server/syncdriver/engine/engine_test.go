package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chendingplano/deepdoc/server/syncdriver/client"
	"github.com/chendingplano/deepdoc/server/syncdriver/localfs"
	"github.com/chendingplano/deepdoc/server/syncdriver/state"
)

type testLog struct {
	mu    sync.Mutex
	lines []string
}

func (l *testLog) add(level, msg string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, level+" "+msg+" "+fmt.Sprint(args...))
}
func (l *testLog) Debug(m string, a ...any) { l.add("DEBUG", m, a...) }
func (l *testLog) Info(m string, a ...any)  { l.add("INFO", m, a...) }
func (l *testLog) Warn(m string, a ...any)  { l.add("WARN", m, a...) }
func (l *testLog) Error(m string, a ...any) { l.add("ERROR", m, a...) }

type rig struct {
	t      *testing.T
	ctx    context.Context
	srv    *fakeServer
	db     *state.DB
	e      *Engine
	folder string
	trash  string
	clock  time.Time
	tick   int
}

const cloud = client.SpaceCloud

func newRig(t *testing.T, srv *fakeServer) *rig {
	t.Helper()
	dir := t.TempDir()
	db, err := state.Open(filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	r := &rig{t: t, ctx: context.Background(), srv: srv, db: db, folder: filepath.Join(dir, "SemOS"), trash: filepath.Join(dir, "trash"),
		clock: time.Now().Add(time.Minute)}
	n := 0
	r.e = New(Options{API: srv, DB: db, Folder: r.folder, DeviceName: "MacBook Pro", TrashDir: r.trash, Log: &testLog{},
		Now: func() time.Time { return r.clock },
		Trash: func(p, d string) (string, error) {
			n++
			if err := os.MkdirAll(d, 0o700); err != nil {
				return "", err
			}
			dest := filepath.Join(d, fmt.Sprintf("%d-%s", n, filepath.Base(p)))
			return dest, os.Rename(p, dest)
		}})
	if err := r.e.Prepare(r.ctx); err != nil {
		t.Fatal(err)
	}
	return r
}

func (r *rig) path(rel string) string { return filepath.Join(r.folder, filepath.FromSlash(rel)) }

// write saves a file with a modified time well in the past (so it is stable) and unique.
func (r *rig) write(rel, content string) {
	r.t.Helper()
	p := r.path(rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
	r.tick++
	at := r.clock.Add(-time.Minute).Add(time.Duration(r.tick) * time.Millisecond)
	if err := os.Chtimes(p, at, at); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) read(rel string) string {
	r.t.Helper()
	b, err := os.ReadFile(r.path(rel))
	if err != nil {
		r.t.Fatalf("read %s: %v", rel, err)
	}
	return string(b)
}

func (r *rig) exists(rel string) bool {
	_, err := os.Lstat(r.path(rel))
	return err == nil
}

func (r *rig) sync() {
	r.t.Helper()
	if err := r.e.SyncOnce(r.ctx); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) note(rels ...string) {
	for _, rel := range rels {
		r.e.NoteLocal(r.ctx, rel)
	}
}

// process lets time pass and reconciles everything due.
func (r *rig) process() error {
	r.clock = r.clock.Add(5 * time.Second)
	return r.e.ProcessDirty(r.ctx, true)
}

func (r *rig) mustProcess() {
	r.t.Helper()
	for i := 0; i < 3; i++ {
		if err := r.process(); err != nil {
			r.t.Fatal(err)
		}
	}
}

func (r *rig) notices() string {
	r.t.Helper()
	list, err := r.db.Notices(r.ctx, 100)
	if err != nil {
		r.t.Fatal(err)
	}
	var b strings.Builder
	for _, n := range list {
		b.WriteString(n.Text + " " + n.Path + "\n")
	}
	return b.String()
}

func (r *rig) readOnly(rel string) bool {
	r.t.Helper()
	fi, err := os.Stat(r.path(rel))
	if err != nil {
		r.t.Fatal(err)
	}
	return localfs.IsReadOnly(fi)
}

func projectsServer() *fakeServer {
	srv := newFakeServer()
	srv.put(cloud, 0, "notes/a.md", "alpha")
	srv.put(cloud, 0, "notes/x.md", "xray")
	srv.put(cloud, 0, "b.txt", "base")
	srv.shared = []client.SharedFolder{{RootID: 7, RootName: "Team", Path: "Projects", Name: "Projects", Level: "edit", Sync: true}}
	srv.put(client.SpaceShared, 7, "Projects/spec.md", "spec")
	return srv
}

func TestFirstSyncFetchesEverythingAndSecondReadsNothing(t *testing.T) {
	r := newRig(t, projectsServer())
	r.sync()
	if got := r.read("cloud_files/notes/a.md"); got != "alpha" {
		t.Fatalf("a.md = %q", got)
	}
	if got := r.read("shared_files/Projects/spec.md"); got != "spec" {
		t.Fatalf("spec.md = %q", got)
	}
	if c, _ := r.db.Cursor(r.ctx); c == 0 {
		t.Fatal("cursor not set")
	}
	downloads, stats := r.srv.count("download"), r.srv.count("stat")
	r.sync()
	if r.srv.count("download") != downloads || r.srv.count("begin") != 0 || r.srv.count("stat") != stats {
		t.Fatalf("an unchanged tree caused work: downloads %d→%d, stats %d→%d, uploads %d", downloads, r.srv.count("download"), stats, r.srv.count("stat"), r.srv.count("begin"))
	}
}

func TestLocalEditIsSentAndServerEditIsFetched(t *testing.T) {
	r := newRig(t, projectsServer())
	r.sync()
	r.write("cloud_files/b.txt", "mine v2")
	r.note("cloud_files/b.txt")
	r.mustProcess()
	if got, _ := r.srv.get(cloud, 0, "b.txt"); got != "mine v2" {
		t.Fatalf("server b.txt = %q", got)
	}
	r.srv.put(cloud, 0, "b.txt", "server v3")
	if err := r.e.PullChanges(r.ctx); err != nil {
		t.Fatal(err)
	}
	if got := r.read("cloud_files/b.txt"); got != "server v3" {
		t.Fatalf("local b.txt = %q", got)
	}
}

func conflictCopy(t *testing.T, dir, prefix string) string {
	t.Helper()
	list, _ := os.ReadDir(dir)
	for _, d := range list {
		if strings.HasPrefix(d.Name(), prefix+"-conflict-macbook-pro-") {
			return d.Name()
		}
	}
	t.Fatalf("no conflict copy of %s in %v", prefix, list)
	return ""
}

func TestBothChangedKeepsBothVersions(t *testing.T) {
	r := newRig(t, projectsServer())
	r.sync()
	r.srv.put(cloud, 0, "b.txt", "theirs")
	r.write("cloud_files/b.txt", "mine")
	r.note("cloud_files/b.txt")
	r.mustProcess()
	if got := r.read("cloud_files/b.txt"); got != "theirs" {
		t.Fatalf("b.txt = %q, want the server's version", got)
	}
	name := conflictCopy(t, r.path("cloud_files"), "b")
	if got := r.read("cloud_files/" + name); got != "mine" {
		t.Fatalf("conflict copy = %q", got)
	}
	if got, ok := r.srv.get(cloud, 0, name); !ok || got != "mine" {
		t.Fatalf("conflict copy not sent: %q %v", got, ok)
	}
	if !strings.Contains(r.notices(), `"code":"conflict"`) {
		t.Fatalf("no conflict notice: %s", r.notices())
	}
}

func TestLockedUploadBecomesConflictCopy(t *testing.T) {
	r := newRig(t, projectsServer())
	r.sync()
	r.write("shared_files/Projects/spec.md", "my edit")
	r.srv.otherLock(client.SpaceShared, 7, "Projects/spec.md")
	r.note("shared_files/Projects/spec.md")
	r.mustProcess()
	if got := r.read("shared_files/Projects/spec.md"); got != "spec" {
		t.Fatalf("spec.md = %q, want the server's version back", got)
	}
	name := conflictCopy(t, r.path("shared_files/Projects"), "spec")
	if got := r.read("shared_files/Projects/" + name); got != "my edit" {
		t.Fatalf("conflict copy = %q", got)
	}
}

func TestOthersLockMakesFileReadOnlyUntilItEnds(t *testing.T) {
	r := newRig(t, projectsServer())
	r.sync()
	r.srv.otherLock(client.SpaceShared, 7, "Projects/spec.md")
	if err := r.e.refreshLocks(r.ctx); err != nil {
		t.Fatal(err)
	}
	if !r.readOnly("shared_files/Projects/spec.md") {
		t.Fatal("locked file is writable")
	}
	r.srv.dropLocks()
	if err := r.e.refreshLocks(r.ctx); err != nil {
		t.Fatal(err)
	}
	if r.readOnly("shared_files/Projects/spec.md") {
		t.Fatal("file stayed read-only after the lock ended")
	}
}

func TestRenamesAreSentAsMoves(t *testing.T) {
	r := newRig(t, projectsServer())
	r.sync()
	if err := os.Rename(r.path("cloud_files/b.txt"), r.path("cloud_files/c.txt")); err != nil {
		t.Fatal(err)
	}
	r.note("cloud_files/b.txt", "cloud_files/c.txt")
	r.mustProcess()
	if err := os.Rename(r.path("cloud_files/notes"), r.path("cloud_files/notes-2026")); err != nil {
		t.Fatal(err)
	}
	r.note("cloud_files/notes", "cloud_files/notes-2026", "cloud_files/notes-2026/a.md", "cloud_files/notes-2026/x.md")
	r.mustProcess()
	if n := r.srv.count("move"); n != 2 {
		t.Fatalf("moves = %d, want 2", n)
	}
	if n := r.srv.count("begin"); n != 0 {
		t.Fatalf("uploads = %d, want none", n)
	}
	if got, _ := r.srv.get(cloud, 0, "notes-2026/a.md"); got != "alpha" {
		t.Fatalf("moved a.md = %q", got)
	}
	if _, ok := r.srv.get(cloud, 0, "b.txt"); ok {
		t.Fatal("b.txt still on the server")
	}
}

func TestDeletesBothWays(t *testing.T) {
	r := newRig(t, projectsServer())
	r.sync()
	if err := os.Remove(r.path("cloud_files/b.txt")); err != nil {
		t.Fatal(err)
	}
	r.note("cloud_files/b.txt")
	r.mustProcess()
	if _, ok := r.srv.get(cloud, 0, "b.txt"); ok {
		t.Fatal("local delete not sent")
	}
	r.srv.remove(cloud, 0, "notes/a.md")
	if err := r.e.PullChanges(r.ctx); err != nil {
		t.Fatal(err)
	}
	if r.exists("cloud_files/notes/a.md") {
		t.Fatal("server delete not applied")
	}
	if list, _ := os.ReadDir(r.trash); len(list) != 1 || !strings.HasSuffix(list[0].Name(), "a.md") {
		t.Fatalf("trash = %v", list)
	}
}

func TestDeletedHereButChangedThereComesBack(t *testing.T) {
	r := newRig(t, projectsServer())
	r.sync()
	r.srv.put(cloud, 0, "b.txt", "newer")
	if err := os.Remove(r.path("cloud_files/b.txt")); err != nil {
		t.Fatal(err)
	}
	r.note("cloud_files/b.txt")
	r.mustProcess()
	if got := r.read("cloud_files/b.txt"); got != "newer" {
		t.Fatalf("b.txt = %q", got)
	}
}

func TestNameNotAllowedStaysLocalWithNotice(t *testing.T) {
	r := newRig(t, projectsServer())
	r.sync()
	r.write("cloud_files/résumé.md", "cv")
	r.write("cloud_files/~$report.docx", "lock")
	r.note("cloud_files/résumé.md", "cloud_files/~$report.docx")
	r.mustProcess()
	if r.srv.count("begin") != 0 {
		t.Fatal("a refused or ignored name was sent")
	}
	if !strings.Contains(r.notices(), `"code":"refused"`) {
		t.Fatalf("no refusal notice: %s", r.notices())
	}
}

func TestFileIsSentOnlyWhenStable(t *testing.T) {
	r := newRig(t, projectsServer())
	r.sync()
	p := r.path("cloud_files/big.bin")
	if err := os.WriteFile(p, []byte("still copying"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, r.clock, r.clock); err != nil {
		t.Fatal(err)
	}
	r.note("cloud_files/big.bin")
	r.clock = r.clock.Add(1500 * time.Millisecond)
	if err := r.e.ProcessDirty(r.ctx, true); err != nil {
		t.Fatal(err)
	}
	if r.srv.count("begin") != 0 {
		t.Fatal("sent before stable_seconds passed")
	}
	r.mustProcess()
	if _, ok := r.srv.get(cloud, 0, "big.bin"); !ok {
		t.Fatal("not sent once stable")
	}
}

func TestOfflineQueuesAndPauseHolds(t *testing.T) {
	r := newRig(t, projectsServer())
	r.sync()
	r.srv.offline = true
	r.write("cloud_files/b.txt", "offline edit")
	r.note("cloud_files/b.txt")
	if err := r.process(); !isNetwork(err) {
		t.Fatalf("want a network error, got %v", err)
	}
	r.srv.offline = false
	r.e.Pause()
	if err := r.process(); err != nil {
		t.Fatal(err)
	}
	if got, _ := r.srv.get(cloud, 0, "b.txt"); got != "base" {
		t.Fatal("sent while paused")
	}
	r.e.Resume()
	r.mustProcess()
	if got, _ := r.srv.get(cloud, 0, "b.txt"); got != "offline edit" {
		t.Fatalf("server b.txt = %q after reconnecting", got)
	}
}

func TestCursorTooOldComparesEverything(t *testing.T) {
	r := newRig(t, projectsServer())
	r.sync()
	r.srv.put(cloud, 0, "b.txt", "while away")
	r.srv.gone410 = true
	if err := r.e.PullChanges(r.ctx); err != nil {
		t.Fatal(err)
	}
	if got := r.read("cloud_files/b.txt"); got != "while away" {
		t.Fatalf("b.txt = %q", got)
	}
}

func TestSymlinkIsNotFollowed(t *testing.T) {
	r := newRig(t, projectsServer())
	r.sync()
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, r.path("cloud_files/link.txt")); err != nil {
		t.Skip("no symbolic links here")
	}
	r.sync()
	if _, ok := r.srv.get(cloud, 0, "link.txt"); ok {
		t.Fatal("link was sent")
	}
	if !strings.Contains(r.notices(), `"code":"special_file"`) {
		t.Fatalf("no notice for the link: %s", r.notices())
	}
}

func TestViewOnlyFolderIsReadOnlyOnDisk(t *testing.T) {
	srv := projectsServer()
	srv.shared[0].ReadOnly, srv.shared[0].Level = true, "view"
	r := newRig(t, srv)
	r.sync()
	if !r.readOnly("shared_files/Projects/spec.md") {
		t.Fatal("view-only file is writable")
	}
}

func TestFolderTurnedOffSendsPendingThenLeaves(t *testing.T) {
	r := newRig(t, projectsServer())
	r.sync()
	r.write("shared_files/Projects/new.md", "unsent")
	r.srv.shared[0].Sync = false
	if err := r.e.syncRootsChange(r.ctx); err != nil {
		t.Fatal(err)
	}
	if got, _ := r.srv.get(client.SpaceShared, 7, "Projects/new.md"); got != "unsent" {
		t.Fatalf("pending change not sent first: %q", got)
	}
	if r.exists("shared_files/Projects") {
		t.Fatal("local copy still there")
	}
	if _, ok := r.srv.get(client.SpaceShared, 7, "Projects/spec.md"); !ok {
		t.Fatal("files must stay on the server")
	}
}

func TestLostShareKeepsUnsentWorkInRecovered(t *testing.T) {
	r := newRig(t, projectsServer())
	r.sync()
	r.write("shared_files/Projects/spec.md", "my unsent edit")
	r.srv.shared = nil
	if err := r.e.syncRootsChange(r.ctx); err != nil {
		t.Fatal(err)
	}
	if got := r.read("cloud_files/Recovered/Projects/spec.md"); got != "my unsent edit" {
		t.Fatalf("recovered = %q", got)
	}
	if r.exists("shared_files/Projects") {
		t.Fatal("shared copy still there")
	}
	if !strings.Contains(r.notices(), `"code":"recovered"`) {
		t.Fatalf("no recovered notice: %s", r.notices())
	}
	r.sync()
	if got, _ := r.srv.get(cloud, 0, "Recovered/Projects/spec.md"); got != "my unsent edit" {
		t.Fatalf("recovered file not sent to Cloud Files: %q", got)
	}
}

func TestFolderTurnedOnIsFetched(t *testing.T) {
	srv := projectsServer()
	srv.shared[0].Sync = false
	r := newRig(t, srv)
	r.sync()
	if r.exists("shared_files/Projects") {
		t.Fatal("folder synced while off")
	}
	srv.shared[0].Sync = true
	if err := r.e.syncRootsChange(r.ctx); err != nil {
		t.Fatal(err)
	}
	r.sync()
	if got := r.read("shared_files/Projects/spec.md"); got != "spec" {
		t.Fatalf("spec.md = %q", got)
	}
}

func TestConflictName(t *testing.T) {
	at := time.Date(2026, 12, 7, 9, 30, 0, 0, time.UTC)
	if got := conflictName("plan.md", "MacBook Pro (2)", at, 80); got != "plan-conflict-macbook-pro-2-20261207-0930.md" {
		t.Fatalf("got %q", got)
	}
	if got := conflictName("Makefile", "", at, 80); got != "Makefile-conflict-device-20261207-0930" {
		t.Fatalf("got %q", got)
	}
	long := strings.Repeat("a", 90) + ".md"
	if got := conflictName(long, "mac", at, 80); len([]rune(got)) != 80 || !strings.HasSuffix(got, "-conflict-mac-20261207-0930.md") {
		t.Fatalf("got %q (%d)", got, len([]rune(got)))
	}
}

func TestDownloadsResumeAndCorruptOnesAreDiscarded(t *testing.T) {
	r := newRig(t, projectsServer())
	r.sync()
	r.srv.put(cloud, 0, "b.txt", "0123456789")
	// A crash left the first four bytes in the partial file.
	if err := os.WriteFile(partName(r.path("cloud_files/b.txt")), []byte("0123"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.srv.corrupt = 1
	if err := r.e.PullChanges(r.ctx); err != nil {
		t.Fatal(err)
	}
	if got := r.read("cloud_files/b.txt"); got != "base" {
		t.Fatalf("a corrupt download replaced the file: %q", got)
	}
	r.clock = r.clock.Add(time.Minute)
	r.mustProcess()
	if got := r.read("cloud_files/b.txt"); got != "0123456789" {
		t.Fatalf("b.txt = %q", got)
	}
	if r.exists("cloud_files/.b.txt.semos-part") {
		t.Fatal("partial file left behind")
	}
	if offs := r.srv.offsets; offs[len(offs)-2] != 4 {
		t.Fatalf("download offsets %v: the first attempt should continue at 4", offs)
	}
}

func TestUploadResumesFromServerOffset(t *testing.T) {
	r := newRig(t, projectsServer())
	r.sync()
	content := "a fairly long new file body"
	r.write("cloud_files/new.txt", content)
	// An earlier run sent the first ten bytes, then stopped.
	up, _ := r.srv.BeginUpload(r.ctx, client.Loc{Space: cloud, Path: "new.txt"}, "", int64(len(content)), sum([]byte(content)))
	if _, err := r.srv.AppendUpload(r.ctx, up.ID, 0, strings.NewReader(content[:10]), 10); err != nil {
		t.Fatal(err)
	}
	k := state.Key{Space: cloud, Path: "new.txt"}
	if err := r.db.PutUpload(r.ctx, state.Upload{Key: k, ID: up.ID, SHA256: sum([]byte(content)), Size: int64(len(content))}); err != nil {
		t.Fatal(err)
	}
	r.note("cloud_files/new.txt")
	r.mustProcess()
	if got, _ := r.srv.get(cloud, 0, "new.txt"); got != content {
		t.Fatalf("server new.txt = %q", got)
	}
	if r.srv.count("offset") != 1 || r.srv.count("begin") != 1 || r.srv.count("append") != 2 {
		t.Fatalf("offset %d, begin %d, append %d: want 1, 1 (the earlier run's), 2", r.srv.count("offset"), r.srv.count("begin"), r.srv.count("append"))
	}
}

func TestMissingFolderWithRecordsDeletesNothing(t *testing.T) {
	r := newRig(t, projectsServer())
	r.sync()
	if err := os.RemoveAll(r.path("cloud_files")); err != nil {
		t.Fatal(err)
	}
	// A restart (Prepare) followed by a full comparison must not send deletions.
	if err := r.e.Prepare(r.ctx); err != nil {
		t.Fatal(err)
	}
	r.sync()
	if r.srv.count("delete") != 0 {
		t.Fatal("deletions were sent for a missing folder")
	}
	if _, ok := r.srv.get(cloud, 0, "b.txt"); !ok {
		t.Fatal("b.txt gone from the server")
	}
	if !strings.Contains(r.notices(), `"code":"folder_missing"`) {
		t.Fatalf("no notice: %s", r.notices())
	}
}

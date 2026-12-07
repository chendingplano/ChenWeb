package cloudfiles

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	appconfig "github.com/chendingplano/deepdoc/server/cmd/config"
	"github.com/chendingplano/shared/go/api/loggerutil"
	"github.com/labstack/echo/v4"
)

// syncFixture is the file fixture with the sync service switched on.
type syncFixture struct {
	*fixture
	sync *memSyncStore
}

func newSyncFixture(t *testing.T) *syncFixture {
	t.Helper()
	f := newFixture(t)
	sf := &syncFixture{fixture: f, sync: newMemSyncStore(func() time.Time { return f.clock })}
	base := f.s.Settings
	f.s.Settings = func() Settings {
		s := base()
		s.Files.Ignore = appconfig.DefaultSyncIgnore
		s.Files.HistoryDays = 90
		return s
	}
	f.s.SyncData = sf.sync
	f.s.Hub = &SyncHub{}
	return sf
}

func wantSyncCode(t *testing.T, err *apiError, code string) {
	t.Helper()
	if err == nil || err.Code != code {
		t.Fatalf("got %v, want code %s", err, code)
	}
	if !strings.Contains(err.Msg, "(MID-20261206-") {
		t.Fatalf("message %q has no message ID", err.Msg)
	}
}

func (f *syncFixture) changes(t *testing.T, c Caller, cursor int64) *ChangesResult {
	t.Helper()
	r, err := f.s.SyncChanges(context.Background(), c, cursor, 100)
	ok(t, err)
	return r
}

func kinds(r *ChangesResult) string {
	out := []string{}
	for _, c := range r.Changes {
		s := c.Kind + ":" + c.Path
		if c.OldPath != "" {
			s += "<" + c.OldPath
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

func (f *syncFixture) upload(t *testing.T, c Caller, dir, name, body string) {
	t.Helper()
	_, err := f.s.Upload(context.Background(), c, cloudLoc(dir), name, strings.NewReader(body), true)
	ok(t, err)
}

func TestRecorderFollowsExplorerWrites(t *testing.T) {
	f := newSyncFixture(t)
	ctx := context.Background()
	_, err := f.s.MakeFolder(ctx, alice, cloudLoc(""), "notes")
	ok(t, err)
	f.upload(t, alice, "notes", "plan.md", "one")
	f.upload(t, alice, "notes", "plan.md", "two")
	_, err = f.s.Rename(ctx, alice, cloudLoc("notes/plan.md"), "plan2.md")
	ok(t, err)
	if got := kinds(f.changes(t, alice, 0)); got != "put:notes put:notes/plan.md put:notes/plan.md move:notes/plan2.md<notes/plan.md" {
		t.Fatalf("changes = %s", got)
	}
	cursor := f.changes(t, alice, 0).Cursor
	ok(t, f.s.Delete(ctx, alice, cloudLoc("notes/plan2.md")))
	if got := kinds(f.changes(t, alice, cursor)); got != "delete:notes/plan2.md" {
		t.Fatalf("after delete: %s", got)
	}
	cursor = f.changes(t, alice, cursor).Cursor
	items, _ := f.s.Trash(ctx, alice)
	_, err = f.s.Restore(ctx, alice, items[0].ID)
	ok(t, err)
	if got := kinds(f.changes(t, alice, cursor)); got != "put:notes/plan2.md" {
		t.Fatalf("after restore: %s", got)
	}
	// Nothing new: the cursor stays and the page is empty.
	cursor = f.changes(t, alice, cursor).Cursor
	if r := f.changes(t, alice, cursor); len(r.Changes) != 0 || r.Cursor != cursor {
		t.Fatalf("idle page = %+v", r)
	}
	hist, _ := f.sync.UserEvents(ctx, alice.UserID, 0, 50)
	// The last write was a restore from the trash.
	if len(hist) < 5 || hist[0].Kind != EventRestore || hist[1].Kind != EventDelete || hist[0].Source != SourceExplorer {
		t.Fatalf("history = %+v", hist)
	}
}

func TestRecordPutIsIdempotent(t *testing.T) {
	f := newSyncFixture(t)
	ctx := context.Background()
	disk := f.cloud(alice, "a.md")
	f.write(t, disk, "x")
	for i := 0; i < 3; i++ {
		f.s.recordPut(ctx, f.userRoot, alice.UserID+"/a.md", false, disk, "", SourceWatcher)
	}
	if got := kinds(f.changes(t, alice, 0)); got != "put:a.md" {
		t.Fatalf("changes = %s", got)
	}
	f.write(t, disk, "y")
	f.s.recordPut(ctx, f.userRoot, alice.UserID+"/a.md", false, disk, "", SourceWatcher)
	if got := kinds(f.changes(t, alice, 0)); got != "put:a.md put:a.md" {
		t.Fatalf("a real change must be recorded: %s", got)
	}
}

func TestSyncIsOffWithoutAStore(t *testing.T) {
	f := newFixture(t)
	f.write(t, f.cloud(alice, "a.md"), "x")
	f.s.recordPut(context.Background(), f.userRoot, alice.UserID+"/a.md", false, f.cloud(alice, "a.md"), "", SourceWatcher) // must not panic
	_, err := f.s.SyncChanges(context.Background(), alice, 0, 10)
	wantSyncCode(t, err, "sync_off")
}

func TestChangesFollowGrantsAtReadTime(t *testing.T) {
	f := newSyncFixture(t)
	ctx := context.Background()
	f.write(t, f.cloud(alice, "mine.md"), "x")
	f.s.recordPut(ctx, f.userRoot, alice.UserID+"/mine.md", false, f.cloud(alice, "mine.md"), "", SourceWatcher)
	f.write(t, f.shared("Docs/a.md"), "a")
	f.write(t, f.shared("Docs/sub/b.md"), "b")
	f.write(t, f.shared("Secret/c.md"), "c")
	for _, p := range []string{"Docs/a.md", "Docs/sub/b.md", "Secret/c.md"} {
		f.s.recordPut(ctx, f.sharedRoot, p, false, f.shared(p), "", SourceWatcher)
	}
	if got := kinds(f.changes(t, bob, 0)); got != "" {
		t.Fatalf("bob has no grant yet but sees %q", got)
	}
	f.grant(t, "Docs", "role", "engineer", "view", false)
	// A folder grant without subfolders covers the folder and the files directly in it.
	if got := kinds(f.changes(t, bob, 0)); got != "put:Docs/a.md" {
		t.Fatalf("bob sees %q", got)
	}
	if got := kinds(f.changes(t, alice, 0)); got != "put:mine.md" {
		t.Fatalf("alice sees %q (she has no grant, and bob's files are not hers)", got)
	}
	r := f.changes(t, bob, 0)
	if r.Changes[0].Space != "shared" || r.Changes[0].Root != f.sharedRoot.ID {
		t.Fatalf("shared change should name its root: %+v", r.Changes[0])
	}
}

func TestMovesAcrossVisibilityBecomePutAndDelete(t *testing.T) {
	f := newSyncFixture(t)
	f.grant(t, "Docs", "user", bob.UserID, "view", true)
	v, err := f.s.syncViewFor(context.Background(), bob)
	ok(t, err)
	both, okBoth := v.view(Change{ID: 1, RootID: f.sharedRoot.ID, Kind: ChangeMove, Path: "Docs/b.md", OldPath: "Docs/a.md", Fingerprint: "f"})
	if !okBoth || both.Kind != ChangeMove || both.OldPath != "Docs/a.md" {
		t.Fatalf("move inside view: %+v", both)
	}
	into, ok1 := v.view(Change{ID: 2, RootID: f.sharedRoot.ID, Kind: ChangeMove, Path: "Docs/b.md", OldPath: "Secret/a.md", Fingerprint: "f", Size: 3})
	if !ok1 || into.Kind != ChangePut || into.Path != "Docs/b.md" || into.Fingerprint != "f" {
		t.Fatalf("move into view should be a put: %+v", into)
	}
	out, ok2 := v.view(Change{ID: 3, RootID: f.sharedRoot.ID, Kind: ChangeMove, Path: "Secret/b.md", OldPath: "Docs/a.md", Fingerprint: "f"})
	if !ok2 || out.Kind != ChangeDelete || out.Path != "Docs/a.md" || out.Fingerprint != "" {
		t.Fatalf("move out of view should be a delete: %+v", out)
	}
	if _, ok3 := v.view(Change{ID: 4, RootID: f.sharedRoot.ID, Kind: ChangeMove, Path: "Secret/b.md", OldPath: "Secret/a.md"}); ok3 {
		t.Fatal("a move outside the view must be hidden")
	}
}

func TestOldCursorGetsGone(t *testing.T) {
	f := newSyncFixture(t)
	ctx := context.Background()
	for _, n := range []string{"a.md", "b.md", "c.md"} {
		f.write(t, f.cloud(alice, n), n)
		f.s.recordPut(ctx, f.userRoot, alice.UserID+"/"+n, false, f.cloud(alice, n), "", SourceWatcher)
	}
	first := f.changes(t, alice, 0).Changes[0].ID
	f.clock = f.clock.AddDate(0, 0, 1)
	f.write(t, f.cloud(alice, "d.md"), "d")
	f.s.recordPut(ctx, f.userRoot, alice.UserID+"/d.md", false, f.cloud(alice, "d.md"), "", SourceWatcher)
	// Prune everything older than the last day: the first three changes go.
	n, _ := f.sync.PruneChanges(ctx, f.clock.Add(-time.Hour))
	if n != 3 {
		t.Fatalf("pruned %d", n)
	}
	_, err := f.s.SyncChanges(ctx, alice, 0, 10)
	wantSyncCode(t, err, "resync")
	if err.Status != 410 {
		t.Fatalf("status = %d", err.Status)
	}
	_, err = f.s.SyncChanges(ctx, alice, first, 10)
	wantSyncCode(t, err, "resync")
	_, err = f.s.SyncChanges(ctx, alice, 999, 10)
	wantSyncCode(t, err, "resync")                     // ahead of the server: its database was reset
	r, err := f.s.SyncChanges(ctx, alice, first+2, 10) // continuing right after the oldest kept change
	ok(t, err)
	if got := kinds(r); got != "put:d.md" {
		t.Fatalf("after pruning: %s", got)
	}
}

func TestChangesPaging(t *testing.T) {
	f := newSyncFixture(t)
	ctx := context.Background()
	for _, n := range []string{"a.md", "b.md", "c.md", "d.md", "e.md"} {
		f.write(t, f.cloud(alice, n), n)
		f.s.recordPut(ctx, f.userRoot, alice.UserID+"/"+n, false, f.cloud(alice, n), "", SourceWatcher)
	}
	var seen []string
	cursor := int64(0)
	for i := 0; i < 5; i++ {
		r, err := f.s.SyncChanges(ctx, alice, cursor, 2)
		ok(t, err)
		for _, c := range r.Changes {
			seen = append(seen, c.Path)
		}
		cursor = r.Cursor
		if !r.More {
			break
		}
	}
	if strings.Join(seen, ",") != "a.md,b.md,c.md,d.md,e.md" {
		t.Fatalf("paged through %v", seen)
	}
}

func TestNamesThatBreakTheRulesAreNotOffered(t *testing.T) {
	f := newSyncFixture(t)
	ctx := context.Background()
	bad := f.cloud(alice, "résumé.md")
	f.write(t, bad, "cv")
	f.s.recordPut(ctx, f.userRoot, alice.UserID+"/résumé.md", false, bad, "", SourceWatcher)
	if got := kinds(f.changes(t, alice, 0)); got != "" {
		t.Fatalf("a bad name was announced: %s", got)
	}
	rec, found, _ := f.sync.GetFile(ctx, f.userRoot.ID, alice.UserID+"/résumé.md")
	if !found || !strings.Contains(rec.NotAllowedReason, "not allowed") {
		t.Fatalf("index should mark it: %+v %v", rec, found)
	}
	tree, err := f.s.SyncTree(ctx, alice, cloudLoc(""), "", 100)
	ok(t, err)
	if len(tree.Entries) != 0 {
		t.Fatalf("tree lists a bad name: %+v", tree.Entries)
	}
	ev, _ := f.sync.UserEvents(ctx, "", 0, 10)
	if len(ev) != 1 || ev[0].Kind != EventRefused || !strings.HasPrefix(ev[0].Reason, "Not synced: name not allowed") {
		t.Fatalf("history = %+v", ev)
	}
	// Renamed to an allowed name it is offered, as new.
	_, rerr := f.s.Rename(ctx, alice, cloudLoc("résumé.md"), "resume.md")
	ok(t, rerr)
	if got := kinds(f.changes(t, alice, 0)); got != "put:resume.md" {
		t.Fatalf("after rename: %s", got)
	}
	if _, found, _ := f.sync.GetFile(ctx, f.userRoot.ID, alice.UserID+"/résumé.md"); found {
		t.Fatal("the old mark remains")
	}
	// A too-long name is refused the same way.
	long := strings.Repeat("x", 81) + ".md"
	f.write(t, f.cloud(alice, long), "x")
	f.s.recordPut(ctx, f.userRoot, alice.UserID+"/"+long, false, f.cloud(alice, long), "", SourceWatcher)
	if rec, _, _ := f.sync.GetFile(ctx, f.userRoot.ID, alice.UserID+"/"+long); !strings.Contains(rec.NotAllowedReason, "at most 80") {
		t.Fatalf("long name: %+v", rec)
	}
}

func TestIgnoredAndUnsyncedRootsRecordNothing(t *testing.T) {
	f := newSyncFixture(t)
	ctx := context.Background()
	for _, n := range []string{"~$report.docx", "scratch.tmp", ".hidden", ".DS_Store"} {
		f.write(t, f.cloud(alice, n), "x")
		f.s.recordPut(ctx, f.userRoot, alice.UserID+"/"+n, false, f.cloud(alice, n), "", SourceWatcher)
	}
	f.write(t, f.cloud(alice, ".git/config"), "x")
	f.s.recordTree(ctx, f.userRoot, alice.UserID, f.cloud(alice, ""), "", SourceWatcher)
	if got := kinds(f.changes(t, alice, 0)); got != "" {
		t.Fatalf("ignored names were recorded: %s", got)
	}
	ws := Root{ID: 99, Kind: "workspace", Folder: f.sharedDir}
	f.write(t, f.shared("w.md"), "x")
	f.s.recordPut(ctx, ws, "w.md", false, f.shared("w.md"), "", SourceWatcher)
	if all, _ := f.sync.ListFiles(ctx, 99, "", "", 10); len(all) != 0 {
		t.Fatal("a workspace root must not be synced")
	}
}

func TestTreeListsWhatTheCallerMaySeeInPages(t *testing.T) {
	f := newSyncFixture(t)
	ctx := context.Background()
	f.write(t, f.shared("Docs/a.md"), "a")
	f.write(t, f.shared("Docs/b.md"), "b")
	f.write(t, f.shared("Docs/c.md"), "c")
	f.write(t, f.shared("Secret/s.md"), "s")
	f.s.recordTree(ctx, f.sharedRoot, "", f.sharedDir, "", SourceWatcher)
	f.grant(t, "Docs", "role", "engineer", "edit", false)
	loc := Location{Space: "shared", RootID: f.sharedRoot.ID}
	var paths []string
	after, cursorSeen := "", int64(-1)
	for i := 0; i < 10; i++ {
		r, err := f.s.SyncTree(ctx, bob, loc, after, 2)
		ok(t, err)
		if cursorSeen < 0 {
			cursorSeen = r.Cursor
		}
		for _, e := range r.Entries {
			paths = append(paths, e.Path)
		}
		if r.Next == "" {
			break
		}
		after = r.Next
	}
	// 'Docs' (the folder itself) and its direct files; Secret and its file are hidden.
	if strings.Join(paths, ",") != "Docs,Docs/a.md,Docs/b.md,Docs/c.md" {
		t.Fatalf("tree for bob = %v", paths)
	}
	if cursorSeen == 0 {
		t.Fatal("the tree must carry the newest change ID so a device can continue from it")
	}
	r, err := f.s.SyncTree(ctx, bob, loc, "", 100)
	ok(t, err)
	if r.Cursor != 6 {
		t.Fatalf("the tree's cursor should be the newest change (2 folders and 4 files indexed), got %d", r.Cursor)
	}
	_, err = f.s.SyncTree(ctx, bob, Location{Space: "shared", RootID: 12345}, "", 10)
	wantSyncCode(t, err, "not_found")
	_, err = f.s.SyncTree(ctx, bob, Location{Space: "nope"}, "", 10)
	wantSyncCode(t, err, "space_invalid")
}

func TestPruneSyncUsesHistoryDays(t *testing.T) {
	f := newSyncFixture(t)
	ctx := context.Background()
	f.write(t, f.cloud(alice, "a.md"), "a")
	f.s.recordPut(ctx, f.userRoot, alice.UserID+"/a.md", false, f.cloud(alice, "a.md"), alice.UserID, SourceExplorer)
	_ = f.sync.SaveCode(ctx, SignInCode{UserID: alice.UserID, CodeHash: "h", Challenge: "c", ExpiresAt: f.clock.Add(time.Minute)})
	f.clock = f.clock.AddDate(0, 0, 89)
	f.s.pruneSync(ctx, loggerutil.CreateDefaultLogger("20261206-901"), f.clock, 90)
	if _, _, ok, _ := f.sync.ChangeRange(ctx); !ok {
		t.Fatal("a change 89 days old was pruned at 90 days")
	}
	f.clock = f.clock.AddDate(0, 0, 2)
	f.s.pruneSync(ctx, loggerutil.CreateDefaultLogger("20261206-901"), f.clock, 90)
	if _, _, ok, _ := f.sync.ChangeRange(ctx); ok {
		t.Fatal("a change 91 days old was kept")
	}
	if ev, _ := f.sync.UserEvents(ctx, alice.UserID, 0, 10); len(ev) != 0 {
		t.Fatal("old history was kept")
	}
	if _, used, _ := f.sync.UseCode(ctx, "h", f.clock.AddDate(0, 0, -3)); used {
		t.Fatal("expired code was kept")
	}
}

func TestHubWakesSubscribers(t *testing.T) {
	f := newSyncFixture(t)
	ch, cancel := f.s.Hub.Subscribe()
	defer cancel()
	f.write(t, f.cloud(alice, "a.md"), "a")
	f.s.recordPut(context.Background(), f.userRoot, alice.UserID+"/a.md", false, f.cloud(alice, "a.md"), "", SourceWatcher)
	select {
	case n := <-ch:
		if n.Kind != "change" || n.Cursor == 0 || n.RootID != f.userRoot.ID {
			t.Fatalf("notice = %+v", n)
		}
	case <-time.After(time.Second):
		t.Fatal("no notice")
	}
	_ = os.Remove(f.cloud(alice, "a.md"))
}

func TestSyncHTTPChangesAndTree(t *testing.T) {
	f := newSyncFixture(t)
	ctx := context.Background()
	f.write(t, f.cloud(alice, "notes/a.md"), "a")
	f.s.recordTree(ctx, f.userRoot, alice.UserID, f.cloud(alice, ""), "", SourceWatcher)
	caller := alice
	h := &SyncHandler{Service: f.s, Logger: loggerutil.CreateDefaultLogger("20261206-902"),
		Auth: func(c echo.Context) (Caller, int64, bool) { return caller, 7, true }}
	e := echo.New()
	RegisterSyncRoutes(e.Group("/sync"), h)
	get := func(url string) (int, map[string]any) {
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, url, nil))
		var body map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		return rec.Code, body
	}
	code, body := get("/sync/changes?cursor=0")
	if code != 200 || len(body["changes"].([]any)) != 2 || body["cursor"].(float64) != 2 {
		t.Fatalf("changes: %d %v", code, body)
	}
	if code, body = get("/sync/changes?cursor=x"); code != 400 || !strings.Contains(body["error"].(string), "(MID-20261206-") {
		t.Fatalf("bad cursor: %d %v", code, body)
	}
	if code, _ = get("/sync/changes?cursor=500"); code != http.StatusGone {
		t.Fatalf("future cursor: %d", code)
	}
	code, body = get("/sync/tree?space=cloud")
	entries := body["entries"].([]any)
	if code != 200 || len(entries) != 2 || entries[1].(map[string]any)["path"] != "notes/a.md" {
		t.Fatalf("tree: %d %v", code, body)
	}
	if code, _ = get("/sync/tree?space=shared&root=999"); code != http.StatusNotFound {
		t.Fatalf("hidden root: %d", code)
	}
	deny := &SyncHandler{Service: f.s, Logger: h.Logger, Auth: func(c echo.Context) (Caller, int64, bool) {
		_ = c.JSON(401, map[string]string{"error": "no key"})
		return Caller{}, 0, false
	}}
	e2 := echo.New()
	RegisterSyncRoutes(e2.Group("/sync"), deny)
	rec := httptest.NewRecorder()
	e2.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/sync/changes", nil))
	if rec.Code != 401 {
		t.Fatalf("unauthenticated: %d", rec.Code)
	}
}

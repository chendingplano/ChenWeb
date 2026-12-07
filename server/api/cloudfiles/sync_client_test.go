package cloudfiles

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/loggerutil"
	"github.com/labstack/echo/v4"
)

// syncServer serves the sync API over a real HTTP server, with device keys checked as in
// production and users read from the fixture's callers.
type syncServer struct {
	*syncFixture
	srv *httptest.Server
}

func newSyncServer(t *testing.T) *syncServer {
	t.Helper()
	f := newSyncFixture(t)
	f.s.Settings = withSyncSettings(f.s.Settings)
	users := map[string]Caller{alice.UserID: alice, bob.UserID: bob, owner.UserID: owner}
	h := &SyncHandler{Service: f.s, Logger: loggerutil.CreateDefaultLogger("20261207-903"), Heartbeat: 50 * time.Millisecond,
		Users: func(id string) (*ApiTypes.UserInfo, error) {
			c, ok := users[id]
			if !ok {
				return nil, errNoDB
			}
			return &ApiTypes.UserInfo{UserId: c.UserID, Roles: c.Roles, UserStatus: "active"}, nil
		},
		ValidRoles: func() []string { return []string{"engineer", "admin"} }}
	e := echo.New()
	RegisterSyncRoutes(e.Group("/api/v1/sync"), h)
	srv := httptest.NewServer(e)
	t.Cleanup(srv.Close)
	return &syncServer{syncFixture: f, srv: srv}
}

func withSyncSettings(base func() Settings) func() Settings {
	return func() Settings {
		s := base()
		s.Files.StableSeconds, s.Files.FullScanMinutes, s.Files.LockDefaultMinutes = 3, 60, 60
		s.Files.SharedSyncDefault = "auto-sync"
		return s
	}
}

// syncClient speaks the sync API as a driver would.
type syncClient struct {
	t      *testing.T
	base   string
	key    string
	device int64
}

func (ss *syncServer) client(t *testing.T, c Caller, name string) *syncClient {
	t.Helper()
	nd, err := ss.s.ExchangeCode(context.Background(), approveCode(t, ss.syncFixture, c), testVerifier, name, "linux")
	if err != nil {
		t.Fatal(err)
	}
	return &syncClient{t: t, base: ss.srv.URL + "/api/v1/sync", key: nd.Key, device: nd.Device.ID}
}

type reply struct {
	status int
	header http.Header
	body   []byte
}

func (r reply) json() map[string]any {
	var m map[string]any
	_ = json.Unmarshal(r.body, &m)
	return m
}

func (r reply) code() string { s, _ := r.json()["code"].(string); return s }

func (sc *syncClient) do(method, path string, body io.Reader, hdr map[string]string) reply {
	sc.t.Helper()
	req, _ := http.NewRequest(method, sc.base+path, body)
	req.Header.Set("Authorization", "Bearer "+sc.key)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		sc.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return reply{res.StatusCode, res.Header, b}
}

func (sc *syncClient) send(method, path string, v any) reply {
	b, _ := json.Marshal(v)
	return sc.do(method, path, bytes.NewReader(b), map[string]string{"Content-Type": "application/json"})
}

func q(space string, root int64, p string, extra ...string) string {
	v := url.Values{"space": {space}, "root": {strconv.FormatInt(root, 10)}, "path": {p}}
	for i := 0; i+1 < len(extra); i += 2 {
		v.Set(extra[i], extra[i+1])
	}
	return "?" + v.Encode()
}

func sum(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// put uploads content in one piece and commits; it returns the commit's reply.
func (sc *syncClient) put(space string, root int64, p, base, content string) reply {
	sc.t.Helper()
	r := sc.send(http.MethodPost, "/uploads", map[string]any{"space": space, "root": root, "path": p, "base_fingerprint": base,
		"size": len(content), "sha256": sum(content)})
	if r.status != 200 {
		return r
	}
	id := r.json()["upload_id"].(string)
	if r = sc.do(http.MethodPatch, "/uploads/"+id, strings.NewReader(content), map[string]string{"Upload-Offset": "0"}); r.status != 200 {
		return r
	}
	return sc.do(http.MethodPost, "/uploads/"+id+"/commit", nil, nil)
}

func (sc *syncClient) changes(cursor int64) (int64, []map[string]any) {
	sc.t.Helper()
	r := sc.do(http.MethodGet, "/changes?cursor="+strconv.FormatInt(cursor, 10), nil, nil)
	if r.status != 200 {
		sc.t.Fatalf("changes: %d %s", r.status, r.body)
	}
	var res struct {
		Cursor  int64            `json:"cursor"`
		Changes []map[string]any `json:"changes"`
	}
	_ = json.Unmarshal(r.body, &res)
	return res.Cursor, res.Changes
}

func changeList(cs []map[string]any) string {
	out := []string{}
	for _, c := range cs {
		s := c["kind"].(string) + ":" + c["path"].(string)
		if o, _ := c["old_path"].(string); o != "" {
			s += "<" + o
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

// stream opens the event stream and delivers event kinds until it closes.
func (sc *syncClient) stream(cursor int64) (<-chan string, func()) {
	sc.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, sc.base+"/events?cursor="+strconv.FormatInt(cursor, 10), nil)
	req.Header.Set("Authorization", "Bearer "+sc.key)
	res, err := http.DefaultClient.Do(req)
	if err != nil || res.StatusCode != 200 {
		cancel()
		sc.t.Fatalf("events: %v %v", err, res)
	}
	out := make(chan string, 64)
	go func() {
		defer close(out)
		defer res.Body.Close()
		sc := bufio.NewScanner(res.Body)
		for sc.Scan() {
			if k, ok := strings.CutPrefix(sc.Text(), "event: "); ok {
				out <- k
			}
		}
	}()
	return out, cancel
}

// waitEvent waits for an event of the given kind, skipping others, and fails after two seconds.
func waitEvent(t *testing.T, events <-chan string, want string) {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		select {
		case k, open := <-events:
			if !open {
				t.Fatalf("stream closed before %s", want)
			}
			if k == want {
				return
			}
		case <-deadline:
			t.Fatalf("no %s event", want)
		}
	}
}

func TestSyncFirstSyncAndDownload(t *testing.T) {
	ss := newSyncServer(t)
	ctx := context.Background()
	_, err := ss.s.MakeFolder(ctx, alice, cloudLoc(""), "notes")
	ok(t, err)
	ss.upload(t, alice, "notes", "a.md", "hello")
	dev := ss.client(t, alice, "Laptop")

	r := dev.do(http.MethodGet, "/tree"+q("cloud", 0, ""), nil, nil)
	var tree TreeResult
	_ = json.Unmarshal(r.body, &tree)
	if r.status != 200 || len(tree.Entries) != 2 || tree.Entries[1].Path != "notes/a.md" || tree.Entries[1].Fingerprint != sum("hello") {
		t.Fatalf("tree: %d %s", r.status, r.body)
	}
	r = dev.do(http.MethodGet, "/files"+q("cloud", 0, "notes/a.md"), nil, nil)
	if r.status != 200 || string(r.body) != "hello" || r.header.Get("X-Fingerprint") != sum("hello") {
		t.Fatalf("download: %d %q %v", r.status, r.body, r.header)
	}
	r = dev.do(http.MethodGet, "/files"+q("cloud", 0, "notes/a.md"), nil, map[string]string{"Range": "bytes=1-2"})
	if r.status != http.StatusPartialContent || string(r.body) != "el" {
		t.Fatalf("range: %d %q", r.status, r.body)
	}
	// Folders, idempotent; settings.
	if r = dev.send(http.MethodPost, "/folders", map[string]any{"space": "cloud", "path": "plan/2027"}); r.status != 404 {
		t.Fatalf("folder without parent: %d %s", r.status, r.body)
	}
	for range 2 {
		if r = dev.send(http.MethodPost, "/folders", map[string]any{"space": "cloud", "path": "plan"}); r.status != 200 {
			t.Fatalf("folder: %d %s", r.status, r.body)
		}
	}
	if r = dev.do(http.MethodGet, "/settings", nil, nil); r.status != 200 || r.json()["stable_seconds"].(float64) != 3 {
		t.Fatalf("settings: %d %s", r.status, r.body)
	}
	fetched := false
	for _, e := range ss.sync.events {
		fetched = fetched || (e.Kind == EventFetch && e.DeviceID == dev.device && e.Path == alice.UserID+"/notes/a.md")
	}
	if !fetched {
		t.Fatal("fetch not in history")
	}
}

func TestSyncBothSidesEdit(t *testing.T) {
	ss := newSyncServer(t)
	ctx := context.Background()
	dev := ss.client(t, alice, "Laptop")
	if r := dev.put("cloud", 0, "a.md", "", "one"); r.status != 200 || r.json()["fingerprint"] != sum("one") {
		t.Fatalf("new file: %d %s", r.status, r.body)
	}
	if r := dev.put("cloud", 0, "a.md", "", "again"); r.status != 409 || r.code() != "conflict" {
		t.Fatalf("new file over existing: %d %s", r.status, r.body)
	}
	// The Explorer edits the file; the device's next upload still names the old content.
	_, err := ss.s.Sync(ctx, alice, cloudLoc("a.md"), "web edit", sum("one"), "normal")
	ok(t, err)
	r := dev.put("cloud", 0, "a.md", sum("one"), "device edit")
	if r.status != 409 || r.code() != "conflict" || r.json()["params"].(map[string]any)["fingerprint"] != sum("web edit") {
		t.Fatalf("conflict: %d %s", r.status, r.body)
	}
	if b, _ := os.ReadFile(ss.cloud(alice, "a.md")); string(b) != "web edit" {
		t.Fatalf("disk = %q", b)
	}
	conflict := false
	for _, e := range ss.sync.events {
		conflict = conflict || (e.Kind == EventConflict && e.DeviceID == dev.device)
	}
	if !conflict {
		t.Fatal("conflict not in history")
	}
	// Bad names and case clashes are refused.
	if r = dev.put("cloud", 0, "bad:name.md", "", "x"); r.status != 400 {
		t.Fatalf("bad name: %d %s", r.status, r.body)
	}
	if r = dev.put("cloud", 0, "A.MD", "", "x"); r.status != 409 || r.code() != "name_taken" {
		t.Fatalf("case clash: %d %s", r.status, r.body)
	}
}

func TestSyncOfflineCursor(t *testing.T) {
	ss := newSyncServer(t)
	laptop := ss.client(t, alice, "Laptop")
	desk := ss.client(t, alice, "Desk")
	other := ss.client(t, bob, "Bob's")
	cursor, _ := laptop.changes(0)
	ok200 := func(r reply) {
		t.Helper()
		if r.status != 200 {
			t.Fatalf("%d %s", r.status, r.body)
		}
	}
	ok200(desk.send(http.MethodPost, "/folders", map[string]any{"space": "cloud", "path": "notes"}))
	ok200(desk.put("cloud", 0, "notes/a.md", "", "a"))
	ok200(desk.put("cloud", 0, "notes/b.md", "", "b"))
	ok200(desk.send(http.MethodPost, "/move", map[string]any{"space": "cloud", "from": "notes/a.md", "to": "a.md", "fingerprint": sum("a")}))
	ok200(desk.do(http.MethodDelete, "/files"+q("cloud", 0, "notes/b.md", "fingerprint", sum("b")), nil, nil))
	ok200(other.put("cloud", 0, "bob.md", "", "bob"))
	_, got := laptop.changes(cursor)
	if s := changeList(got); s != "put:notes put:notes/a.md put:notes/b.md move:a.md<notes/a.md delete:notes/b.md" {
		t.Fatalf("changes = %s", s)
	}
	if got[1]["device_id"].(float64) != float64(desk.device) {
		t.Fatalf("device not named: %v", got[1])
	}
	// The move kept the file's versions.
	vs, err := ss.s.Versions(context.Background(), alice, cloudLoc("a.md"))
	ok(t, err)
	if len(vs) != 1 || vs[0].Source != "device" {
		t.Fatalf("versions after move: %+v", vs)
	}
	if _, err := os.Stat(ss.cloud(alice, "notes/b.md")); !os.IsNotExist(err) {
		t.Fatal("deleted file still there")
	}
}

func TestSyncStaleMoveAndDelete(t *testing.T) {
	ss := newSyncServer(t)
	ctx := context.Background()
	dev := ss.client(t, alice, "Laptop")
	dev.put("cloud", 0, "a.md", "", "one")
	_, err := ss.s.Sync(ctx, alice, cloudLoc("a.md"), "two", sum("one"), "normal")
	ok(t, err)
	if r := dev.do(http.MethodDelete, "/files"+q("cloud", 0, "a.md", "fingerprint", sum("one")), nil, nil); r.status != 409 || r.code() != "changed_meanwhile" {
		t.Fatalf("stale delete: %d %s", r.status, r.body)
	}
	if r := dev.send(http.MethodPost, "/move", map[string]any{"space": "cloud", "from": "a.md", "to": "b.md", "fingerprint": sum("one")}); r.status != 409 {
		t.Fatalf("stale move: %d %s", r.status, r.body)
	}
	if _, err := os.Stat(ss.cloud(alice, "a.md")); err != nil {
		t.Fatal("file gone after refused delete")
	}
	if r := dev.send(http.MethodPost, "/folders", map[string]any{"space": "cloud", "path": "d"}); r.status != 200 {
		t.Fatal(r.status)
	}
	if r := dev.send(http.MethodPost, "/move", map[string]any{"space": "cloud", "from": "d", "to": "d/e"}); r.status != 400 || r.code() != "move_into_itself" {
		t.Fatalf("into itself: %d %s", r.status, r.body)
	}
}

func TestSyncResumableUpload(t *testing.T) {
	ss := newSyncServer(t)
	dev := ss.client(t, alice, "Laptop")
	content := "0123456789"
	r := dev.send(http.MethodPost, "/uploads", map[string]any{"space": "cloud", "path": "big.bin", "size": len(content), "sha256": sum(content)})
	if r.status != 200 {
		t.Fatalf("begin: %d %s", r.status, r.body)
	}
	id := r.json()["upload_id"].(string)
	dev.do(http.MethodPatch, "/uploads/"+id, strings.NewReader(content[:4]), map[string]string{"Upload-Offset": "0"})
	// The connection broke; the device asks where to go on.
	if r = dev.do(http.MethodHead, "/uploads/"+id, nil, nil); r.status != 200 || r.header.Get("Upload-Offset") != "4" {
		t.Fatalf("head: %d %v", r.status, r.header)
	}
	if r = dev.do(http.MethodPatch, "/uploads/"+id, strings.NewReader(content[2:]), map[string]string{"Upload-Offset": "2"}); r.status != 409 || r.code() != "offset_mismatch" {
		t.Fatalf("wrong offset: %d %s", r.status, r.body)
	}
	if r = dev.do(http.MethodPost, "/uploads/"+id+"/commit", nil, nil); r.status != 409 || r.code() != "upload_incomplete" {
		t.Fatalf("early commit: %d %s", r.status, r.body)
	}
	dev.do(http.MethodPatch, "/uploads/"+id, strings.NewReader(content[4:]), map[string]string{"Upload-Offset": "4"})
	if r = dev.do(http.MethodPost, "/uploads/"+id+"/commit", nil, nil); r.status != 200 {
		t.Fatalf("commit: %d %s", r.status, r.body)
	}
	if b, _ := os.ReadFile(ss.cloud(alice, "big.bin")); string(b) != content {
		t.Fatalf("disk = %q", b)
	}
	// Another device of the same user cannot touch this device's uploads.
	r = dev.send(http.MethodPost, "/uploads", map[string]any{"space": "cloud", "path": "c.bin", "size": 3, "sha256": sum("abc")})
	id = r.json()["upload_id"].(string)
	if r = ss.client(t, alice, "Desk").do(http.MethodHead, "/uploads/"+id, nil, nil); r.status != 404 {
		t.Fatalf("other device: %d", r.status)
	}
	// Wrong checksum: refused and removed.
	dev.do(http.MethodPatch, "/uploads/"+id, strings.NewReader("xyz"), map[string]string{"Upload-Offset": "0"})
	if r = dev.do(http.MethodPost, "/uploads/"+id+"/commit", nil, nil); r.status != 400 || r.code() != "checksum_mismatch" {
		t.Fatalf("checksum: %d %s", r.status, r.body)
	}
	if r = dev.do(http.MethodHead, "/uploads/"+id, nil, nil); r.status != 404 {
		t.Fatalf("upload kept: %d", r.status)
	}
	if _, err := os.Stat(ss.cloud(alice, "c.bin")); !os.IsNotExist(err) {
		t.Fatal("bad upload stored")
	}
	// Stale uploads go after a day.
	r = dev.send(http.MethodPost, "/uploads", map[string]any{"space": "cloud", "path": "d.bin", "size": 1, "sha256": sum("d")})
	if n := ss.s.cleanUploads(time.Now().Add(25 * time.Hour)); n != 2 {
		t.Fatalf("cleaned %d", n)
	}
}

func TestSyncDeviceVersionWindow(t *testing.T) {
	ss := newSyncServer(t)
	dev := ss.client(t, alice, "Laptop")
	base := ""
	for i := range 60 {
		body := "save " + strconv.Itoa(i)
		if r := dev.put("cloud", 0, "a.md", base, body); r.status != 200 {
			t.Fatalf("save %d: %d %s", i, r.status, r.body)
		}
		base = sum(body)
		ss.clock = ss.clock.Add(time.Minute)
	}
	vs, err := ss.s.Versions(context.Background(), alice, cloudLoc("a.md"))
	ok(t, err)
	if len(vs) > 6 || len(vs) < 5 {
		t.Fatalf("versions = %d", len(vs))
	}
	if vs[0].Fingerprint != base {
		t.Fatalf("newest version %s, want %s", vs[0].Fingerprint, base)
	}
}

func TestSyncLockAndAccess(t *testing.T) {
	ss := newSyncServer(t)
	ctx := context.Background()
	ss.write(t, ss.shared("plan/a.md"), "plan")
	ss.grant(t, "plan", "user", bob.UserID, "edit", true)
	bobDev := ss.client(t, bob, "Bob's")
	if _, err := ss.sync.InsertLock(ctx, Lock{RootID: ss.sharedRoot.ID, Path: "plan/a.md", UserID: owner.UserID, ExpiresAt: ss.clock.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if r := bobDev.put("shared", ss.sharedRoot.ID, "plan/a.md", sum("plan"), "bob's edit"); r.status != http.StatusLocked || r.code() != "locked" {
		t.Fatalf("locked: %d %s", r.status, r.body)
	}
	if r := bobDev.do(http.MethodDelete, "/files"+q("shared", ss.sharedRoot.ID, "plan/a.md", "fingerprint", sum("plan")), nil, nil); r.status != http.StatusLocked {
		t.Fatalf("locked delete: %d %s", r.status, r.body)
	}
	if r := bobDev.put("shared", ss.sharedRoot.ID, "plan/b.md", "", "new"); r.status != 200 {
		t.Fatalf("unlocked file: %d %s", r.status, r.body)
	}
	// Alice has no grant: the shared root does not exist for her, as in the Explorer.
	aliceDev := ss.client(t, alice, "Laptop")
	if r := aliceDev.do(http.MethodGet, "/files"+q("shared", ss.sharedRoot.ID, "plan/a.md"), nil, nil); r.status != 404 {
		t.Fatalf("no access: %d %s", r.status, r.body)
	}
	if r := aliceDev.put("shared", ss.sharedRoot.ID, "plan/c.md", "", "x"); r.status != 404 {
		t.Fatalf("no access put: %d %s", r.status, r.body)
	}
	// View only: a device may read but not write.
	ss.grant(t, "plan", "user", alice.UserID, "view", true)
	if r := aliceDev.put("shared", ss.sharedRoot.ID, "plan/c.md", "", "x"); r.status != 403 {
		t.Fatalf("view put: %d %s", r.status, r.body)
	}
	r := aliceDev.do(http.MethodGet, "/shared-folders", nil, nil)
	var list []SharedFolder
	_ = json.Unmarshal(r.body, &list)
	if r.status != 200 || len(list) != 1 || !list[0].Sync || !list[0].ReadOnly || list[0].Path != "plan" {
		t.Fatalf("shared folders: %d %s", r.status, r.body)
	}
}

func TestSyncEventStream(t *testing.T) {
	ss := newSyncServer(t)
	ctx := context.Background()
	ss.write(t, ss.shared("plan/a.md"), "plan")
	g := ss.grant(t, "plan", "user", bob.UserID, "edit", true)
	bobDev := ss.client(t, bob, "Bob's")
	cursor, _ := bobDev.changes(0)
	events, stop := bobDev.stream(cursor)
	defer stop()
	waitEvent(t, events, NoticeSettings)

	// Another device's upload in a folder bob syncs is announced.
	ownerDev := ss.client(t, owner, "Owner's")
	if r := ownerDev.put("shared", ss.sharedRoot.ID, "plan/b.md", "", "b"); r.status != 200 {
		t.Fatalf("owner put: %d %s", r.status, r.body)
	}
	waitEvent(t, events, NoticeChange)
	waitEvent(t, events, "heartbeat")

	// A folder choice sends resync to the user's devices.
	if r := bobDev.send(http.MethodPut, "/shared-folders", map[string]any{"root": ss.sharedRoot.ID, "path": "plan", "sync": false}); r.status != 200 || r.json()["sync"] != false {
		t.Fatalf("choice: %d %s", r.status, r.body)
	}
	waitEvent(t, events, NoticeResync)

	// The grant is removed: resync, and the shared root's changes are no longer bob's.
	if _, err := ss.s.RemoveGrant(ctx, owner, g.ID); err != nil {
		t.Fatal(err)
	}
	waitEvent(t, events, NoticeResync)
	if _, got := bobDev.changes(cursor); len(got) != 0 {
		t.Fatalf("changes after grant removal: %s", changeList(got))
	}

	// Removing the device closes its stream and ends its key.
	ok(t, ss.s.RemoveDevice(ctx, bob, bobDev.device))
	waitEvent(t, events, "revoked")
	if _, open := <-events; open {
		t.Fatal("stream still open")
	}
	if r := bobDev.do(http.MethodGet, "/settings", nil, nil); r.status != 401 {
		t.Fatalf("removed device: %d", r.status)
	}
}

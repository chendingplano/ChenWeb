package cloudfiles

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestLiveSync is the live check of the sync service: a driver's view of a running server with
// its database, Kratos and root watcher. It runs only when CLOUDFILES_LIVE_URL is set, on the
// server's own machine, because the watcher check writes into a root folder directly:
//
//	CLOUDFILES_LIVE_URL       the server, e.g. http://127.0.0.1:8280
//	CLOUDFILES_LIVE_KRATOS    the Kratos public URL the server uses
//	CLOUDFILES_LIVE_DIR       a scratch folder on the server's disk; the test makes its roots there
//	CLOUDFILES_LIVE_ADMIN_EMAIL, CLOUDFILES_LIVE_ADMIN_PASSWORD   an administrator
//	CLOUDFILES_LIVE_USER_EMAIL, CLOUDFILES_LIVE_USER_PASSWORD     an ordinary user
//
// It signs both in, approves devices and exchanges their codes over HTTP, makes a user root
// and a shared root, and checks the first sync, a conflict, a lock and the watcher.
func TestLiveSync(t *testing.T) {
	base := os.Getenv("CLOUDFILES_LIVE_URL")
	if base == "" {
		t.Skip("CLOUDFILES_LIVE_URL not set")
	}
	kratos, dir := os.Getenv("CLOUDFILES_LIVE_KRATOS"), os.Getenv("CLOUDFILES_LIVE_DIR")
	stamp := time.Now().Format("20060102-150405")
	admin := liveSignIn(t, base, kratos, os.Getenv("CLOUDFILES_LIVE_ADMIN_EMAIL"), os.Getenv("CLOUDFILES_LIVE_ADMIN_PASSWORD"))
	user := liveSignIn(t, base, kratos, os.Getenv("CLOUDFILES_LIVE_USER_EMAIL"), os.Getenv("CLOUDFILES_LIVE_USER_PASSWORD"))

	// Roots: a user root (the first one becomes the root for new users) and a shared root owned
	// by the administrator.
	sharedDir := filepath.Join(dir, "shared-"+stamp)
	for _, d := range []string{filepath.Join(dir, "users"), sharedDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	admin.web(http.MethodPost, "/api/v1/system-admin/file-roots", map[string]any{"name": "Live users", "folder": filepath.Join(dir, "users"), "kind": "user"})
	r := admin.web(http.MethodPost, "/api/v1/system-admin/file-roots", map[string]any{"name": "Live shared " + stamp, "folder": sharedDir,
		"kind": "shared", "first_owner": admin.id})
	if r.status != 200 {
		t.Fatalf("shared root: %d %s", r.status, r.body)
	}
	root := int64(r.json()["id"].(float64))
	defer admin.web(http.MethodDelete, "/api/v1/system-admin/file-roots/"+strconv.FormatInt(root, 10), nil)

	laptop, desk, adminDev := user.device(t, "live-laptop"), user.device(t, "live-desk"), admin.device(t, "live-admin")
	folder := "live-" + stamp

	t.Run("first sync", func(t *testing.T) {
		cursor, _ := desk.changes(0)
		if r := laptop.send(http.MethodPost, "/folders", map[string]any{"space": "cloud", "path": folder}); r.status != 200 {
			t.Fatalf("folder: %d %s", r.status, r.body)
		}
		if r := laptop.put("cloud", 0, folder+"/a.md", "", "hello"); r.status != 200 || r.json()["fingerprint"] != sum("hello") {
			t.Fatalf("upload: %d %s", r.status, r.body)
		}
		_, got := desk.changes(cursor)
		if s := changeList(got); !strings.Contains(s, "put:"+folder+" put:"+folder+"/a.md") {
			t.Fatalf("changes = %s", s)
		}
		r := desk.do(http.MethodGet, "/files"+q("cloud", 0, folder+"/a.md"), nil, nil)
		if r.status != 200 || string(r.body) != "hello" || r.header.Get("X-Fingerprint") != sum("hello") {
			t.Fatalf("download: %d %q", r.status, r.body)
		}
		var tree TreeResult
		r = desk.do(http.MethodGet, "/tree"+q("cloud", 0, folder), nil, nil)
		if _ = json.Unmarshal(r.body, &tree); r.status != 200 || len(tree.Entries) == 0 {
			t.Fatalf("tree: %d %s", r.status, r.body)
		}
	})

	t.Run("conflict", func(t *testing.T) {
		p := folder + "/a.md"
		if r := laptop.put("cloud", 0, p, sum("hello"), "laptop edit"); r.status != 200 {
			t.Fatalf("laptop: %d %s", r.status, r.body)
		}
		r := desk.put("cloud", 0, p, sum("hello"), "desk edit")
		if r.status != 409 || r.code() != "conflict" || r.json()["params"].(map[string]any)["fingerprint"] != sum("laptop edit") {
			t.Fatalf("desk: %d %s", r.status, r.body)
		}
		if h := desk.history("cloud", 0, p); !h.has("conflict", "device") || !h.has("send", "device") {
			t.Fatalf("history: %+v", h.Events)
		}
	})

	plan := "plan/a.md"
	t.Run("lock", func(t *testing.T) {
		if r := adminDev.send(http.MethodPost, "/folders", map[string]any{"space": "shared", "root": root, "path": "plan"}); r.status != 200 {
			t.Fatalf("folder: %d %s", r.status, r.body)
		}
		if r := adminDev.put("shared", root, plan, "", "plan"); r.status != 200 {
			t.Fatalf("upload: %d %s", r.status, r.body)
		}
		if r := admin.web(http.MethodPost, "/api/v1/files/grants", map[string]any{"space": "shared", "root": root, "path": "plan",
			"principal_type": "user", "principal": user.id, "access_level": "edit", "include_subfolders": true}); r.status != 200 {
			t.Fatalf("grant: %d %s", r.status, r.body)
		}
		lockReq := map[string]any{"space": "shared", "root": root, "path": plan, "minutes": 0}
		if r := adminDev.send(http.MethodPost, "/lock", lockReq); r.status != 200 {
			t.Fatalf("lock: %d %s", r.status, r.body)
		}
		if r := laptop.do(http.MethodGet, "/locks", nil, nil); r.status != 200 || !bytes.Contains(r.body, []byte(`"`+plan+`"`)) {
			t.Fatalf("locks: %d %s", r.status, r.body)
		}
		if r := laptop.put("shared", root, plan, sum("plan"), "user edit"); r.status != http.StatusLocked || r.code() != "locked" {
			t.Fatalf("locked upload: %d %s", r.status, r.body)
		}
		if r := laptop.do(http.MethodDelete, "/files"+q("shared", root, plan, "fingerprint", sum("plan")), nil, nil); r.status != http.StatusLocked {
			t.Fatalf("locked delete: %d %s", r.status, r.body)
		}
		if r := laptop.send(http.MethodPost, "/lock", lockReq); r.status != http.StatusLocked {
			t.Fatalf("second lock: %d %s", r.status, r.body)
		}
		if r := adminDev.send(http.MethodPost, "/unlock", lockReq); r.status != 200 {
			t.Fatalf("unlock: %d %s", r.status, r.body)
		}
		if r := laptop.put("shared", root, plan, sum("plan"), "user edit"); r.status != 200 {
			t.Fatalf("upload after unlock: %d %s", r.status, r.body)
		}
		if h := laptop.history("shared", root, plan); !h.has("lock", "device") || !h.has("unlock", "device") || !h.has("refused", "device") {
			t.Fatalf("history: %+v", h.Events)
		}
	})

	t.Run("watcher", func(t *testing.T) {
		settings := laptop.do(http.MethodGet, "/settings", nil, nil).json()
		wait := time.Duration(settings["stable_seconds"].(float64))*time.Second + 30*time.Second
		cursor, _ := laptop.changes(0)
		events, stop := laptop.stream(cursor)
		defer stop()
		waitEventFor(t, events, NoticeSettings, 5*time.Second)

		// A file written straight into the root folder, as an assistant or a shell would.
		if err := os.WriteFile(filepath.Join(sharedDir, "plan", "watched.md"), []byte("from disk"), 0o644); err != nil {
			t.Fatal(err)
		}
		waitEventFor(t, events, NoticeChange, wait)
		if _, got := laptop.changes(cursor); !strings.Contains(changeList(got), "put:plan/watched.md") {
			t.Fatalf("changes = %s", changeList(got))
		}
		if r := laptop.do(http.MethodGet, "/files"+q("shared", root, "plan/watched.md"), nil, nil); r.status != 200 || string(r.body) != "from disk" {
			t.Fatalf("download: %d %q", r.status, r.body)
		}

		// Changed on disk while the administrator holds the lock: the history says so.
		if r := adminDev.send(http.MethodPost, "/lock", map[string]any{"space": "shared", "root": root, "path": plan}); r.status != 200 {
			t.Fatalf("lock: %d %s", r.status, r.body)
		}
		cursor, _ = laptop.changes(0)
		if err := os.WriteFile(filepath.Join(sharedDir, plan), []byte("changed under the lock"), 0o644); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(wait)
		for {
			if _, got := laptop.changes(cursor); strings.Contains(changeList(got), "put:"+plan) {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("watcher did not record the locked file's change")
			}
			time.Sleep(time.Second)
		}
		h := laptop.history("shared", root, plan)
		marked := false
		for _, e := range h.Events {
			marked = marked || (e.Source == "watcher" && e.LockedBy == admin.id)
		}
		if !marked {
			t.Fatalf("no watcher event marked as changed while locked: %+v", h.Events)
		}
		adminDev.send(http.MethodPost, "/unlock", map[string]any{"space": "shared", "root": root, "path": plan})
	})

	t.Run("removed device", func(t *testing.T) {
		if r := user.web(http.MethodDelete, "/api/v1/files/devices/"+strconv.FormatInt(desk.device, 10), nil); r.status != 200 {
			t.Fatalf("remove: %d %s", r.status, r.body)
		}
		if r := desk.do(http.MethodGet, "/settings", nil, nil); r.status != 401 {
			t.Fatalf("removed device: %d", r.status)
		}
	})
}

// liveUser is a signed-in user of the live server.
type liveUser struct {
	t     *testing.T
	base  string
	token string
	id    string
}

// liveSignIn signs in through Kratos's API flow and returns the session token and identity.
func liveSignIn(t *testing.T, base, kratos, email, password string) *liveUser {
	t.Helper()
	res, err := http.Get(kratos + "/self-service/login/api")
	if err != nil {
		t.Fatal(err)
	}
	var flow struct {
		UI struct {
			Action string `json:"action"`
		} `json:"ui"`
	}
	_ = json.NewDecoder(res.Body).Decode(&flow)
	res.Body.Close()
	b, _ := json.Marshal(map[string]string{"method": "password", "identifier": email, "password": password})
	res, err = http.Post(flow.UI.Action, "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var session struct {
		Token   string `json:"session_token"`
		Session struct {
			Identity struct {
				ID string `json:"id"`
			} `json:"identity"`
		} `json:"session"`
	}
	if _ = json.NewDecoder(res.Body).Decode(&session); res.StatusCode != 200 || session.Token == "" {
		t.Fatalf("sign-in of %s: %d", email, res.StatusCode)
	}
	return &liveUser{t: t, base: base, token: session.Token, id: session.Session.Identity.ID}
}

// web calls a browser route with the user's session.
func (u *liveUser) web(method, path string, v any) reply {
	u.t.Helper()
	var body io.Reader
	if v != nil {
		b, _ := json.Marshal(v)
		body = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, u.base+path, body)
	req.Header.Set("X-Session-Token", u.token)
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		u.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return reply{res.StatusCode, res.Header, b}
}

// device signs a driver in as the browser would: approve, then exchange the code for a key.
func (u *liveUser) device(t *testing.T, name string) *syncClient {
	t.Helper()
	r := u.web(http.MethodPost, "/api/v1/files/devices/approve", map[string]any{"port": 53682, "state": "live", "challenge": testChallenge(testVerifier)})
	if r.status != 200 {
		t.Fatalf("approve: %d %s", r.status, r.body)
	}
	redirect, _ := r.json()["redirect"].(string)
	_, code, _ := strings.Cut(redirect, "code=")
	code, _, _ = strings.Cut(code, "&")
	sc := &syncClient{t: t, base: u.base + "/api/v1/sync"}
	r = sc.send(http.MethodPost, "/token", map[string]any{"code": code, "verifier": testVerifier, "device_name": name, "os": "linux"})
	if r.status != 200 {
		t.Fatalf("token: %d %s", r.status, r.body)
	}
	sc.key = r.json()["key"].(string)
	sc.device = int64(r.json()["device"].(map[string]any)["id"].(float64))
	return sc
}

func (sc *syncClient) history(space string, root int64, p string) HistoryPage {
	sc.t.Helper()
	var h HistoryPage
	r := sc.do(http.MethodGet, "/history/file"+q(space, root, p), nil, nil)
	if _ = json.Unmarshal(r.body, &h); r.status != 200 {
		sc.t.Fatalf("history: %d %s", r.status, r.body)
	}
	return h
}

func (h HistoryPage) has(kind, source string) bool {
	for _, e := range h.Events {
		if e.Kind == kind && e.Source == source {
			return true
		}
	}
	return false
}

// waitEventFor is waitEvent with a deadline of the caller's choosing.
func waitEventFor(t *testing.T, events <-chan string, want string, d time.Duration) {
	t.Helper()
	deadline := time.After(d)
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
			t.Fatalf("no %s event within %s", want, d)
		}
	}
}

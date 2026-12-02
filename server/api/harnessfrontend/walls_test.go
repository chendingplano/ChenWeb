package harnessfrontend

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/loggerutil"
	"github.com/labstack/echo/v4"
)

// wallGateway is a gateway that reports whether it runs walled and records the folder list each
// call carries.
type wallGateway struct {
	mu     sync.Mutex
	walled bool
	calls  []wallCall
}

type wallCall struct{ path, wall string }

func (g *wallGateway) record(r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls = append(g.calls, wallCall{path: r.URL.RequestURI(), wall: r.Header.Get(WallHeader)})
}

func (g *wallGateway) taken() []wallCall {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := g.calls
	g.calls = nil
	return out
}

// wallWorkspaces resolves 7 as a walled server workspace of "u-1", 8 as a host workspace and 9 as a
// server workspace without a folder list (walled sessions off in the file service).
type wallWorkspaces struct{}

func (wallWorkspaces) ResolveWorkspace(_ context.Context, user *ApiTypes.UserInfo, id int64) (WorkspaceSession, error) {
	switch id {
	case 7:
		return WorkspaceSession{Cwd: "/ws/" + user.UserId + "/ws-7", Instructions: "guidance", Server: true,
			Wall: map[string]any{"user": user.UserId, "workspace": 7, "mounts": []map[string]any{{"path": "/ws/" + user.UserId + "/ws-7", "rw": true}}}}, nil
	case 8:
		return WorkspaceSession{Cwd: "/code", Instructions: "guidance"}, nil
	case 9:
		return WorkspaceSession{Cwd: "/ws/" + user.UserId + "/ws-9", Server: true}, nil
	}
	return WorkspaceSession{}, &refusal{Code: "not_found", Msg: "This workspace does not exist (MID-20261130-01)", status: http.StatusNotFound}
}

func walledServer(t *testing.T, gatewayWalled, semosWalled bool) (*echo.Echo, *wallGateway, *Registry) {
	t.Helper()
	g := &wallGateway{walled: gatewayWalled}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.record(r)
		switch {
		case r.URL.Path == "/health":
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "walled": g.walled})
		case r.URL.Path == "/v1/turns":
			_, _ = io.WriteString(w, `{"type":"result","status":"completed","sessionId":"`+session+`"}`+"\n")
		case r.URL.Path == "/v1/walls/stop":
			_, _ = io.WriteString(w, `{"stopped":1}`)
		default:
			_, _ = io.WriteString(w, `{"sessions":[]}`)
		}
	}))
	t.Cleanup(server.Close)
	registry := NewRegistry()
	if err := registry.Add(NewHost("codex", server.URL, "gateway-secret", server.Client())); err != nil {
		t.Fatal(err)
	}
	e := echo.New()
	RegisterRoutes(e.Group("/api/v1/harness-frontend"), NewHandler(registry).WithWorkspaces(wallWorkspaces{}).WithWalled(func() bool { return semosWalled }))
	return e, g, registry
}

func decodeWall(t *testing.T, header string) map[string]any {
	t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(header)
	if err != nil {
		t.Fatalf("wall header %q: %v", header, err)
	}
	var wall map[string]any
	if err := json.Unmarshal(raw, &wall); err != nil {
		t.Fatal(err)
	}
	return wall
}

func TestFolderListGoesWithEveryCallOfAWalledWorkspace(t *testing.T) {
	e, g, _ := walledServer(t, true, true)
	withUser(t, &ApiTypes.UserInfo{UserId: "u-1"})
	for _, call := range []struct{ method, path, body string }{
		{http.MethodPost, "/api/v1/harness-frontend/codex/turns", `{"message":"hi","workspace_id":7}`},
		{http.MethodGet, "/api/v1/harness-frontend/codex/sessions?workspace_id=7", ""},
		{http.MethodGet, "/api/v1/harness-frontend/codex/sessions/" + session + "/messages?workspace_id=7", ""},
		{http.MethodPost, "/api/v1/harness-frontend/codex/sessions/" + session + "/interrupt?workspace_id=7", ""},
		{http.MethodPost, "/api/v1/harness-frontend/codex/sessions/" + session + "/permissions/r1?workspace_id=7", `{"behavior":"allow"}`},
		{http.MethodGet, "/api/v1/harness-frontend/codex/sessions/" + session + "/events?workspace_id=7", ""},
	} {
		if rec := request(e, call.method, call.path, call.body); rec.Code != http.StatusOK {
			t.Fatalf("%s %s: %d %s", call.method, call.path, rec.Code, rec.Body.String())
		}
		var sent *wallCall
		for _, c := range g.taken() {
			if c.path != "/health" {
				sent = &c
			}
		}
		if sent == nil || sent.wall == "" {
			t.Fatalf("%s: no folder list sent (%+v)", call.path, sent)
		}
		if wall := decodeWall(t, sent.wall); wall["user"] != "u-1" || wall["workspace"] != float64(7) {
			t.Fatalf("%s: wall %v", call.path, wall)
		}
	}
	// An administrator in a host workspace or the default folder: no folder list.
	withUser(t, &ApiTypes.UserInfo{UserId: "admin-1", Admin: true})
	for _, body := range []string{`{"message":"hi","workspace_id":8}`, `{"message":"hi"}`} {
		if rec := request(e, http.MethodPost, "/api/v1/harness-frontend/codex/turns", body); rec.Code != http.StatusOK {
			t.Fatalf("admin turn %s: %d %s", body, rec.Code, rec.Body.String())
		}
		for _, c := range g.taken() {
			if c.wall != "" {
				t.Fatalf("admin turn %s sent a folder list", body)
			}
		}
	}
}

func TestOnlyWalledSessionsOpenChatToOtherUsers(t *testing.T) {
	user := &ApiTypes.UserInfo{UserId: "u-1", Roles: []string{"engineer"}}
	refused := func(t *testing.T, e *echo.Echo, g *wallGateway, method, path, body, want string) {
		t.Helper()
		rec := request(e, method, path, body)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), want) {
			t.Fatalf("%s %s: %d %s, want 403 with %q", method, path, rec.Code, rec.Body.String(), want)
		}
		for _, c := range g.taken() {
			if c.path != "/health" {
				t.Fatalf("%s reached the gateway: %s", path, c.path)
			}
		}
	}
	turn := "/api/v1/harness-frontend/codex/turns"

	// Walled sessions off in SemOS: administrators only, as before.
	e, g, _ := walledServer(t, true, false)
	withUser(t, user)
	refused(t, e, g, http.MethodPost, turn, `{"message":"hi","workspace_id":7}`, "admin access required")
	refused(t, e, g, http.MethodGet, "/api/v1/harness-frontend", "", "admin access required")

	// On in SemOS, but the gateway was started without walled mode.
	e, g, _ = walledServer(t, false, true)
	refused(t, e, g, http.MethodPost, turn, `{"message":"hi","workspace_id":7}`, "not walled off on this server yet (MID-20261202-")
	if rec := request(e, http.MethodGet, "/api/v1/harness-frontend", ""); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "codex") {
		t.Fatalf("harness list for a user, gateway unwalled: %d %s", rec.Code, rec.Body.String())
	}

	// Both walled: the user's server workspace works; no workspace, a host workspace or a server
	// workspace without a folder list do not; the default folder's skills stay for administrators.
	e, g, _ = walledServer(t, true, true)
	refused(t, e, g, http.MethodPost, turn, `{"message":"hi"}`, "choose one of your workspaces under Work in (MID-20261202-")
	refused(t, e, g, http.MethodGet, "/api/v1/harness-frontend/codex/sessions", "", "choose one of your workspaces")
	refused(t, e, g, http.MethodPost, turn, `{"message":"hi","workspace_id":8}`, "host workspace is for its administrator only (MID-20261202-")
	refused(t, e, g, http.MethodPost, turn, `{"message":"hi","workspace_id":9}`, "host workspace is for its administrator only")
	refused(t, e, g, http.MethodGet, "/api/v1/harness-frontend/codex/skills", "", "admin access required")
	if rec := request(e, http.MethodPost, turn, `{"message":"hi","workspace_id":7}`); rec.Code != http.StatusOK {
		t.Fatalf("walled turn: %d %s", rec.Code, rec.Body.String())
	}
	if rec := request(e, http.MethodGet, "/api/v1/harness-frontend", ""); !strings.Contains(rec.Body.String(), "codex") {
		t.Fatalf("harness list: %s", rec.Body.String())
	}
}

func TestStopWallsReachesOnlyWalledGateways(t *testing.T) {
	_, walled, registry := walledServer(t, true, true)
	_, unwalled, other := walledServer(t, false, true)
	logger := loggerutil.CreateDefaultLogger("20261202-907")
	for _, r := range []*Registry{registry, other} {
		r.StopWalls([]string{"/shared/Projects"}, logger)
	}
	deadline := time.Now().Add(3 * time.Second)
	var stops []wallCall
	for time.Now().Before(deadline) && len(stops) == 0 {
		time.Sleep(20 * time.Millisecond)
		walled.mu.Lock()
		for _, c := range walled.calls {
			if c.path == "/v1/walls/stop" {
				stops = append(stops, c)
			}
		}
		walled.mu.Unlock()
	}
	if len(stops) != 1 {
		t.Fatalf("walled gateway got %d stop calls", len(stops))
	}
	time.Sleep(100 * time.Millisecond)
	for _, c := range unwalled.taken() {
		if c.path == "/v1/walls/stop" {
			t.Fatal("an unwalled gateway was told to stop walls")
		}
	}
}

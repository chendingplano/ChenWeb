package harnessfrontend

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/labstack/echo/v4"
)

func TestVibeCodingPolicyEnforcement(t *testing.T) {
	isProd := false
	semosWalled := true
	var turnBodies []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "walled": true})
		case "/v1/turns":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			turnBodies = append(turnBodies, body)
			_, _ = io.WriteString(w, `{"type":"result","status":"completed","sessionId":"11111111-1111-1111-1111-111111111111"}`+"\n")
		default:
			_, _ = io.WriteString(w, `{"sessions":[]}`)
		}
	}))
	t.Cleanup(server.Close)

	registry := NewRegistry()
	if err := registry.Add(NewHost("claude-code", server.URL, "secret", server.Client())); err != nil {
		t.Fatal(err)
	}

	e := echo.New()
	RegisterRoutes(
		e.Group("/api/v1/harness-frontend"),
		NewHandler(registry).
			WithWorkspaces(wallWorkspaces{}).
			WithWalled(func() bool { return semosWalled }).
			WithProduction(func() bool { return isProd }),
	)

	turnURL := "/api/v1/harness-frontend/claude-code/turns"

	// 1. Authorized admin in non-production: allowed, runs in default repo workspace (cwd omitted).
	withUser(t, &ApiTypes.UserInfo{UserId: "admin-1", Admin: true})
	isProd = false
	rec := request(e, http.MethodGet, "/api/v1/harness-frontend", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET capabilities status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var caps struct {
		IsProduction bool `json:"is_production"`
		IsAdmin      bool `json:"is_admin"`
		CanVibeCode  bool `json:"can_vibe_code"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &caps); err != nil {
		t.Fatalf("decode capabilities: %v", err)
	}
	if caps.IsProduction || !caps.IsAdmin || !caps.CanVibeCode {
		t.Fatalf("unexpected dev admin capabilities: %+v", caps)
	}

	turnBodies = nil
	rec = request(e, http.MethodPost, turnURL, `{"message":"edit AppsDialog.svelte","workspace_id":7,"vibe_coding":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("dev admin vibe coding turn status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if len(turnBodies) != 1 {
		t.Fatalf("expected 1 gateway turn call, got %d", len(turnBodies))
	}
	if cwd, _ := turnBodies[0]["cwd"].(string); cwd != "" {
		t.Fatalf("expected empty cwd (gateway repo root) for dev admin vibe coding, got cwd=%q", cwd)
	}

	// 2. Production system: automatically rejects even an admin attempting vibe coding.
	isProd = true
	rec = request(e, http.MethodGet, "/api/v1/harness-frontend", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &caps); err != nil {
		t.Fatalf("decode prod capabilities: %v", err)
	}
	if !caps.IsProduction || !caps.IsAdmin || caps.CanVibeCode {
		t.Fatalf("unexpected prod admin capabilities: %+v", caps)
	}
	turnBodies = nil
	rec = request(e, http.MethodPost, turnURL, `{"message":"edit AppsDialog.svelte","vibe_coding":true}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("prod vibe coding status = %d, want 403; body = %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "production_code_modify_rejected") {
		t.Fatalf("expected production_code_modify_rejected, got %s", rec.Body.String())
	}
	if len(turnBodies) != 0 {
		t.Fatalf("gateway should not be called on prod rejection, got %d calls", len(turnBodies))
	}

	// 3. Non-admin user in non-production: rejected as unauthorized.
	isProd = false
	withUser(t, &ApiTypes.UserInfo{UserId: "u-1"})
	rec = request(e, http.MethodGet, "/api/v1/harness-frontend", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &caps); err != nil {
		t.Fatalf("decode user capabilities: %v", err)
	}
	if caps.IsProduction || caps.IsAdmin || caps.CanVibeCode {
		t.Fatalf("unexpected non-admin capabilities: %+v", caps)
	}
	turnBodies = nil
	rec = request(e, http.MethodPost, turnURL, `{"message":"edit AppsDialog.svelte","workspace_id":7,"vibe_coding":true}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin vibe coding status = %d, want 403; body = %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "code_modify_unauthorized") {
		t.Fatalf("expected code_modify_unauthorized, got %s", rec.Body.String())
	}
	if len(turnBodies) != 0 {
		t.Fatalf("gateway should not be called on unauthorized rejection, got %d calls", len(turnBodies))
	}
}

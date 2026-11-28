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

// A model of a third-party provider is the value "<provider>:<alias>". ChenWeb
// must send it to the gateway unchanged, relay the provider fields of the
// model list, and relay the gateway's refusal when a session is bound to
// another provider (both provider-table changes).
func TestProviderModelValuesPassThrough(t *testing.T) {
	for _, harnessName := range []string{"claude-code", "codex"} {
		t.Run(harnessName, func(t *testing.T) {
			var turnBody map[string]any
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v1/models":
					_, _ = io.WriteString(w, `{"models":[{"value":"default","displayName":"Default","description":""},{"value":"acme:fast","displayName":"Acme Fast","description":"","provider":"acme","plan":"Pay as you go"}],"anthropic":"ok"}`)
				case "/v1/turns":
					_ = json.NewDecoder(r.Body).Decode(&turnBody)
					if turnBody["sessionId"] != nil {
						w.WriteHeader(http.StatusConflict)
						_, _ = io.WriteString(w, `{"error":"This session runs on acme; a model of Anthropic cannot be used in it. Start a new session to use that model."}`)
						return
					}
					w.Header().Set("Content-Type", "application/x-ndjson")
					_, _ = io.WriteString(w, `{"type":"session","sessionId":"11111111-2222-3333-4444-555555555555","model":"acme:fast","cwd":"/work","permissionMode":"default","provider":"acme"}`+"\n")
					_, _ = io.WriteString(w, `{"type":"result","status":"completed","sessionId":"11111111-2222-3333-4444-555555555555"}`+"\n")
				}
			}))
			t.Cleanup(server.Close)
			registry := NewRegistry()
			if err := registry.Add(NewHost(harnessName, server.URL, "gateway-secret", server.Client())); err != nil {
				t.Fatal(err)
			}
			e := echo.New()
			RegisterRoutes(e.Group("/api/v1/harness-frontend"), NewHandler(registry))
			withUser(t, &ApiTypes.UserInfo{UserId: "admin", IsOwner: true})

			models := request(e, http.MethodGet, "/api/v1/harness-frontend/"+harnessName+"/models", "")
			for _, want := range []string{`"provider":"acme"`, `"plan":"Pay as you go"`, `"anthropic":"ok"`} {
				if !strings.Contains(models.Body.String(), want) {
					t.Fatalf("model list lost %s: %s", want, models.Body.String())
				}
			}

			turn := request(e, http.MethodPost, "/api/v1/harness-frontend/"+harnessName+"/turns", `{"message":"hi","model":"acme:fast"}`)
			if turn.Code != http.StatusOK || turnBody["model"] != "acme:fast" {
				t.Fatalf("status=%d model sent=%v", turn.Code, turnBody["model"])
			}
			if !strings.Contains(turn.Body.String(), `"provider":"acme"`) {
				t.Fatalf("session event lost the provider: %s", turn.Body.String())
			}

			refused := request(e, http.MethodPost, "/api/v1/harness-frontend/"+harnessName+"/turns", `{"message":"hi","session_id":"11111111-2222-3333-4444-555555555555","model":"default"}`)
			if refused.Code != http.StatusConflict || !strings.Contains(refused.Body.String(), "Start a new session") {
				t.Fatalf("refusal status=%d body=%s", refused.Code, refused.Body.String())
			}

		})
	}
}

package harnessproviders

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chendingplano/deepdoc/server/api/harnessfrontend"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/labstack/echo/v4"
)

type memoryStore struct {
	doc   Document
	saves int
}

func (s *memoryStore) Load(context.Context, string) (Document, error) {
	raw, _ := json.Marshal(s.doc)
	var d Document
	_ = json.Unmarshal(raw, &d)
	return d, nil
}
func (s *memoryStore) Save(_ context.Context, _ string, p []Provider, _ string) error {
	s.saves++
	s.doc = Document{Initialized: true, Providers: definitions(p)}
	return nil
}
func (s *memoryStore) SetSync(_ context.Context, _ string, status SyncStatus) error {
	s.doc.Sync = status
	return nil
}
func user(t *testing.T, admin bool) {
	old := EchoFactory.DefaultAuthenticator
	EchoFactory.DefaultAuthenticator = func(ApiTypes.RequestContext) (*ApiTypes.UserInfo, error) {
		return &ApiTypes.UserInfo{UserId: "test-user", Admin: admin}, nil
	}
	t.Cleanup(func() { EchoFactory.DefaultAuthenticator = old })
}
func request(e *echo.Echo, method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "/api/v1/harness-providers/codex"+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	e.ServeHTTP(w, r)
	return w
}
func setup(t *testing.T) (*echo.Echo, *memoryStore, *[]string) {
	t.Helper()
	store := &memoryStore{doc: Document{Initialized: true, Providers: []Provider{candidate()}}}
	calls := []string{}
	remote := []Provider{candidate()}
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{"api": "responses", "providers": remote, "checkAvailable": true})
		case strings.HasSuffix(r.URL.Path, "/check"):
			result := CheckResult{Passed: true, Date: "2026-11-28T12:00:00Z", ModelIDs: []string{"synthetic-fast"}, Endpoint: "https://example.invalid/v1"}
			remote[0].LastCheck = &result
			_ = json.NewEncoder(w).Encode(result)
		case strings.HasSuffix(r.URL.Path, "/key"):
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			_ = json.NewEncoder(w).Encode(map[string]any{"keySet": true, "keySetAt": "2026-11-28T12:00:00Z", "key": body["key"]})
		default:
			var table Table
			if json.NewDecoder(r.Body).Decode(&table) == nil && table.Providers != nil {
				remote = table.Providers
			}
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		}
	}))
	t.Cleanup(gateway.Close)
	registry := harnessfrontend.NewRegistry()
	_ = registry.Add(harnessfrontend.NewHost("codex", gateway.URL, "secret", gateway.Client()))
	e := echo.New()
	RegisterRoutes(e.Group("/api/v1/harness-providers"), NewHandler(store, registry))
	return e, store, &calls
}
func TestAdminOnly(t *testing.T) {
	e, store, calls := setup(t)
	user(t, false)
	for _, test := range []struct{ method, path, body string }{{"GET", "", ""}, {"PUT", "", `{"providers":[]}`}, {"POST", "/acme/check", `{}`}, {"PUT", "/acme/plans/payg/key", `{"key":"private-value"}`}, {"DELETE", "/acme/plans/payg/key", ""}} {
		if w := request(e, test.method, test.path, test.body); w.Code != 403 {
			t.Fatal(w.Code)
		}
	}
	if len(*calls) > 0 || store.saves > 0 {
		t.Fatal("nonadmin reached gateway or database")
	}
}
func TestKeyIsForwardedButNeverStoredOrReturned(t *testing.T) {
	e, store, _ := setup(t)
	user(t, true)
	w := request(e, "PUT", "/acme/plans/payg/key", `{"key":"private-value"}`)
	raw, _ := json.Marshal(store.doc)
	if w.Code != 200 || strings.Contains(w.Body.String(), "private-value") || strings.Contains(string(raw), "private-value") {
		t.Fatalf("key handling status=%d body=%s", w.Code, w.Body.String())
	}
	if store.doc.Providers[0].LastCheck != nil || store.doc.Providers[0].Enabled {
		t.Fatal("key edit did not invalidate provider")
	}
}
func TestCheckAndEnableLifecycle(t *testing.T) {
	e, store, _ := setup(t)
	user(t, true)
	p := candidate()
	p.Enabled = true
	p.LastCheck = &CheckResult{Passed: true}
	body, _ := json.Marshal(Table{[]Provider{p}})
	if w := request(e, "PUT", "", string(body)); w.Code != 409 {
		t.Fatalf("forged check accepted: %d %s", w.Code, w.Body.String())
	}
	if w := request(e, "POST", "/acme/check", `{}`); w.Code != 200 || strings.Contains(w.Body.String(), "Gateway check failed") {
		t.Fatal(w.Code, w.Body.String())
	}
	if store.doc.Providers[0].LastCheck == nil || !store.doc.Providers[0].LastCheck.Passed {
		t.Fatal("check not recorded")
	}
	if w := request(e, "PUT", "", string(body)); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if !store.doc.Providers[0].Enabled {
		t.Fatal("checked provider was not enabled")
	}
}
func TestOfflineIsReadOnlyAndCannotWrite(t *testing.T) {
	user(t, true)
	store := &memoryStore{doc: Document{Initialized: true, Providers: []Provider{candidate()}}}
	e := echo.New()
	RegisterRoutes(e.Group("/api/v1/harness-providers"), NewHandler(store, harnessfrontend.NewRegistry()))
	w := request(e, "GET", "", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"readOnly":true`) {
		t.Fatal(w.Code, w.Body.String())
	}
	p := Table{[]Provider{candidate()}}
	raw, _ := json.Marshal(p)
	if w := request(e, "PUT", "", string(raw)); w.Code != 503 || store.saves != 0 {
		t.Fatal("offline edit was saved")
	}
}
func TestImportPreservesExistingGatewayConfiguration(t *testing.T) {
	e, store, _ := setup(t)
	user(t, true)
	store.doc = Document{Providers: []Provider{{ID: "placeholder", Name: "Placeholder", API: "responses", Plans: []Plan{}, Models: []Model{}}}}
	w := request(e, "GET", "", "")
	if w.Code != 200 || !store.doc.Initialized || len(store.doc.Providers) != 2 {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestGatewayKeyInvalidationClearsStaleDatabaseCheck(t *testing.T) {
	e, store, _ := setup(t)
	user(t, true)
	store.doc.Providers[0].Enabled = true
	store.doc.Providers[0].LastCheck = &CheckResult{Passed: true}
	w := request(e, "GET", "", "")
	if w.Code != 200 || store.doc.Providers[0].Enabled || store.doc.Providers[0].LastCheck != nil {
		t.Fatalf("stale check retained: %d %s", w.Code, w.Body.String())
	}
}

func TestOldGatewayCheckDoesNotDisableAnExistingProvider(t *testing.T) {
	user(t, true)
	p := candidate()
	p.Enabled = true
	store := &memoryStore{doc: Document{Initialized: true, Providers: []Provider{p}}}
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"providers": []Provider{p}, "api": "responses"})
	}))
	defer gateway.Close()
	registry := harnessfrontend.NewRegistry()
	_ = registry.Add(harnessfrontend.NewHost("codex", gateway.URL, "secret", gateway.Client()))
	e := echo.New()
	RegisterRoutes(e.Group("/api/v1/harness-providers"), NewHandler(store, registry))
	w := request(e, "POST", "/acme/check", `{}`)
	if w.Code != 503 || store.saves != 0 || !store.doc.Providers[0].Enabled {
		t.Fatalf("unsupported check altered provider: %d %s", w.Code, w.Body.String())
	}
}

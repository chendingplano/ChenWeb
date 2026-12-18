package harnessfrontend

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chendingplano/deepdoc/server/api/harnessaccounts"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/labstack/echo/v4"
)

// guard is a SpendGuard that records what the relay gives it.
type guard struct {
	mu       sync.Mutex
	records  []SpendRecord
	stop     *SpendStop
	checkErr error
	checked  []string
}

func (g *guard) Check(_ context.Context, user, mode, kind, assistant string) (*SpendStop, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.checked = append(g.checked, user+"|"+mode+"|"+kind+"|"+assistant)
	return g.stop, g.checkErr
}
func (g *guard) Record(_ context.Context, r SpendRecord) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.records = append(g.records, r)
}
func (g *guard) count() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.records)
}

// costGateway streams a turn whose result carries a cost and tokens. The result arrives after pause.
func costGateway(t *testing.T, pause time.Duration, turnCalls *int) *Registry {
	t.Helper()
	var mu sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/turns" {
			_, _ = io.WriteString(w, `{"status":"ok"}`)
			return
		}
		mu.Lock()
		*turnCalls++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = io.WriteString(w, `{"type":"session","sessionId":"`+session+`","model":"model-x","cwd":"/work","permissionMode":"default"}`+"\n")
		_, _ = io.WriteString(w, `{"type":"text","text":"Hello"}`+"\n")
		w.(http.Flusher).Flush()
		time.Sleep(pause)
		_, _ = io.WriteString(w, `{"type":"result","status":"completed","sessionId":"`+session+`","costUsd":0.12,"usage":{"inputTokens":3000,"outputTokens":200,"cacheReadTokens":50,"cacheWriteTokens":7}}`+"\n")
	}))
	t.Cleanup(server.Close)
	registry := NewRegistry()
	if err := registry.Add(NewHost("claude-code", server.URL, "gateway-secret", server.Client())); err != nil {
		t.Fatal(err)
	}
	return registry
}

func spendServer(t *testing.T, g *guard, pause time.Duration) (*echo.Echo, *int) {
	t.Helper()
	t.Setenv("TEST_ACCOUNT_KEY", base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32))))
	accounts := harnessaccounts.NewService(&accountStore{modes: map[string]string{}, creds: map[string]harnessaccounts.Credential{}}, "TEST_ACCOUNT_KEY", []string{"claude-code"})
	ctx := context.Background()
	_ = accounts.SetMode(ctx, "own-user", "claude-code", harnessaccounts.ModeOwn)
	_ = accounts.SetCredential(ctx, "own-user", "claude-code", harnessaccounts.KindSubscription, "sub-token-1234")
	turnCalls := 0
	handler := NewHandler(costGateway(t, pause, &turnCalls)).WithAccounts(accounts).WithSpending(g)
	e := echo.New()
	RegisterRoutes(e.Group("/api/v1/harness-frontend"), handler)
	return e, &turnCalls
}

const spendTurns = "/api/v1/harness-frontend/claude-code/turns"

func TestTurnIsRecordedWithItsCostAndAccount(t *testing.T) {
	g := &guard{}
	e, _ := spendServer(t, g, 0)
	withUser(t, &ApiTypes.UserInfo{UserId: "new-user", Admin: true})
	if rec := request(e, http.MethodPost, spendTurns, `{"message":"hi"}`); rec.Code != http.StatusOK {
		t.Fatalf("turn: %d %s", rec.Code, rec.Body.String())
	}
	if g.count() != 1 {
		t.Fatalf("records: %d", g.count())
	}
	r := g.records[0]
	if r.User != "new-user" || r.Assistant != "claude-code" || r.AccountMode != "system" || r.CredentialKind != "" || r.Model != "model-x" || r.SessionID != session || r.Status != "completed" ||
		r.ReportedCostUSD != 0.12 || r.Input != 3000 || r.Output != 200 || r.CacheRead != 50 || r.CacheWrite != 7 {
		t.Fatalf("record: %+v", r)
	}
	withUser(t, &ApiTypes.UserInfo{UserId: "own-user", Admin: true})
	request(e, http.MethodPost, spendTurns, `{"message":"hi"}`)
	if own := g.records[1]; own.AccountMode != "own" || own.CredentialKind != "subscription" {
		t.Fatalf("own record: %+v", own)
	}
	if strings.Join(g.checked, ",") != "new-user|system||claude-code,own-user|own|subscription|claude-code" {
		t.Fatalf("checked: %v", g.checked)
	}
}

func TestReattachingDoesNotRecordAgain(t *testing.T) {
	g := &guard{}
	e, _ := fakeGatewayHandler(t, func(h *Handler) { h.WithSpending(g) })
	withUser(t, &ApiTypes.UserInfo{UserId: "u", Admin: true})
	if rec := request(e, http.MethodGet, "/api/v1/harness-frontend/claude-code/sessions/"+session+"/events?after=-1", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "again") {
		t.Fatalf("events: %d %s", rec.Code, rec.Body.String())
	}
	if g.count() != 0 {
		t.Fatalf("re-attaching recorded %d turns", g.count())
	}
}

func TestReachedLimitStopsTheTurnBeforeTheGateway(t *testing.T) {
	g := &guard{stop: &SpendStop{Code: "spending_limit_shared_5h", Message: "Your shared-key 5-hour spending limit is reached (MID-20261201-01)"}}
	e, turnCalls := spendServer(t, g, 0)
	withUser(t, &ApiTypes.UserInfo{UserId: "u", Admin: true})
	rec := request(e, http.MethodPost, spendTurns, `{"message":"hi"}`)
	if rec.Code != http.StatusTooManyRequests || !strings.Contains(rec.Body.String(), "spending_limit_shared_5h") || !strings.Contains(rec.Body.String(), "MID-20261201-01") {
		t.Fatalf("stop: %d %s", rec.Code, rec.Body.String())
	}
	if *turnCalls != 0 || g.count() != 0 {
		t.Fatalf("the gateway was called %d times and %d turns recorded", *turnCalls, g.count())
	}
}

func TestFailingCheckNeverBlocksATurn(t *testing.T) {
	g := &guard{checkErr: errors.New("database unavailable")}
	e, turnCalls := spendServer(t, g, 0)
	withUser(t, &ApiTypes.UserInfo{UserId: "u", Admin: true})
	if rec := request(e, http.MethodPost, spendTurns, `{"message":"hi"}`); rec.Code != http.StatusOK || *turnCalls != 1 {
		t.Fatalf("turn: %d, gateway calls %d", rec.Code, *turnCalls)
	}
}

// leavingWriter is a browser that goes away after the first events.
type leavingWriter struct {
	*httptest.ResponseRecorder
	left bool
}

func (w *leavingWriter) Write(b []byte) (int, error) {
	if w.left {
		return 0, errors.New("client gone")
	}
	if strings.Contains(string(b), "event: text") {
		w.left = true
	}
	return w.ResponseRecorder.Write(b)
}

func TestTurnIsRecordedWhenTheBrowserLeaves(t *testing.T) {
	g := &guard{}
	e, _ := spendServer(t, g, 150*time.Millisecond)
	withUser(t, &ApiTypes.UserInfo{UserId: "u", Admin: true})
	req := httptest.NewRequest(http.MethodPost, spendTurns, strings.NewReader(`{"message":"hi"}`))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	ctx, cancel := context.WithCancel(req.Context())
	req = req.WithContext(ctx)
	go func() { time.Sleep(50 * time.Millisecond); cancel() }() // the browser's request ends before the result
	e.ServeHTTP(&leavingWriter{ResponseRecorder: httptest.NewRecorder()}, req)
	if g.count() != 1 || g.records[0].ReportedCostUSD != 0.12 {
		t.Fatalf("records after the browser left: %d %+v", g.count(), g.records)
	}
}

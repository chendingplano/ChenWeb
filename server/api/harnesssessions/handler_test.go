package harnesssessions

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/chendingplano/deepdoc/server/api/harnessfrontend"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/labstack/echo/v4"
)

func withUser(t *testing.T, user *ApiTypes.UserInfo) {
	t.Helper()
	old := EchoFactory.DefaultAuthenticator
	EchoFactory.DefaultAuthenticator = func(ApiTypes.RequestContext) (*ApiTypes.UserInfo, error) { return user, nil }
	t.Cleanup(func() { EchoFactory.DefaultAuthenticator = old })
}

func admin(t *testing.T) { withUser(t, &ApiTypes.UserInfo{UserId: "admin", Roles: []string{"admin"}}) }

func newHandlerEcho(t *testing.T) (*echo.Echo, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	syncer := NewSyncer(db, harnessfrontend.NewRegistry(), 90)
	e := echo.New()
	RegisterRoutes(e.Group("/api/v1/harness-sessions"), NewHandler(func() *sql.DB { return db }, syncer, 90))
	return e, mock
}

func do(e *echo.Echo, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	}
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	return rec
}

func TestRoutesAreAdminOnly(t *testing.T) {
	e, mock := newHandlerEcho(t)
	withUser(t, &ApiTypes.UserInfo{UserId: "u", Roles: []string{"user"}})
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/harness-sessions"},
		{http.MethodGet, "/api/v1/harness-sessions?q=hello"},
		{http.MethodGet, "/api/v1/harness-sessions/status"},
		{http.MethodGet, "/api/v1/harness-sessions/pi/abc"},
		{http.MethodPost, "/api/v1/harness-sessions/sync"},
		{http.MethodDelete, "/api/v1/harness-sessions/pi/abc"},
	} {
		if rec := do(e, c.method, c.path, ""); rec.Code != http.StatusForbidden {
			t.Fatalf("%s %s status = %d, want 403", c.method, c.path, rec.Code)
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil { // no database access for a non-admin
		t.Fatal(err)
	}
}

func listColumns() []string {
	return []string{"harness_name", "session_id", "title", "first_prompt", "provider", "model_name", "directory", "turns", "message_count", "updated", "synced_at", "truncated", "total", "snippet", "message_index"}
}

func TestListReturnsSessionsAndSnippetParts(t *testing.T) {
	e, mock := newHandlerEcho(t)
	admin(t)
	mock.ExpectQuery(`FROM best b JOIN kb.harness_sessions s`).WithArgs("pi", "违约", "责任", 50, 0).WillReturnRows(
		sqlmock.NewRows(listColumns()).
			AddRow("pi", "s1", "合同", "合同", "deepseek", "deepseek:deepseek-v4-flash", "/work", 2, 5, int64(1700000000000), int64(1700000001000), false, 7, `检查<b>违约</b>责任 &lt;x&gt;`, 3).
			AddRow("pi", "s2", "t", "t", "", "", "/work", 0, 0, int64(1), int64(0), false, 7, "", -1))
	rec := do(e, http.MethodGet, "/api/v1/harness-sessions?harness=pi&q="+"%E8%BF%9D%E7%BA%A6+%E8%B4%A3%E4%BB%BB", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Sessions []SessionRow `json:"sessions"`
		Total    int          `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Total != 7 || len(out.Sessions) != 2 {
		t.Fatalf("out = %+v", out)
	}
	first := out.Sessions[0]
	if first.MessageIndex == nil || *first.MessageIndex != 3 || len(first.Snippet) != 3 || !first.Snippet[1].Hit || first.Snippet[2].Text != "责任 <x>" {
		t.Fatalf("first = %+v", first)
	}
	second := out.Sessions[1]
	if second.Provider != ProviderUnknown || second.MessageIndex != nil || second.Snippet != nil {
		t.Fatalf("second = %+v", second)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestListRejectsBadParameters(t *testing.T) {
	e, mock := newHandlerEcho(t)
	admin(t)
	for _, path := range []string{
		"/api/v1/harness-sessions?harness=Bad_Name",
		"/api/v1/harness-sessions?from=yesterday",
		"/api/v1/harness-sessions?to=2026-13-40",
	} {
		if rec := do(e, http.MethodGet, path, ""); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s status = %d, want 400", path, rec.Code)
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestListToDateIncludesTheWholeDay(t *testing.T) {
	e, mock := newHandlerEcho(t)
	admin(t)
	mock.ExpectQuery(`FROM kb.harness_sessions s`).WillReturnRows(sqlmock.NewRows(listColumns()))
	if rec := do(e, http.MethodGet, "/api/v1/harness-sessions?from=2026-11-01&to=2026-11-02", ""); rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	p := ListParams{}
	from, _ := parseDay("2026-11-01")
	to, _ := parseDay("2026-11-02")
	p.From, p.To = from, to.AddDate(0, 0, 1)
	if p.To.Day() != 3 {
		t.Fatalf("to = %v", p.To)
	}
}

func TestDetailReturnsMessages(t *testing.T) {
	e, mock := newHandlerEcho(t)
	admin(t)
	mock.ExpectQuery(`FROM kb.harness_sessions WHERE harness_name`).WithArgs("pi", "s1").WillReturnRows(
		sqlmock.NewRows([]string{"h", "id", "title", "fp", "provider", "model", "dir", "turns", "mc", "upd", "synced", "trunc"}).
			AddRow("pi", "s1", "Title", "fp", "", "", "/work", 1, 2, int64(1), int64(2), false))
	mock.ExpectQuery(`FROM kb.harness_messages`).WithArgs("pi", "s1").WillReturnRows(
		sqlmock.NewRows([]string{"message_index", "role", "message_json"}).
			AddRow(0, "user", []byte(`{"uuid":"u","role":"user","blocks":[{"type":"text","text":"hi"}]}`)))
	rec := do(e, http.MethodGet, "/api/v1/harness-sessions/pi/s1", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Session  SessionRow `json:"session"`
		Messages []struct {
			Index   int `json:"index"`
			Message struct {
				Blocks []struct{ Text string } `json:"blocks"`
			} `json:"message"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Session.Provider != ProviderUnknown || len(out.Messages) != 1 || out.Messages[0].Message.Blocks[0].Text != "hi" {
		t.Fatalf("out = %+v", out)
	}
}

func TestDetailNotFoundAndInvalid(t *testing.T) {
	e, mock := newHandlerEcho(t)
	admin(t)
	mock.ExpectQuery(`FROM kb.harness_sessions WHERE harness_name`).WillReturnError(sql.ErrNoRows)
	if rec := do(e, http.MethodGet, "/api/v1/harness-sessions/pi/missing", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d", rec.Code)
	}
	if rec := do(e, http.MethodGet, "/api/v1/harness-sessions/PI/x", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestDeleteRemovesFromIndexOnly(t *testing.T) {
	e, mock := newHandlerEcho(t)
	admin(t)
	mock.ExpectExec(`DELETE FROM kb.harness_sessions WHERE harness_name = \$1 AND session_id = \$2`).WithArgs("pi", "s1").WillReturnResult(sqlmock.NewResult(0, 1))
	if rec := do(e, http.MethodDelete, "/api/v1/harness-sessions/pi/s1", ""); rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	mock.ExpectExec(`DELETE FROM kb.harness_sessions`).WillReturnResult(sqlmock.NewResult(0, 0))
	if rec := do(e, http.MethodDelete, "/api/v1/harness-sessions/pi/s2", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d", rec.Code)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestSyncValidatesAndStarts(t *testing.T) {
	e, _ := newHandlerEcho(t)
	admin(t)
	if rec := do(e, http.MethodPost, "/api/v1/harness-sessions/sync", `{"harness":"nope"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d", rec.Code)
	}
	if rec := do(e, http.MethodPost, "/api/v1/harness-sessions/sync", `not json`); rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d", rec.Code)
	}
	if rec := do(e, http.MethodPost, "/api/v1/harness-sessions/sync", ``); rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestStatusMergesSyncStateAndIndexCounts(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	registry := harnessfrontend.NewRegistry()
	if err := registry.Add(harnessfrontend.NewHost("pi", "http://127.0.0.1:1", "s", nil)); err != nil {
		t.Fatal(err)
	}
	e := echo.New()
	RegisterRoutes(e.Group("/api/v1/harness-sessions"), NewHandler(func() *sql.DB { return db }, NewSyncer(db, registry, 90), 90))
	admin(t)
	mock.ExpectQuery(`GROUP BY harness_name`).WillReturnRows(sqlmock.NewRows([]string{"harness_name", "count", "ms"}).
		AddRow("chad", 1, int64(0)).AddRow("pi", 3, int64(5)))
	mock.ExpectQuery(`SELECT DISTINCT provider`).WillReturnRows(sqlmock.NewRows([]string{"provider"}).AddRow("deepseek").AddRow("unknown"))
	mock.ExpectQuery(`SELECT DISTINCT model_name`).WillReturnRows(sqlmock.NewRows([]string{"model_name"}).AddRow("deepseek:flash"))
	rec := do(e, http.MethodGet, "/api/v1/harness-sessions/status", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Harnesses []struct {
			Harness  string `json:"harness"`
			Sessions int    `json:"sessions"`
		} `json:"harnesses"`
		Retention int      `json:"retention_days"`
		Providers []string `json:"providers"`
		Models    []string `json:"models"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, h := range out.Harnesses {
		got[h.Harness] = h.Sessions
	}
	if len(out.Providers) != 2 || out.Providers[0] != "deepseek" || len(out.Models) != 1 {
		t.Fatalf("facets = %+v", out)
	}
	if got["pi"] != 3 || got["chad"] != 1 || out.Retention != 90 {
		t.Fatalf("out = %+v", out)
	}
}

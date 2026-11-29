package systemeventhandler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/labstack/echo/v4"
)

func TestParseQueryUsesPlaceholdersAndRepeatedValues(t *testing.T) {
	q, msg := parseQuery(url.Values{
		"category": {"process", "deployment"}, "service": {"doc-processor"}, "q": {"100%_done'; DROP TABLE x;--"},
		"since": {"2026-11-28T09:58:00Z"}, "page": {"3"}, "page_size": {"20"},
	})
	if msg != "" {
		t.Fatal(msg)
	}
	if q.page != 3 || q.pageSize != 20 {
		t.Fatalf("paging = %d/%d", q.page, q.pageSize)
	}
	if strings.Contains(q.where, "DROP") || strings.Contains(q.where, "doc-processor") {
		t.Fatalf("a value reached the SQL text: %s", q.where)
	}
	for _, want := range []string{"category IN ($1,$2)", "service IN ($3)", "message ILIKE $4", "occurred_at >= $5"} {
		if !strings.Contains(q.where, want) {
			t.Errorf("where %q lacks %q", q.where, want)
		}
	}
	if got := q.args[3]; got != `%100\%\_done'; DROP TABLE x;--%` {
		t.Errorf("LIKE wildcards in the text must be escaped, got %v", got)
	}
}

func TestParseQueryRejectsBadInput(t *testing.T) {
	for name, params := range map[string]url.Values{
		"page":      {"page": {"0"}},
		"page_size": {"page_size": {"x"}},
		"since":     {"since": {"yesterday"}},
		"until":     {"until": {"2026-11-28"}},
	} {
		if _, msg := parseQuery(params); msg == "" || !strings.Contains(msg, "(MID-20261129-") {
			t.Errorf("%s: want an error ending in a MID tag, got %q", name, msg)
		}
	}
	if q, _ := parseQuery(url.Values{"page_size": {"100000"}}); q.pageSize != maxPageSize {
		t.Errorf("page size must be capped at %d, got %d", maxPageSize, q.pageSize)
	}
}

func withUser(t *testing.T, user *ApiTypes.UserInfo) {
	t.Helper()
	old := EchoFactory.DefaultAuthenticator
	EchoFactory.DefaultAuthenticator = func(ApiTypes.RequestContext) (*ApiTypes.UserInfo, error) {
		if user == nil {
			return nil, http.ErrNoCookie
		}
		return user, nil
	}
	t.Cleanup(func() { EchoFactory.DefaultAuthenticator = old })
}

func TestListRequiresAnAdmin(t *testing.T) {
	for name, tc := range map[string]struct {
		user *ApiTypes.UserInfo
		code int
	}{
		"anonymous":  {nil, http.StatusUnauthorized},
		"plain user": {&ApiTypes.UserInfo{Email: "u@example.com"}, http.StatusForbidden},
	} {
		withUser(t, tc.user)
		rec := httptest.NewRecorder()
		c := echo.New().NewContext(httptest.NewRequest(http.MethodGet, "/", nil), rec)
		if err := List(c); err != nil || rec.Code != tc.code {
			t.Errorf("%s: status %d err %v, want %d", name, rec.Code, err, tc.code)
		}
		if !strings.Contains(rec.Body.String(), "(MID-20261129-") {
			t.Errorf("%s: body %s lacks a MID tag", name, rec.Body.String())
		}
	}
}

func TestListReturnsRowsNewestFirstWithTotal(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	old := ApiTypes.ProjectDBHandle
	ApiTypes.ProjectDBHandle = db
	t.Cleanup(func() { ApiTypes.ProjectDBHandle = old })
	withUser(t, &ApiTypes.UserInfo{Email: "a@example.com", Admin: true})

	at := time.Date(2026, 11, 28, 9, 58, 51, 0, time.UTC)
	mock.ExpectQuery(`SELECT COUNT\(\*\) FROM kb.system_events WHERE .*category IN \(\$1\)`).WithArgs("process").
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(2))
	mock.ExpectQuery(`ORDER BY occurred_at DESC, id DESC LIMIT \$2 OFFSET \$3`).WithArgs("process", 50, 0).
		WillReturnRows(sqlmock.NewRows([]string{"id", "occurred_at", "category", "event_type", "severity", "service", "host", "pid", "build_number", "message", "details"}).
			AddRow(9, at, "process", "restart_requested", "warning", "doc-processor", "h", 0, "", "restarted", `{"reason":"database_unavailable"}`))

	rec := httptest.NewRecorder()
	c := echo.New().NewContext(httptest.NewRequest(http.MethodGet, "/?category=process", nil), rec)
	if err := List(c); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("status %d err %v body %s", rec.Code, err, rec.Body.String())
	}
	var got listResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Total != 2 || len(got.Results) != 1 || got.Results[0].EventType != "restart_requested" || got.Results[0].OccurredAt != "2026-11-28T09:58:51Z" {
		t.Fatalf("response = %+v", got)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestFilterOptionsGroupsDistinctValues(t *testing.T) {
	db, mock, _ := sqlmock.New()
	defer db.Close()
	old := ApiTypes.ProjectDBHandle
	ApiTypes.ProjectDBHandle = db
	t.Cleanup(func() { ApiTypes.ProjectDBHandle = old })
	withUser(t, &ApiTypes.UserInfo{Email: "a@example.com", Admin: true})
	mock.ExpectQuery(`SELECT 'category'`).WillReturnRows(sqlmock.NewRows([]string{"k", "v"}).
		AddRow("category", "process").AddRow("event_type", "process_started").AddRow("service", "chenweb").AddRow("severity", "info"))
	rec := httptest.NewRecorder()
	c := echo.New().NewContext(httptest.NewRequest(http.MethodGet, "/", nil), rec)
	if err := FilterOptions(c); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("status %d err %v", rec.Code, err)
	}
	var got struct {
		Options map[string][]string `json:"options"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if got.Options["service"][0] != "chenweb" || got.Options["event_type"][0] != "process_started" {
		t.Fatalf("options = %+v", got.Options)
	}
}

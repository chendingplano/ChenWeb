package harnesssessions

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/chendingplano/deepdoc/server/api/harnessfrontend"
)

var fixedNow = time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)

// fakeGateway stands in for a harness gateway (protocol v1, list and history).
type fakeGateway struct {
	mu        sync.Mutex
	sessions  []map[string]any
	histories map[string][]string // session id -> raw JSON messages
	status    map[string]int      // session id -> forced history status
	down      bool
	listCalls int
	byCwd     map[string][]map[string]any // a workspace folder's sessions, by cwd
	walls     []string                    // "<cwd> <wall header>" of each list and history call
}

func (g *fakeGateway) handler(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.down {
		http.Error(w, "down", http.StatusServiceUnavailable)
		return
	}
	switch {
	case r.URL.Path == "/health":
		fmt.Fprint(w, `{"status":"ok","cwd":"/work"}`)
	case r.URL.Path == "/v1/sessions":
		g.listCalls++
		g.walls = append(g.walls, r.URL.Query().Get("cwd")+" "+r.Header.Get(harnessfrontend.WallHeader))
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		sessions := g.sessions
		if cwd := r.URL.Query().Get("cwd"); cwd != "" {
			sessions = g.byCwd[cwd]
		}
		end := min(offset+limit, len(sessions))
		page := []map[string]any{}
		if offset < len(sessions) {
			page = sessions[offset:end]
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"sessions": page})
	case strings.HasPrefix(r.URL.Path, "/v1/sessions/") && strings.HasSuffix(r.URL.Path, "/messages"):
		id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/sessions/"), "/messages")
		g.walls = append(g.walls, r.URL.Query().Get("cwd")+" "+r.Header.Get(harnessfrontend.WallHeader))
		if code := g.status[id]; code != 0 {
			http.Error(w, "forced", code)
			return
		}
		history, ok := g.histories[id]
		if !ok {
			http.NotFound(w, r)
			return
		}
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		msgs := []json.RawMessage{}
		if offset == 0 {
			for _, m := range history {
				msgs = append(msgs, json.RawMessage(m))
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"sessionId": id, "messages": msgs})
	default:
		http.NotFound(w, r)
	}
}

func session(id, title string, modified time.Time) map[string]any {
	return map[string]any{"sessionId": id, "title": title, "firstPrompt": title, "lastModified": modified.UnixMilli(), "live": false}
}

const userMsg = `{"uuid":"u1","role":"user","parentToolUseId":null,"blocks":[{"type":"text","text":"hello 你好"}]}`
const assistantMsg = `{"uuid":"a1","role":"assistant","parentToolUseId":null,"blocks":[{"type":"text","text":"hi"}]}`

func newTestSyncer(t *testing.T, gw *fakeGateway, retentionDays int) (*Syncer, sqlmock.Sqlmock) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(gw.handler))
	t.Cleanup(server.Close)
	registry := harnessfrontend.NewRegistry()
	if err := registry.Add(harnessfrontend.NewHost("pi", server.URL, "secret", nil)); err != nil {
		t.Fatal(err)
	}
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	s := NewSyncer(db, registry, retentionDays)
	s.now = func() time.Time { return fixedNow }
	return s, mock
}

func any12() []driver.Value {
	args := make([]driver.Value, 12)
	for i := range args {
		args[i] = sqlmock.AnyArg()
	}
	return args
}

func expectIndexed(mock sqlmock.Sqlmock, rows ...[]driver.Value) {
	r := sqlmock.NewRows([]string{"session_id", "ms", "missing_listings", "directory"})
	for _, row := range rows {
		if len(row) == 3 {
			row = append(row, "/work")
		}
		r.AddRow(row...)
	}
	mock.ExpectQuery(`SELECT session_id`).WithArgs("pi").WillReturnRows(r)
}

func expectSessionWrite(mock sqlmock.Sqlmock, id string, messages int) {
	mock.ExpectBegin()
	args := any12()
	args[0], args[1] = "pi", id
	mock.ExpectExec(`INSERT INTO kb.harness_sessions`).WithArgs(args...).WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec(`DELETE FROM kb.harness_messages`).WithArgs("pi", id).WillReturnResult(sqlmock.NewResult(0, 0))
	for i := 0; i < messages; i++ {
		mock.ExpectExec(`INSERT INTO kb.harness_messages`).WillReturnResult(sqlmock.NewResult(1, 1))
	}
	mock.ExpectCommit()
}

func expectReconcile(mock sqlmock.Sqlmock, stmts ...string) {
	mock.ExpectBegin()
	for _, s := range stmts {
		mock.ExpectExec(s).WillReturnResult(sqlmock.NewResult(0, 1))
	}
	mock.ExpectCommit()
}

func TestSyncHarnessIndexesNewSession(t *testing.T) {
	gw := &fakeGateway{
		sessions:  []map[string]any{session("s1", "First", fixedNow.Add(-time.Hour))},
		histories: map[string][]string{"s1": {userMsg, assistantMsg}},
	}
	s, mock := newTestSyncer(t, gw, 90)
	expectIndexed(mock)
	expectSessionWrite(mock, "s1", 2)
	expectReconcile(mock)
	if err := s.SyncHarness(context.Background(), "pi"); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
	st := s.Status()[0]
	if st.Synced != 1 || st.Listed != 1 || st.LastSuccess == nil || st.LastError != "" {
		t.Fatalf("status = %+v", st)
	}
}

func TestSyncHarnessSkipsUnchangedSession(t *testing.T) {
	modified := fixedNow.Add(-time.Hour)
	gw := &fakeGateway{sessions: []map[string]any{session("s1", "First", modified)}, histories: map[string][]string{"s1": {userMsg}}}
	s, mock := newTestSyncer(t, gw, 90)
	expectIndexed(mock, []driver.Value{"s1", modified.UnixMilli(), 0})
	expectReconcile(mock) // nothing to reset, nothing missing
	if err := s.SyncHarness(context.Background(), "pi"); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestSyncHarnessResyncsChangedSession(t *testing.T) {
	gw := &fakeGateway{sessions: []map[string]any{session("s1", "First", fixedNow.Add(-time.Minute))}, histories: map[string][]string{"s1": {userMsg, assistantMsg, userMsg}}}
	s, mock := newTestSyncer(t, gw, 90)
	expectIndexed(mock, []driver.Value{"s1", fixedNow.Add(-time.Hour).UnixMilli(), 0})
	expectSessionWrite(mock, "s1", 3)
	expectReconcile(mock)
	if err := s.SyncHarness(context.Background(), "pi"); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestSyncHarnessRemovesSessionAfterTwoMissingListings(t *testing.T) {
	gw := &fakeGateway{}
	s, mock := newTestSyncer(t, gw, 90)
	// "gone1" was missing once already, "gone2" never: only gone1 is removed now.
	expectIndexed(mock, []driver.Value{"gone1", int64(1), 1}, []driver.Value{"gone2", int64(1), 0})
	mock.ExpectBegin()
	mock.ExpectExec(`DELETE FROM kb.harness_sessions`).WithArgs("pi", "gone1").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`SET missing_listings = missing_listings \+ 1`).WithArgs("pi", "gone2").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	// Row order from a map is random, so accept either order.
	mock.MatchExpectationsInOrder(false)
	if err := s.SyncHarness(context.Background(), "pi"); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestSyncHarnessGatewayDownLeavesIndexAlone(t *testing.T) {
	gw := &fakeGateway{down: true}
	s, mock := newTestSyncer(t, gw, 90)
	err := s.SyncHarness(context.Background(), "pi")
	if err == nil || !strings.Contains(err.Error(), "pi") {
		t.Fatalf("err = %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil { // no query, no write, no delete
		t.Fatal(err)
	}
	if st := s.Status()[0]; st.LastError == "" || st.LastSuccess != nil {
		t.Fatalf("status = %+v", st)
	}
}

func TestSyncHarnessFailedSessionKeepsOldRowsAndOthersSync(t *testing.T) {
	gw := &fakeGateway{
		sessions:  []map[string]any{session("bad", "Bad", fixedNow.Add(-time.Minute)), session("good", "Good", fixedNow.Add(-2*time.Minute))},
		histories: map[string][]string{"bad": {userMsg}, "good": {userMsg}},
		status:    map[string]int{"bad": http.StatusInternalServerError},
	}
	s, mock := newTestSyncer(t, gw, 90)
	expectIndexed(mock, []driver.Value{"bad", int64(1), 0})
	expectSessionWrite(mock, "good", 1) // no transaction for "bad"
	expectReconcile(mock)               // "bad" is listed, so it is not counted missing
	if err := s.SyncHarness(context.Background(), "pi"); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
	if st := s.Status()[0]; st.Failed != 1 || st.Synced != 1 {
		t.Fatalf("status = %+v", st)
	}
}

func TestSyncHarnessSkipsSessionsOlderThanRetention(t *testing.T) {
	gw := &fakeGateway{
		sessions:  []map[string]any{session("old", "Old", fixedNow.Add(-91*24*time.Hour)), session("new", "New", fixedNow.Add(-24*time.Hour))},
		histories: map[string][]string{"old": {userMsg}, "new": {userMsg}},
	}
	s, mock := newTestSyncer(t, gw, 90)
	expectIndexed(mock)
	expectSessionWrite(mock, "new", 1) // "old" is never read or written
	expectReconcile(mock)
	if err := s.SyncHarness(context.Background(), "pi"); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestSyncHarnessZeroRetentionKeepsEverything(t *testing.T) {
	gw := &fakeGateway{sessions: []map[string]any{session("old", "Old", fixedNow.Add(-1000*24*time.Hour))}, histories: map[string][]string{"old": {userMsg}}}
	s, mock := newTestSyncer(t, gw, 0)
	expectIndexed(mock)
	expectSessionWrite(mock, "old", 1)
	expectReconcile(mock)
	if err := s.SyncHarness(context.Background(), "pi"); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestSyncHarnessRejectsOverlappingSync(t *testing.T) {
	gw := &fakeGateway{}
	s, _ := newTestSyncer(t, gw, 90)
	if _, ok := s.begin("pi"); !ok {
		t.Fatal("first begin refused")
	}
	if err := s.SyncHarness(context.Background(), "pi"); !errors.Is(err, ErrSyncRunning) {
		t.Fatalf("err = %v", err)
	}
}

func TestSyncHarnessUnknownHarness(t *testing.T) {
	s, _ := newTestSyncer(t, &fakeGateway{}, 90)
	if err := s.SyncHarness(context.Background(), "nope"); !errors.Is(err, ErrUnknownHarness) {
		t.Fatalf("err = %v", err)
	}
}

func TestSyncOneRecordsModelAndProvider(t *testing.T) {
	gw := &fakeGateway{sessions: []map[string]any{session("s1", "Chat", fixedNow)}, histories: map[string][]string{"s1": {userMsg, assistantMsg}}}
	s, mock := newTestSyncer(t, gw, 90)
	mock.ExpectBegin()
	args := any12()
	args[0], args[1], args[7], args[8] = "pi", "s1", "deepseek:deepseek-v4-flash", "deepseek"
	mock.ExpectExec(`INSERT INTO kb.harness_sessions`).WithArgs(args...).WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec(`DELETE FROM kb.harness_messages`).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec(`INSERT INTO kb.harness_messages`).WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec(`INSERT INTO kb.harness_messages`).WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()
	if err := s.SyncOne(context.Background(), "pi", "s1", "deepseek:deepseek-v4-flash", Folder{}); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestSyncOneGatewayHasNoSession(t *testing.T) {
	gw := &fakeGateway{}
	s, mock := newTestSyncer(t, gw, 90)
	if err := s.SyncOne(context.Background(), "pi", "missing", "", Folder{}); !errors.Is(err, errSessionGone) {
		t.Fatalf("err = %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestPurgeUsesRetentionCutoff(t *testing.T) {
	s, mock := newTestSyncer(t, &fakeGateway{}, 90)
	mock.ExpectExec(`DELETE FROM kb.harness_sessions`).WithArgs(fixedNow.Add(-90 * 24 * time.Hour)).WillReturnResult(sqlmock.NewResult(0, 3))
	removed, err := s.Purge(context.Background())
	if err != nil || removed != 3 {
		t.Fatalf("removed = %d, err = %v", removed, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestPurgeDisabledWhenRetentionZero(t *testing.T) {
	s, mock := newTestSyncer(t, &fakeGateway{}, 0)
	removed, err := s.Purge(context.Background())
	if err != nil || removed != 0 {
		t.Fatalf("removed = %d, err = %v", removed, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil { // no statement at all
		t.Fatal(err)
	}
}

func TestSyncHarnessCoversUsedWorkspaces(t *testing.T) {
	ws := "/srv/ws/u-1/ws-7"
	gw := &fakeGateway{
		sessions:  []map[string]any{session("d1", "Default", fixedNow.Add(-time.Hour))},
		byCwd:     map[string][]map[string]any{ws: {session("w1", "Pumps", fixedNow.Add(-time.Minute))}},
		histories: map[string][]string{"d1": {userMsg}, "w1": {userMsg, assistantMsg}},
	}
	s, mock := newTestSyncer(t, gw, 90)
	var asked []time.Time
	s.WithFolders(func(_ context.Context, since time.Time) ([]Folder, error) {
		asked = append(asked, since)
		return []Folder{{Cwd: ws, Wall: map[string]any{"user": "u-1", "workspace": 7}}}, nil
	})
	// "elsewhere" is a session of a workspace not listed this time: it is not counted missing.
	expectIndexed(mock, []driver.Value{"elsewhere", int64(1), 0, "/srv/ws/u-2/ws-9"})
	expectSessionWrite(mock, "d1", 1)
	mock.ExpectBegin()
	args := any12()
	args[0], args[1], args[6] = "pi", "w1", ws
	mock.ExpectExec(`INSERT INTO kb.harness_sessions`).WithArgs(args...).WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec(`DELETE FROM kb.harness_messages`).WithArgs("pi", "w1").WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec(`INSERT INTO kb.harness_messages`).WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec(`INSERT INTO kb.harness_messages`).WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()
	expectReconcile(mock)
	if err := s.SyncHarness(context.Background(), "pi"); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
	// The workspace's list and history calls carry its folder and folder list; the default folder's carry neither.
	withWall := 0
	for _, call := range gw.walls {
		if strings.HasPrefix(call, ws+" ") && len(call) > len(ws)+1 {
			withWall++
		} else if call != " " {
			t.Fatalf("unexpected call %q", call)
		}
	}
	if withWall != 3 { // the list, and the history read until an empty page
		t.Fatalf("workspace calls with a folder list = %d (%v)", withWall, gw.walls)
	}
	// The first sync looks back over the retention window, the next one only since the last success.
	if len(asked) != 1 || !asked[0].Equal(fixedNow.Add(-90*24*time.Hour)) {
		t.Fatalf("since = %v", asked)
	}
	if since := s.foldersSince(s.lastSuccess("pi")); !since.Equal(fixedNow.Add(-time.Hour)) {
		t.Fatalf("next since = %v", since)
	}
}

func TestSyncIncludesGatewayErrorDetail(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
			fmt.Fprint(w, `{"status":"ok","cwd":"/work"}`)
		case "/v1/sessions":
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"error":"Codex did not list its sessions","detail":"app-server wedged"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	registry := harnessfrontend.NewRegistry()
	if err := registry.Add(harnessfrontend.NewHost("codex", server.URL, "secret", nil)); err != nil {
		t.Fatal(err)
	}
	db, _, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := NewSyncer(db, registry, 90)
	err = s.SyncHarness(context.Background(), "codex")
	if err == nil || !strings.Contains(err.Error(), "codex gateway answered 502 to the session list: app-server wedged") {
		t.Fatalf("err = %v, want detail included", err)
	}
}

func TestAccountScopedGeminiIsExcludedFromSharedSessionSync(t *testing.T) {
	registry := harnessfrontend.NewRegistry()
	if err := registry.Add(harnessfrontend.NewHost("gemini", "http://localhost.invalid", "test", nil)); err != nil {
		t.Fatal(err)
	}
	s := NewSyncer(nil, registry, 90)
	ctx := context.Background()
	if len(s.Status()) != 0 || len(s.SyncAll(ctx)) != 0 {
		t.Fatal("private sessions must not be listed globally")
	}
	if err := s.SyncHarness(ctx, "gemini"); !errors.Is(err, ErrUnknownHarness) {
		t.Fatal(err)
	}
	if err := s.SyncOne(ctx, "gemini", "test", "", Folder{}); !errors.Is(err, ErrUnknownHarness) {
		t.Fatal(err)
	}
	if _, ok := registry.Get("gemini"); !ok {
		t.Fatal("Chat must retain its gateway")
	}
}

package harnessfrontend

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/labstack/echo/v4"
)

const session = "11111111-2222-3333-4444-555555555555"

func withUser(t *testing.T, user *ApiTypes.UserInfo) {
	t.Helper()
	old := EchoFactory.DefaultAuthenticator
	EchoFactory.DefaultAuthenticator = func(ApiTypes.RequestContext) (*ApiTypes.UserInfo, error) { return user, nil }
	t.Cleanup(func() { EchoFactory.DefaultAuthenticator = old })
}

type gatewayCall struct {
	method, path, auth string
	body               map[string]any
}

// fakeGateway speaks protocol v1 well enough to check what ChenWeb sends.
func fakeGateway(t *testing.T) (*echo.Echo, *[]gatewayCall) {
	t.Helper()
	return fakeGatewayHandler(t, nil)
}

func fakeGatewayHandler(t *testing.T, configure func(*Handler)) (*echo.Echo, *[]gatewayCall) {
	t.Helper()
	calls := &[]gatewayCall{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		call := gatewayCall{method: r.Method, path: r.URL.RequestURI(), auth: r.Header.Get("Authorization")}
		_ = json.NewDecoder(r.Body).Decode(&call.body)
		*calls = append(*calls, call)
		switch {
		case r.URL.Path == "/v1/turns" && call.body["sessionId"] == "99999999-2222-3333-4444-555555555555":
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":"session not found"}`)
		case r.URL.Path == "/v1/turns":
			w.Header().Set("Content-Type", "application/x-ndjson")
			_, _ = io.WriteString(w, `{"type":"session","sessionId":"`+session+`","model":"claude-opus-5-5","cwd":"/work","permissionMode":"default"}`+"\n")
			_, _ = io.WriteString(w, `{"type":"text","text":"Hello"}`+"\n")
			_, _ = io.WriteString(w, `{"type":"future_event","x":1}`+"\n")
			_, _ = io.WriteString(w, `{"type":"result","status":"completed","sessionId":"`+session+`"}`+"\n")
		case strings.HasSuffix(r.URL.Path, "/events"):
			w.Header().Set("Content-Type", "application/x-ndjson")
			_, _ = io.WriteString(w, `{"type":"text","text":"again"}`+"\n")
			_, _ = io.WriteString(w, `{"type":"result","status":"completed","sessionId":"`+session+`"}`+"\n")
		case r.URL.Path == "/v1/models":
			_, _ = io.WriteString(w, `{"models":[{"value":"sonnet","resolvedModel":"claude-sonnet-5-5","displayName":"Sonnet 5.5","description":"Efficient"}]}`)
		case r.URL.Path == "/v1/sessions":
			_, _ = io.WriteString(w, `{"sessions":[{"sessionId":"`+session+`","title":"Fix the build"}]}`)
		default:
			_, _ = io.WriteString(w, `{"status":"ok"}`)
		}
	}))
	t.Cleanup(server.Close)
	registry := NewRegistry()
	if err := registry.Add(NewHost("claude-code", server.URL, "gateway-secret", server.Client())); err != nil {
		t.Fatal(err)
	}
	e := echo.New()
	handler := NewHandler(registry)
	if configure != nil {
		configure(handler)
	}
	RegisterRoutes(e.Group("/api/v1/harness-frontend"), handler)
	return e, calls
}

func request(e *echo.Echo, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	}
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	return rec
}

func TestRoutesAreAdminOnly(t *testing.T) {
	e, calls := fakeGateway(t)
	withUser(t, &ApiTypes.UserInfo{UserId: "u", Roles: []string{"user"}})
	for _, path := range []string{"/api/v1/harness-frontend", "/api/v1/harness-frontend/claude-code/sessions"} {
		if rec := request(e, http.MethodGet, path, ""); rec.Code != http.StatusForbidden {
			t.Fatalf("%s status=%d", path, rec.Code)
		}
	}
	if rec := request(e, http.MethodPost, "/api/v1/harness-frontend/claude-code/turns", `{"message":"hi"}`); rec.Code != http.StatusForbidden || len(*calls) != 0 {
		t.Fatalf("turn status=%d gateway calls=%d", rec.Code, len(*calls))
	}
}

func TestTurnRelaysHarnessEventsAsSSE(t *testing.T) {
	e, calls := fakeGateway(t)
	withUser(t, &ApiTypes.UserInfo{UserId: "admin", Roles: []string{"admin"}})
	rec := request(e, http.MethodPost, "/api/v1/harness-frontend/claude-code/turns", `{"message":"hi","session_id":"`+session+`","permission_mode":"acceptEdits","model":"sonnet"}`)
	if rec.Code != http.StatusOK || rec.Header().Get(echo.HeaderContentType) != "text/event-stream; charset=utf-8" {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{"event: session\n", "event: text\ndata: {\"type\":\"text\",\"text\":\"Hello\"}\n\n", "event: result\n"} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q in %s", want, body)
		}
	}
	if strings.Contains(body, "future_event") {
		t.Fatal("unknown event type relayed")
	}
	// Event numbers count every gateway line, including the skipped unknown one.
	for _, want := range []string{"id: 0\nevent: session\n", "id: 1\nevent: text\n", "id: 3\nevent: result\n"} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q in %s", want, body)
		}
	}
	call := (*calls)[0]
	if call.path != "/v1/turns" || call.auth != "Bearer gateway-secret" || call.body["message"] != "hi" || call.body["sessionId"] != session || call.body["permissionMode"] != "acceptEdits" || call.body["model"] != "sonnet" {
		t.Fatalf("gateway call %+v", call)
	}
}

func TestTurnValidatesInputAndRelaysGatewayRefusal(t *testing.T) {
	e, calls := fakeGateway(t)
	withUser(t, &ApiTypes.UserInfo{UserId: "admin", IsOwner: true})
	for _, body := range []string{`{"message":""}`, `{"message":"hi","session_id":"../x"}`, `{"message":"hi","permission_mode":"bypassPermissions"}`, `{"message":"hi","extra":1}`, `{"message":"hi","model":"bad model!"}`} {
		if rec := request(e, http.MethodPost, "/api/v1/harness-frontend/claude-code/turns", body); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s status=%d", body, rec.Code)
		}
	}
	if len(*calls) != 0 {
		t.Fatal("invalid turn reached the gateway")
	}
	rec := request(e, http.MethodPost, "/api/v1/harness-frontend/claude-code/turns", `{"message":"hi","session_id":"99999999-2222-3333-4444-555555555555"}`)
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "session not found") {
		t.Fatalf("refusal status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := request(e, http.MethodGet, "/api/v1/harness-frontend/codex/sessions", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown harness status=%d", rec.Code)
	}
}

func TestSessionsInterruptAndDecisionsReachTheGateway(t *testing.T) {
	e, calls := fakeGateway(t)
	withUser(t, &ApiTypes.UserInfo{UserId: "admin", Admin: true})
	if rec := request(e, http.MethodGet, "/api/v1/harness-frontend/claude-code/models", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Sonnet 5.5") {
		t.Fatalf("models status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := request(e, http.MethodGet, "/api/v1/harness-frontend/claude-code/sessions?limit=5", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Fix the build") {
		t.Fatalf("sessions status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := request(e, http.MethodGet, "/api/v1/harness-frontend/claude-code/sessions/"+session+"/messages", ""); rec.Code != http.StatusOK {
		t.Fatalf("messages status=%d", rec.Code)
	}
	if rec := request(e, http.MethodPost, "/api/v1/harness-frontend/claude-code/sessions/"+session+"/interrupt", ""); rec.Code != http.StatusOK {
		t.Fatalf("interrupt status=%d", rec.Code)
	}
	decision := `{"behavior":"allow","updated_input":{"answers":{"Which DB?":"Postgres"}}}`
	if rec := request(e, http.MethodPost, "/api/v1/harness-frontend/claude-code/sessions/"+session+"/permissions/toolu_q1", decision); rec.Code != http.StatusOK {
		t.Fatalf("decision status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := request(e, http.MethodPost, "/api/v1/harness-frontend/claude-code/sessions/"+session+"/permissions/toolu_q1", `{"behavior":"maybe"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad decision status=%d", rec.Code)
	}
	paths := []string{}
	for _, call := range *calls {
		paths = append(paths, call.method+" "+call.path)
	}
	want := "GET /v1/models,GET /v1/sessions?limit=5&offset=0,GET /v1/sessions/" + session + "/messages?limit=200&offset=0,POST /v1/sessions/" + session + "/interrupt,POST /v1/sessions/" + session + "/permissions/toolu_q1"
	if strings.Join(paths, ",") != want {
		t.Fatalf("gateway paths\n got %s\nwant %s", strings.Join(paths, ","), want)
	}
	last := (*calls)[len(*calls)-1].body
	if last["behavior"] != "allow" || last["updatedInput"].(map[string]any)["answers"] == nil {
		t.Fatalf("decision body %v", last)
	}
}

func TestTurnEndHookGetsSessionAndModel(t *testing.T) {
	type ended struct{ harness, session, model string }
	var got []ended
	e, _ := fakeGatewayHandler(t, func(h *Handler) {
		h.WithTurnEnd(func(harness, session, model string, _ WorkspaceSession) {
			got = append(got, ended{harness, session, model})
		})
	})
	withUser(t, &ApiTypes.UserInfo{UserId: "admin", Roles: []string{"admin"}})

	request(e, http.MethodPost, "/api/v1/harness-frontend/claude-code/turns", `{"message":"hi"}`)
	if len(got) != 1 || got[0] != (ended{"claude-code", session, "claude-opus-5-5"}) {
		t.Fatalf("hook calls = %+v", got)
	}

	// A turn the gateway refuses never started, so there is nothing to index.
	request(e, http.MethodPost, "/api/v1/harness-frontend/claude-code/turns", `{"message":"hi","session_id":"99999999-2222-3333-4444-555555555555"}`)
	if len(got) != 1 {
		t.Fatalf("refused turn called the hook: %+v", got)
	}
}

func TestEventsAttachAgainAfterTheLastEventTheBrowserSaw(t *testing.T) {
	e, calls := fakeGateway(t)
	withUser(t, &ApiTypes.UserInfo{UserId: "admin", Roles: []string{"admin"}})
	rec := request(e, http.MethodGet, "/api/v1/harness-frontend/claude-code/sessions/"+session+"/events?after=4", "")
	if rec.Code != http.StatusOK || rec.Header().Get(echo.HeaderContentType) != "text/event-stream; charset=utf-8" {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{"id: 5\nevent: text\ndata: {\"type\":\"text\",\"text\":\"again\"}\n\n", "id: 6\nevent: result\n"} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q in %s", want, body)
		}
	}
	if call := (*calls)[0]; call.method != http.MethodGet || call.path != "/v1/sessions/"+session+"/events?after=4" || call.auth != "Bearer gateway-secret" {
		t.Fatalf("gateway call %+v", call)
	}
}

func TestEventsRejectsBadInputWithALoc(t *testing.T) {
	e, calls := fakeGateway(t)
	withUser(t, &ApiTypes.UserInfo{UserId: "admin", Roles: []string{"admin"}})
	for path, loc := range map[string]string{
		"/api/v1/harness-frontend/claude-code/sessions/not-a-uuid/events":               "(MID-20261128-78)",
		"/api/v1/harness-frontend/claude-code/sessions/" + session + "/events?after=x":  "(MID-20261128-85)",
		"/api/v1/harness-frontend/claude-code/sessions/" + session + "/events?after=-2": "(MID-20261128-85)",
	} {
		rec := request(e, http.MethodGet, path, "")
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), loc) {
			t.Fatalf("%s status=%d body=%s", path, rec.Code, rec.Body.String())
		}
	}
	if len(*calls) != 0 {
		t.Fatal("invalid request reached the gateway")
	}
}

// refusal is a resolver refusal with a status, as the file service returns.
type refusal struct {
	Code   string `json:"code"`
	Msg    string `json:"error"`
	status int
}

func (r *refusal) Error() string   { return r.Msg }
func (r *refusal) HTTPStatus() int { return r.status }

type fakeWorkspaces struct{}

func (fakeWorkspaces) ResolveWorkspace(ctx context.Context, user *ApiTypes.UserInfo, id int64) (WorkspaceSession, error) {
	if id == 7 && user.UserId == "admin-1" {
		return WorkspaceSession{Cwd: "/files/workspaces/admin-1/ws-7", Instructions: "SemOS guidance", Server: true}, nil
	}
	return WorkspaceSession{}, &refusal{Code: "not_found", Msg: "This workspace does not exist (MID-20261130-01)", status: http.StatusNotFound}
}

func TestWorkspaceFolderReachesTheGateway(t *testing.T) {
	withUser(t, &ApiTypes.UserInfo{UserId: "admin-1", Admin: true})
	e, calls := fakeGatewayHandler(t, func(h *Handler) { h.WithWorkspaces(fakeWorkspaces{}) })
	rec := request(e, http.MethodPost, "/api/v1/harness-frontend/claude-code/turns", `{"message":"hi","workspace_id":7}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("turn: %d %s", rec.Code, rec.Body.String())
	}
	turn := (*calls)[len(*calls)-1]
	if turn.body["cwd"] != "/files/workspaces/admin-1/ws-7" || turn.body["instructions"] != "SemOS guidance" {
		t.Fatalf("turn sent %v", turn.body)
	}
	request(e, http.MethodGet, "/api/v1/harness-frontend/claude-code/sessions?workspace_id=7", "")
	if got := (*calls)[len(*calls)-1].path; !strings.Contains(got, "cwd=%2Ffiles%2Fworkspaces%2Fadmin-1%2Fws-7") {
		t.Fatalf("session list path = %s", got)
	}
	request(e, http.MethodPost, "/api/v1/harness-frontend/claude-code/sessions/"+session+"/interrupt?workspace_id=7", "")
	if got := (*calls)[len(*calls)-1].path; !strings.Contains(got, "/interrupt?cwd=") {
		t.Fatalf("interrupt path = %s", got)
	}
	// Someone else's workspace: refused here, nothing sent to the gateway.
	before := len(*calls)
	rec = request(e, http.MethodPost, "/api/v1/harness-frontend/claude-code/turns", `{"message":"hi","workspace_id":8}`)
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "not_found") || len(*calls) != before {
		t.Fatalf("other workspace: %d %s, calls %d->%d", rec.Code, rec.Body.String(), before, len(*calls))
	}
	rec = request(e, http.MethodGet, "/api/v1/harness-frontend/claude-code/sessions?workspace_id=abc", "")
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "MID-20261130-") {
		t.Fatalf("bad workspace id: %d %s", rec.Code, rec.Body.String())
	}
	// Without a workspace the gateway's default folder is used.
	request(e, http.MethodPost, "/api/v1/harness-frontend/claude-code/turns", `{"message":"hi"}`)
	if body := (*calls)[len(*calls)-1].body; body["cwd"] != nil || body["instructions"] != nil {
		t.Fatalf("default turn sent %v", body)
	}
}

func TestTurnPassesAPictureAndRefusesBadOnes(t *testing.T) {
	e, calls := fakeGateway(t)
	withUser(t, &ApiTypes.UserInfo{UserId: "admin", Roles: []string{"admin"}})
	for _, body := range []string{
		`{"message":"hi","image":{"media_type":"image/gif","data":"QUJD"}}`,
		`{"message":"hi","image":{"media_type":"image/png","data":""}}`,
		`{"message":"hi","image":{"media_type":"image/png","data":"not base64!"}}`,
		`{"message":"hi","image":{"media_type":"image/png","data":"` + strings.Repeat("A", MaxTurnImageBase64+4) + `"}}`,
	} {
		if rec := request(e, http.MethodPost, "/api/v1/harness-frontend/claude-code/turns", body); rec.Code != http.StatusBadRequest {
			t.Fatalf("%.80s status=%d", body, rec.Code)
		}
	}
	if len(*calls) != 0 {
		t.Fatal("a turn with a bad picture reached the gateway")
	}
	rec := request(e, http.MethodPost, "/api/v1/harness-frontend/claude-code/turns", `{"message":"look","image":{"media_type":"image/jpeg","data":"QUJD"}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	image, _ := (*calls)[0].body["image"].(map[string]any)
	if image["mediaType"] != "image/jpeg" || image["data"] != "QUJD" {
		t.Fatalf("gateway got image %v", (*calls)[0].body["image"])
	}
	rec = request(e, http.MethodPost, "/api/v1/harness-frontend/claude-code/turns", `{"message":"no picture"}`)
	if _, has := (*calls)[1].body["image"]; rec.Code != http.StatusOK || has {
		t.Fatalf("status=%d, picture sent without one: %v", rec.Code, (*calls)[1].body)
	}
}

func TestPageActionAnswersReachTheGatewayAndEventsAreRelayed(t *testing.T) {
	e, calls := fakeGateway(t)
	withUser(t, &ApiTypes.UserInfo{UserId: "admin", Roles: []string{"admin"}})
	path := "/api/v1/harness-frontend/claude-code/sessions/" + session + "/page-actions/0f8b2c1e-1111-2222-3333-444444444444"
	for _, body := range []string{`{"message":"x"}`, `{"ok":"yes","message":"x"}`, `{"ok":true,"message":"x","extra":1}`, `{"ok":true,"message":"` + strings.Repeat("x", 2001) + `"}`} {
		if rec := request(e, http.MethodPost, path, body); rec.Code != http.StatusBadRequest {
			t.Fatalf("%.60s status=%d", body, rec.Code)
		}
	}
	if rec := request(e, http.MethodPost, "/api/v1/harness-frontend/claude-code/sessions/"+session+"/page-actions/bad%20id", `{"ok":true,"message":"x"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad request id status=%d", rec.Code)
	}
	if len(*calls) != 0 {
		t.Fatal("an invalid answer reached the gateway")
	}
	if rec := request(e, http.MethodPost, path, `{"ok":true,"message":"Opened agent doc 20261125-01-devdoc"}`); rec.Code != http.StatusOK {
		t.Fatalf("answer status=%d body=%s", rec.Code, rec.Body.String())
	}
	call := (*calls)[0]
	if call.method != http.MethodPost || call.path != "/v1/sessions/"+session+"/page-actions/0f8b2c1e-1111-2222-3333-444444444444" || call.body["ok"] != true || call.body["message"] != "Opened agent doc 20261125-01-devdoc" {
		t.Fatalf("gateway call %+v", call)
	}
	if !slices.Contains(eventTypes, "page_action") {
		t.Fatal("page_action events are not relayed to the browser")
	}
}

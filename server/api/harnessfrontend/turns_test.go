package harnessfrontend

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"

	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/labstack/echo/v4"
)

func TestWrittenPaths(t *testing.T) {
	cases := []struct {
		name, input, cwd string
		want             []string
	}{
		{"Write", `{"file_path":"/w/a.md","content":"x"}`, "/w", []string{"/w/a.md"}},
		{"NotebookEdit", `{"notebook_path":"n.ipynb"}`, "/w", []string{"/w/n.ipynb"}},
		{"edit", `{"path":"sub/../b.md"}`, "/w", []string{"/w/b.md"}},
		{"Edit", `{"path":"/w/a.md, /w/b.md","changes":[{"path":"/w/a.md"},{"path":"/w/b.md"}]}`, "/w", []string{"/w/a.md", "/w/b.md"}},
		{"Read", `{"file_path":"/w/a.md"}`, "/w", nil},
		{"Bash", `{"command":"echo x > a.md"}`, "/w", nil},
		{"write", `{"path":"relative.md"}`, "", []string{}},
	}
	for _, c := range cases {
		got := writtenPaths(c.name, json.RawMessage(c.input), c.cwd)
		if len(got) == 0 && len(c.want) == 0 {
			continue
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s %s: got %v, want %v", c.name, c.input, got, c.want)
		}
	}
}

type fakeTracker struct {
	mu    sync.Mutex
	log   []string
	paths []string
}

type fakeTrackedTurn struct{ t *fakeTracker }

func (f *fakeTracker) StartTurn(_ context.Context, user *ApiTypes.UserInfo, assistant, cwd string) TrackedTurn {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.log = append(f.log, "start "+user.UserId+" "+assistant+" "+cwd)
	return fakeTrackedTurn{f}
}

func (ft fakeTrackedTurn) SetSession(id string) {
	ft.t.mu.Lock()
	defer ft.t.mu.Unlock()
	ft.t.log = append(ft.t.log, "session "+id)
}

func (ft fakeTrackedTurn) Wrote(paths []string) {
	ft.t.mu.Lock()
	defer ft.t.mu.Unlock()
	ft.t.paths = append(ft.t.paths, paths...)
}

func (ft fakeTrackedTurn) End() {
	ft.t.mu.Lock()
	defer ft.t.mu.Unlock()
	ft.t.log = append(ft.t.log, "end")
}

// trackingWorkspaces resolves workspace 7 and follows turns.
type trackingWorkspaces struct{ *fakeTracker }

func (trackingWorkspaces) ResolveWorkspace(context.Context, *ApiTypes.UserInfo, int64) (WorkspaceSession, error) {
	return WorkspaceSession{Cwd: "/ws/7", Server: true}, nil
}

// A turn's session and the files its write tools name reach the turn tracker, and the turn ends.
func TestTurnTrackerHearsSessionAndWrites(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = io.WriteString(w, `{"type":"session","sessionId":"`+session+`","model":"m"}`+"\n")
		_, _ = io.WriteString(w, `{"type":"tool_use","id":"t1","name":"Write","input":{"file_path":"notes/plan.md","content":"x"}}`+"\n")
		_, _ = io.WriteString(w, `{"type":"tool_use","id":"t2","name":"Read","input":{"file_path":"/ws/7/other.md"}}`+"\n")
		_, _ = io.WriteString(w, `{"type":"result","status":"completed","sessionId":"`+session+`"}`+"\n")
	}))
	t.Cleanup(server.Close)
	registry := NewRegistry()
	if err := registry.Add(NewHost("claude-code", server.URL, "secret", server.Client())); err != nil {
		t.Fatal(err)
	}
	tracker := &fakeTracker{}
	e := echo.New()
	RegisterRoutes(e.Group("/api/v1/harness-frontend"), NewHandler(registry).WithWorkspaces(trackingWorkspaces{tracker}))
	withUser(t, &ApiTypes.UserInfo{UserId: "admin-1", Admin: true})
	if rec := request(e, http.MethodPost, "/api/v1/harness-frontend/claude-code/turns", `{"message":"hi","workspace_id":7}`); rec.Code != http.StatusOK {
		t.Fatalf("turn: %d %s", rec.Code, rec.Body.String())
	}
	want := []string{"start admin-1 claude-code /ws/7", "session ", "session " + session, "end"}
	if !reflect.DeepEqual(tracker.log, want) {
		t.Fatalf("tracker log = %q, want %q", tracker.log, want)
	}
	if !reflect.DeepEqual(tracker.paths, []string{"/ws/7/notes/plan.md"}) {
		t.Fatalf("writes = %v", tracker.paths)
	}
}

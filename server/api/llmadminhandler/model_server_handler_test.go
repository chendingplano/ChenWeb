package llmadminhandler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/labstack/echo/v4"
)

func TestTaskForPort(t *testing.T) {
	dir := t.TempDir()
	content := `[tasks.serve-first]
run = "llama-server --port 12345"
[tasks.serve-second]
run = "PORT=23456\nllama-server --port $PORT"
[tasks.stop-first]
run = "PORT=12345"
`
	if err := os.WriteFile(filepath.Join(dir, "mise.toml"), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ port, want string }{{"12345", "serve-first"}, {"23456", "serve-second"}} {
		got, err := taskForPort(dir, tc.port)
		if err != nil || got != tc.want {
			t.Fatalf("port %s: got %q, %v", tc.port, got, err)
		}
	}
	if _, err := taskForPort(dir, "34567"); err == nil {
		t.Fatal("accepted unknown port")
	}
}

func TestLocalServerAddress(t *testing.T) {
	for _, tc := range []struct {
		address string
		valid   bool
	}{
		{"http://127.0.0.1:1234", true}, {"http://localhost:1234", true},
		{"http://example.com:1234", false}, {"http://127.0.0.1", false}, {"https://localhost:1234", false},
	} {
		_, err := localServerAddress(ApiTypes.LLMModelDef{BaseURL: tc.address})
		if (err == nil) != tc.valid {
			t.Fatalf("%q: %v", tc.address, err)
		}
	}
}

func TestStreamModelChat(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"Thinking\"}}]}\n\ndata: {\"choices\":[{\"delta\":{\"content\":\"Hello\"}}]}\n\ndata: {\"choices\":[{\"delta\":{\"content\":\" world\"}}]}\n\ndata: [DONE]\n\n")
	}))
	defer upstream.Close()
	path := filepath.Join(t.TempDir(), "models.toml")
	config := fmt.Sprintf("[demo]\nhost='llama.cpp'\nmodel_type='llm'\nmodel_name='test-model'\nbase_url='%s'\napi_key='local'\n", upstream.URL)
	if err := os.WriteFile(path, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CHENWEB_MODELS_TOML", path)
	previous := EchoFactory.DefaultAuthenticator
	EchoFactory.DefaultAuthenticator = func(ApiTypes.RequestContext) (*ApiTypes.UserInfo, error) {
		return &ApiTypes.UserInfo{UserId: "test-admin", Admin: true}, nil
	}
	t.Cleanup(func() { EchoFactory.DefaultAuthenticator = previous })
	e := echo.New()
	e.POST("/chat", StreamModelChat)
	req := httptest.NewRequest(http.MethodPost, "/chat", strings.NewReader(`{"model_key":"demo","messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	response := httptest.NewRecorder()
	e.ServeHTTP(response, req)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"reasoning":"Thinking"`) || !strings.Contains(response.Body.String(), `"delta":"Hello"`) || !strings.Contains(response.Body.String(), `"delta":" world"`) {
		t.Fatalf("status %d, body %s", response.Code, response.Body.String())
	}
	if !response.Flushed {
		t.Fatal("response was not flushed")
	}
}

func TestStreamParagraphDistances(t *testing.T) {
	calls := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		vector := make([]float64, 768)
		vector[(calls-1)%2] = 1
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"index": 0, "embedding": vector}}})
	}))
	defer upstream.Close()
	path := filepath.Join(t.TempDir(), "models.toml")
	config := fmt.Sprintf("[demo]\nhost='llama.cpp'\nmodel_type='embedding'\nmodel_name='test-model'\ndimension=768\nbase_url='%s'\napi_key='local'\n", upstream.URL)
	if err := os.WriteFile(path, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CHENWEB_MODELS_TOML", path)
	previous := EchoFactory.DefaultAuthenticator
	EchoFactory.DefaultAuthenticator = func(ApiTypes.RequestContext) (*ApiTypes.UserInfo, error) {
		return &ApiTypes.UserInfo{UserId: "test-admin", Admin: true}, nil
	}
	t.Cleanup(func() { EchoFactory.DefaultAuthenticator = previous })
	e := echo.New()
	e.POST("/compare", StreamParagraphDistances)
	req := httptest.NewRequest(http.MethodPost, "/compare", strings.NewReader(`{"model_key":"demo","paragraphs":["first","second","third"]}`))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	response := httptest.NewRecorder()
	e.ServeHTTP(response, req)
	if response.Code != http.StatusOK || calls != 3 || !strings.Contains(response.Body.String(), `"first":1,"second":2,"distance":1`) || !strings.Contains(response.Body.String(), `"first":1,"second":3,"distance":0`) || !response.Flushed {
		t.Fatalf("status %d, calls %d, body %s", response.Code, calls, response.Body.String())
	}
}

func TestRestartStartsMatchingTaskWhenStopped(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "mise.toml"), []byte("[tasks.serve-demo]\nrun = 'llama-server --port 12345'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	marker := filepath.Join(bin, "called")
	if err := os.WriteFile(filepath.Join(bin, "lsof"), []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "mise"), []byte("#!/bin/sh\nprintf '%s %s' \"$1\" \"$2\" > \"$MODEL_TEST_MARKER\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("MODEL_TEST_MARKER", marker)
	t.Setenv("LLAMA_CPP_DIR", dir)
	path := filepath.Join(t.TempDir(), "models.toml")
	if err := os.WriteFile(path, []byte("[demo]\nhost='llama.cpp'\nbase_url='http://127.0.0.1:12345'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CHENWEB_MODELS_TOML", path)
	previous := EchoFactory.DefaultAuthenticator
	EchoFactory.DefaultAuthenticator = func(ApiTypes.RequestContext) (*ApiTypes.UserInfo, error) {
		return &ApiTypes.UserInfo{UserId: "test-admin", Admin: true}, nil
	}
	t.Cleanup(func() { EchoFactory.DefaultAuthenticator = previous })
	e := echo.New()
	e.POST("/server/:key/restart", RestartModelServer)
	response := httptest.NewRecorder()
	e.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/server/demo/restart", nil))
	output, err := os.ReadFile(marker)
	if response.Code != http.StatusOK || err != nil || string(output) != "run serve-demo" {
		t.Fatalf("status %d, marker %q, error %v; response %s", response.Code, output, err, response.Body.String())
	}
}

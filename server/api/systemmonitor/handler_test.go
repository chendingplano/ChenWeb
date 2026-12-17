package systemmonitor

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadTailBoundedAndMissing(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "app.log")
	if err := os.WriteFile(p, []byte(strings.Repeat("x", 100)+"\nlast line\n"), 0600); err != nil {
		t.Fatal(err)
	}
	got, truncated, err := readTail(p, 20)
	if err != nil || !truncated || got != "last line\n" {
		t.Fatalf("got %q, %v, %v", got, truncated, err)
	}
	_, _, err = readTail(filepath.Join(dir, "missing"), 20)
	if !os.IsNotExist(err) {
		t.Fatalf("missing file: %v", err)
	}
}

func TestSourcePathUsesConfiguredRotatingFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DOC_PROCESSOR_LOG_DIR", dir)
	p := filepath.Join(dir, "log_00")
	if err := os.WriteFile(p, []byte("first"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := sourcePath(source{id: "doc-processor", env: "DOC_PROCESSOR_LOG_DIR", fallback: "doc-processor", directory: true}); got != p {
		t.Fatalf("got %q, want %q", got, p)
	}
}

func TestSelectSources(t *testing.T) {
	t.Setenv("CLICKHOUSE_HOST", "")
	t.Setenv("CLICKHOUSE_HTTP_URL", "")
	all, ok := selectSources("")
	if !ok || len(all) != len(sources) {
		t.Fatalf("all sources: %d, %v", len(all), ok)
	}
	one, ok := selectSources("nats")
	if !ok || len(one) != 1 || one[0].id != "nats" {
		t.Fatalf("nats: %v, %v", one, ok)
	}
	if _, ok := selectSources("nope"); ok {
		t.Fatal("unknown source accepted")
	}
}

func TestClickHouseSourceConditionalAndHealthSummary(t *testing.T) {
	t.Setenv("CLICKHOUSE_HOST", "")
	t.Setenv("CLICKHOUSE_HTTP_URL", "")
	if _, ok := selectSources("clickhouse"); ok {
		t.Fatal("unconfigured ClickHouse exposed")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, password, ok := r.BasicAuth()
		if !ok || user != "admin" || password != "test-password" {
			t.Error("missing credentials")
		}
		fmt.Fprintln(w, `{"version":"26.3.test","uptime":10}`)
	}))
	defer server.Close()
	t.Setenv("CLICKHOUSE_HTTP_URL", server.URL)
	t.Setenv("CLICKHOUSE_USERNAME", "admin")
	t.Setenv("CLICKHOUSE_PASSWORD", "test-password")
	selected, ok := selectSources("clickhouse")
	if !ok || len(selected) != 1 {
		t.Fatal("configured source missing")
	}
	all, ok := selectSources("")
	if !ok || len(all) != len(sources)+1 {
		t.Fatal("configured source missing from all")
	}
	rows := ListSummaries(context.Background(), nil)
	found := false
	for _, row := range rows {
		if row.ID == "clickhouse" {
			found = true
			if !row.Healthy || row.Health == nil || row.Health.Version != "26.3.test" {
				t.Fatalf("wrong summary: %+v", row)
			}
		}
	}
	if !found {
		t.Fatal("missing summary")
	}
}

func TestGeminiMonitorHealth(t *testing.T) {
	t.Setenv("GEMINI_GATEWAY_SECRET", "test")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" || r.Header.Get("Authorization") != "Bearer test" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		fmt.Fprint(w, `{"status":"ok","harness":"gemini"}`)
	}))
	defer server.Close()
	t.Setenv("GEMINI_GATEWAY_URL", server.URL)
	if h := geminiGatewayHealth(context.Background()); !h.OK || h.Stopped {
		t.Fatal(h)
	}
	t.Setenv("GEMINI_GATEWAY_SECRET", "wrong")
	if h := geminiGatewayHealth(context.Background()); h.OK || h.Stopped {
		t.Fatal(h)
	}
	server.Close()
	if h := geminiGatewayHealth(context.Background()); h.OK || !h.Stopped {
		t.Fatal(h)
	}
}

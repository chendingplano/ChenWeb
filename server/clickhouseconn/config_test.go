package clickhouseconn

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func clearEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{"CLICKHOUSE_HOST", "CLICKHOUSE_PORT", "CLICKHOUSE_HTTP_URL", "CLICKHOUSE_USERNAME", "CLICKHOUSE_USER", "CLICKHOUSE_PASSWORD"} {
		t.Setenv(k, "")
	}
}
func TestOptionalConfigurationAndAliases(t *testing.T) {
	clearEnv(t)
	if FromEnv().Enabled() {
		t.Fatal("unconfigured ClickHouse enabled")
	}
	t.Setenv("CLICKHOUSE_HTTP_URL", "http://legacy.invalid:8123/")
	t.Setenv("CLICKHOUSE_USER", "legacy")
	if c := FromEnv(); c.URL != "http://legacy.invalid:8123" || c.Username != "legacy" {
		t.Fatalf("legacy config: %q %q", c.URL, c.Username)
	}
	t.Setenv("CLICKHOUSE_HOST", "::1")
	t.Setenv("CLICKHOUSE_PORT", "8124")
	t.Setenv("CLICKHOUSE_USERNAME", "operator")
	t.Setenv("CLICKHOUSE_PASSWORD", "secret")
	c := FromEnv()
	if c.URL != "http://[::1]:8124" || c.Username != "operator" || c.Password != "secret" {
		t.Fatal("host/username settings did not win")
	}
}
func TestAuthenticatedSQLAndSafeFailures(t *testing.T) {
	for _, code := range []int{200, 401, 403, 500} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				user, pass, ok := r.BasicAuth()
				if !ok || user != "admin" || pass != "secret" || r.Method != http.MethodPost {
					t.Error("missing authenticated POST")
				}
				w.WriteHeader(code)
				if code == 200 {
					fmt.Fprintln(w, `{"version":"26.3.test","uptime":42}`)
				} else {
					fmt.Fprintln(w, "secret from provider")
				}
			}))
			defer s.Close()
			st := (Config{URL: s.URL, Username: "admin", Password: "secret"}).Check(context.Background())
			if st.OK != (code == 200) || strings.Contains(st.Error, "secret") {
				t.Fatalf("unsafe or incorrect result: %+v", st)
			}
			if st.OK && (st.Version != "26.3.test" || st.Uptime != 42) {
				t.Fatal(st)
			}
		})
	}
}
func TestBadConfigurationAndResponse(t *testing.T) {
	for _, endpoint := range []string{"http://admin:secret@example.invalid", "http://example.invalid/?password=secret", "ftp://example.invalid", "://secret"} {
		st := (Config{URL: endpoint}).Check(context.Background())
		if st.OK || strings.Contains(st.Error, "secret") || st.URL != "" {
			t.Fatalf("unsafe result: %+v", st)
		}
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprintln(w, "not a query result") }))
	defer s.Close()
	if (Config{URL: s.URL}).Check(context.Background()).OK {
		t.Fatal("invalid SQL result accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if (Config{URL: s.URL}).Check(ctx).OK {
		t.Fatal("canceled request passed")
	}
}

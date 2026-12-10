package systemmonitor

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	appconfig "github.com/chendingplano/deepdoc/server/cmd/config"
)

func fakeMirage(t *testing.T, withLogs bool) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/health":
			w.Write([]byte(`{"status":"ok","model_loaded":true}`))
		case r.URL.Path == "/logs" && withLogs && r.Header.Get("Authorization") == "Bearer secret":
			w.Write([]byte(`{"status":"ok","model_loaded":false,"lines":["a","b"]}`))
		case r.URL.Path == "/logs" && withLogs:
			w.WriteHeader(http.StatusForbidden)
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestFetchMirageStatus(t *testing.T) {
	srv := fakeMirage(t, true)
	defer srv.Close()
	st := fetchMirageStatus(context.Background(), srv.URL, "secret")
	if !st.logsOK || !st.health.OK || st.health.ModelLoaded || strings.Join(st.lines, ",") != "a,b" {
		t.Fatalf("with logs: %+v", st)
	}
	// Wrong token: no log, but health still reported.
	st = fetchMirageStatus(context.Background(), srv.URL, "wrong")
	if st.logsOK || !st.health.OK || !st.health.ModelLoaded {
		t.Fatalf("wrong token: %+v", st)
	}
	// Older Mirage without /logs.
	old := fakeMirage(t, false)
	defer old.Close()
	if st = fetchMirageStatus(context.Background(), old.URL, "secret"); st.logsOK || !st.health.OK {
		t.Fatalf("old Mirage: %+v", st)
	}
	old.Close()
	if st = fetchMirageStatus(context.Background(), old.URL, "secret"); st.health.OK || !strings.Contains(st.health.Error, "not answering") {
		t.Fatalf("down: %+v", st)
	}
}

func TestMirageLogContentKeepsNewest(t *testing.T) {
	big := strings.Repeat("x", maxBytes-6)
	got, truncated := mirageLogContent([]string{"old", big, "new"})
	if !truncated || strings.Contains(got, "old") || !strings.HasSuffix(got, "new\n") {
		t.Fatalf("got %d bytes, truncated=%v", len(got), truncated)
	}
	if got, truncated = mirageLogContent([]string{"a", "b"}); got != "a\nb\n" || truncated {
		t.Fatalf("small: %q %v", got, truncated)
	}
}

func TestMirageRestartNeedsToken(t *testing.T) {
	t.Setenv("MIRAGE_ADMIN_TOKEN", "")
	if restartAvailable("mirage", false) {
		t.Fatal("restartable without token")
	}
	t.Setenv("MIRAGE_ADMIN_TOKEN", "secret")
	if !restartAvailable("mirage", false) {
		t.Fatal("not restartable with token")
	}
}

// On the production box (deployment role "deploy") Mirage is a systemd unit that
// ChenWeb's sudo rule does not cover, so the restart must still go over HTTP.
func TestMirageRestartInDeployRoleUsesHTTP(t *testing.T) {
	old := appconfig.AppConfig.Deployment.Role
	appconfig.AppConfig.Deployment.Role = "deploy"
	t.Cleanup(func() { appconfig.AppConfig.Deployment.Role = old })
	oldSettle, oldPoll := startupSettle, pollInterval
	startupSettle, pollInterval = 0, time.Millisecond
	t.Cleanup(func() { startupSettle, pollInterval = oldSettle, oldPoll })

	var restarts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/admin/restart":
			if r.Header.Get("Authorization") != "Bearer prod-token" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			restarts.Add(1)
			w.WriteHeader(http.StatusAccepted)
		case "/health":
			w.Write([]byte(`{"status":"ok"}`))
		}
	}))
	defer srv.Close()
	t.Setenv("MIRAGE_API_URL", srv.URL)
	t.Setenv("MIRAGE_ADMIN_TOKEN", "prod-token")

	if !restartAvailable("mirage", isDeploy()) {
		t.Fatal("Mirage not restartable in deploy role")
	}
	out, err := runRestartService(context.Background(), t.TempDir(), restartTargets["mirage"])
	if err != nil || restarts.Load() != 1 || !strings.Contains(string(out), "restarted") {
		t.Fatalf("out=%q err=%v restarts=%d", out, err, restarts.Load())
	}

	t.Setenv("MIRAGE_ADMIN_TOKEN", "wrong")
	if _, err := runRestartService(context.Background(), t.TempDir(), restartTargets["mirage"]); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("wrong token: %v", err)
	}
}

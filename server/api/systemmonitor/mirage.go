package systemmonitor

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/chendingplano/deepdoc/server/api/imageviewer"
)

// Mirage runs on another machine (linux-96) or as a systemd unit, so ChenWeb
// cannot read its terminal or log file. Its server keeps its recent log lines and
// serves them at GET /logs, and restarts itself on POST /admin/restart. Both need
// MIRAGE_ADMIN_TOKEN, which must match the token in Mirage's own settings.

const (
	mirageCacheTTL         = 2 * time.Second
	mirageFailureThreshold = 3
)

type mirageHealth struct {
	Stopped     bool   `json:"stopped,omitempty"`
	Version     string `json:"version,omitempty"`
	Uptime      uint64 `json:"uptime,omitempty"`
	URL         string `json:"url"`
	OK          bool   `json:"ok"`
	ModelLoaded bool   `json:"model_loaded"`
	Error       string `json:"error,omitempty"`
	CheckedAt   string `json:"checked_at"`
}

type mirageStatus struct {
	health mirageHealth
	lines  []string
	// logsOK is false when Mirage did not hand over its log (no token, or an
	// older Mirage without /logs); health then comes from /health.
	logsOK bool
}

var (
	mirageMu             sync.Mutex
	mirageCached         *mirageStatus
	mirageCachedAt       time.Time
	mirageConsecFailures int
	mirageWarned         bool
	mirageClient         = &http.Client{Timeout: 3 * time.Second}
)

type mirageCheckResult struct {
	status    mirageStatus
	warn      bool
	recovered bool
}

func mirageToken() string { return strings.TrimSpace(os.Getenv("MIRAGE_ADMIN_TOKEN")) }

func mirageBase() string { return strings.TrimRight(imageviewer.ResolveMirageURL(), "/") }

// currentMirageStatus caches one fetch so the monitor's one-second refresh, from
// any number of open tabs, reaches Mirage at most once per mirageCacheTTL.
// Transient single-fetch failures (when a healthy status was previously seen) and
// client-canceled requests are absorbed without flapping or warning; an outage is
// warned once after mirageFailureThreshold consecutive failed fetches, and recovery
// is reported once when Mirage answers again.
func currentMirageStatus(ctx context.Context) mirageCheckResult {
	mirageMu.Lock()
	defer mirageMu.Unlock()
	if mirageCached != nil && time.Since(mirageCachedAt) < mirageCacheTTL {
		return mirageCheckResult{status: *mirageCached}
	}
	st := fetchMirageStatus(ctx, mirageBase(), mirageToken())
	if ctx.Err() != nil {
		if mirageCached != nil {
			return mirageCheckResult{status: *mirageCached}
		}
		return mirageCheckResult{status: st}
	}
	if st.health.Error == "" {
		recovered := mirageWarned
		mirageConsecFailures = 0
		mirageWarned = false
		mirageCached, mirageCachedAt = &st, time.Now()
		return mirageCheckResult{status: st, recovered: recovered}
	}
	mirageConsecFailures++
	if mirageConsecFailures < mirageFailureThreshold && mirageCached != nil && mirageCached.health.OK {
		mirageCachedAt = time.Now()
		return mirageCheckResult{status: *mirageCached}
	}
	mirageCached, mirageCachedAt = &st, time.Now()
	warn := false
	if mirageConsecFailures >= mirageFailureThreshold && !mirageWarned {
		mirageWarned = true
		warn = true
	}
	return mirageCheckResult{status: st, warn: warn}
}

func fetchMirageStatus(ctx context.Context, base, token string) mirageStatus {
	st := mirageStatus{health: mirageHealth{URL: base, CheckedAt: time.Now().Format(time.RFC3339)}}
	if token != "" {
		var payload struct {
			Status      string   `json:"status"`
			ModelLoaded bool     `json:"model_loaded"`
			Lines       []string `json:"lines"`
		}
		code, err := mirageGet(ctx, base+"/logs", token, &payload)
		if err == nil && code == http.StatusOK {
			st.logsOK, st.lines = true, payload.Lines
			st.health.OK, st.health.ModelLoaded = payload.Status == "ok", payload.ModelLoaded
			if !st.health.OK {
				st.health.Error = fmt.Sprintf("Mirage reports status %q (MID-20261208-77)", payload.Status)
			}
			return st
		}
		if err != nil {
			st.health.Error = err.Error()
			return st
		}
		// 403 or 404: the token does not match, or this Mirage predates /logs.
	}
	var payload struct {
		Status      string `json:"status"`
		ModelLoaded bool   `json:"model_loaded"`
	}
	code, err := mirageGet(ctx, base+"/health", "", &payload)
	switch {
	case err != nil:
		st.health.Error = err.Error()
	case code != http.StatusOK:
		st.health.Error = fmt.Sprintf("Mirage health check answered HTTP %d (MID-20261208-96)", code)
	default:
		st.health.OK, st.health.ModelLoaded = payload.Status == "ok", payload.ModelLoaded
		if !st.health.OK {
			st.health.Error = fmt.Sprintf("Mirage reports status %q (MID-20261208-00)", payload.Status)
		}
	}
	return st
}

// mirageGet decodes a 200 answer into out and returns the status code.
func mirageGet(ctx context.Context, url, token string, out any) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, fmt.Errorf("invalid Mirage address: %v (MID-20261208-12)", err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := mirageClient.Do(req)
	if err != nil {
		return 0, fmt.Errorf("Mirage is not answering: %v (MID-20261208-19)", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxBytes*2))
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, nil
	}
	if err := json.Unmarshal(body, out); err != nil {
		return 0, fmt.Errorf("Mirage returned unreadable JSON: %v (MID-20261208-27)", err)
	}
	return resp.StatusCode, nil
}

// mirageLogContent joins the newest lines that fit in maxBytes.
func mirageLogContent(lines []string) (string, bool) {
	size, start := 0, len(lines)
	for start > 0 && size+len(lines[start-1])+1 <= maxBytes {
		start--
		size += len(lines[start]) + 1
	}
	if start == len(lines) {
		return "", start > 0
	}
	return strings.Join(lines[start:], "\n") + "\n", start > 0
}

// restartMirage asks Mirage to restart itself and waits until it answers again.
func restartMirage(ctx context.Context) ([]byte, error) {
	token := mirageToken()
	if token == "" {
		return nil, fmt.Errorf("MIRAGE_ADMIN_TOKEN is not set (MID-20261208-49)")
	}
	base := mirageBase()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/admin/restart", nil)
	if err != nil {
		return nil, fmt.Errorf("invalid Mirage address: %v (MID-20261208-54)", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := mirageClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Mirage is not answering: %v (MID-20261208-59)", err)
	}
	resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusAccepted:
	case http.StatusForbidden:
		return nil, fmt.Errorf("Mirage refused the restart: MIRAGE_ADMIN_TOKEN does not match Mirage's token (MID-20261208-65)")
	case http.StatusNotFound:
		return nil, fmt.Errorf("this Mirage cannot restart itself; update its mirage_server.py (MID-20261208-67)")
	default:
		return nil, fmt.Errorf("Mirage answered the restart with HTTP %d (MID-20261208-69)", resp.StatusCode)
	}
	if err := sleepCtx(ctx, startupSettle); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(startWait)
	for time.Now().Before(deadline) {
		var health struct {
			Status string `json:"status"`
		}
		if code, err := mirageGet(ctx, base+"/health", "", &health); err == nil && code == http.StatusOK && health.Status == "ok" {
			mirageMu.Lock()
			mirageCached = nil
			mirageConsecFailures = 0
			mirageWarned = false
			mirageMu.Unlock()
			return []byte("Mirage at " + base + " restarted\n"), nil
		}
		if err := sleepCtx(ctx, pollInterval); err != nil {
			return nil, err
		}
	}
	return nil, fmt.Errorf("Mirage did not come back within %s (MID-20261208-89)", startWait)
}

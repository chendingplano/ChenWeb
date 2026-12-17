package systemmonitor

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/chendingplano/deepdoc/server/api/harnessfrontend"
	"github.com/chendingplano/deepdoc/server/clickhouseconn"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/labstack/echo/v4"
)

const maxBytes = 256 * 1024

// A gateway log can outlive its process. Only a refused connection indicates
// that the local listener is stopped. Authentication failures need attention.
func geminiGatewayHealth(ctx context.Context) *mirageHealth {
	h := &mirageHealth{CheckedAt: time.Now().UTC().Format(time.RFC3339)}
	client := &http.Client{Timeout: 500 * time.Millisecond, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	host := harnessfrontend.NewHost("gemini", os.Getenv("GEMINI_GATEWAY_URL"), os.Getenv("GEMINI_GATEWAY_SECRET"), client)
	reply, err := host.Health(ctx)
	if err != nil {
		h.Stopped = errors.Is(err, syscall.ECONNREFUSED)
		return h
	}
	var body struct{ Status, Harness string }
	h.OK = reply.Status == http.StatusOK && json.Unmarshal(reply.Body, &body) == nil && body.Status == "ok" && body.Harness == "gemini"
	return h
}

type source struct {
	id, env, fallback string
	directory         bool
}

var sources = []source{
	{"chenweb", "GO_BACKEND_LOG_DIR", "chenweb", true},
	{"doc-processor", "DOC_PROCESSOR_LOG_DIR", "doc-processor", true},
	{"kratos", "KRATOS_LOG_FILE", "kratos.log", false},
	{"nats", "NATS_LOG_FILE", "nats.log", false},
	{"doc-service", "DOC_SERVICE_LOG_DIR", "doc-service", true},
	{"pdf-parser", "PDF_PARSER_LOG_FILE", "pdf-parser.log", false},
	{"caddy", "CADDY_LOG_FILE", "caddy.log", false},
	{"parser-result-converter", "PARSER_RESULT_CONVERTER_LOG_DIR", "parser-result-converter", true},
	{"deepseek-watcher", "DEEPSEEK_WATCH_LOG", "deepseek-traffic.log", false},
	{"claude-code-gateway", "CLAUDE_CODE_GATEWAY_LOG_FILE", "claude-code-gateway.log", false},
	{"codex-gateway", "CODEX_GATEWAY_LOG_FILE", "codex-gateway.log", false},
	{"gemini-gateway", "GEMINI_GATEWAY_LOG_FILE", "gemini-gateway.log", false},
	{"pi-harness-gateway", "PI_HARNESS_GATEWAY_LOG_FILE", "pi-harness-gateway.log", false},
	{"deepseek-harness-gateway", "DEEPSEEK_HARNESS_GATEWAY_LOG_FILE", "deepseek-harness-gateway.log", false},
	{"mirage", "", "", false}, // read over HTTP from Mirage itself; see mirage.go
}

func readTail(path string, limit int64) (string, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", false, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", false, err
	}
	truncated := st.Size() > limit
	if truncated {
		if _, err = f.Seek(-limit, io.SeekEnd); err != nil {
			return "", false, err
		}
	}
	b, err := io.ReadAll(io.LimitReader(f, limit))
	if err != nil {
		return "", false, err
	}
	if truncated {
		if i := strings.IndexByte(string(b), '\n'); i >= 0 {
			b = b[i+1:]
		}
	}
	return string(b), truncated, nil
}

func sourceDir(s source) string {
	p := os.Getenv(s.env)
	if p == "" {
		p = filepath.Join(logRoot(), s.fallback)
	}
	return p
}

func sourcePath(s source) string {
	p := sourceDir(s)
	if s.directory {
		// lumberjack writes app.log; filewriter writes log_XX files.
		candidates, _ := filepath.Glob(filepath.Join(p, "log_*"))
		candidates = append(candidates, filepath.Join(p, "app.log"))
		var newest string
		var newestTime int64
		for _, candidate := range candidates {
			if st, err := os.Stat(candidate); err == nil && (newest == "" || st.ModTime().UnixNano() > newestTime) {
				newest, newestTime = candidate, st.ModTime().UnixNano()
			}
		}
		if newest != "" {
			return newest
		}
		return filepath.Join(p, "app.log")
	}
	return p
}

// selectSources returns every source, or only the one named by id (an embedded
// window asks for its own log only); ok is false for an unknown id.
func selectSources(id string) ([]source, bool) {
	if id == "" {
		selected := append([]source(nil), sources...)
		if clickhouseconn.FromEnv().Enabled() {
			selected = append(selected, source{id: "clickhouse"})
		}
		return selected, true
	}
	if id == "clickhouse" && clickhouseconn.FromEnv().Enabled() {
		return []source{{id: "clickhouse"}}, true
	}
	for _, s := range sources {
		if s.id == id {
			return []source{s}, true
		}
	}
	return nil, false
}

func List(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261113-421")
	defer rc.Close()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, map[string]any{"status": false})
	}
	if !isAdmin(user) {
		return c.JSON(http.StatusForbidden, map[string]any{"status": false})
	}
	selected, ok := selectSources(c.QueryParam("source"))
	if !ok {
		return c.JSON(http.StatusBadRequest, map[string]any{"status": false, "error_msg": "unknown source"})
	}
	cleanupExpiredLogsIfNeeded(time.Now())
	rows := make([]map[string]any, 0, len(selected))
	hasDevRole := false
	for _, r := range user.Roles {
		if strings.EqualFold(strings.TrimSpace(r), "semos_dev") {
			hasDevRole = true
			break
		}
	}
	for _, s := range selected {
		if s.id == "deepseek-watcher" && !hasDevRole {
			if c.QueryParam("source") == "deepseek-watcher" {
				return c.JSON(http.StatusForbidden, map[string]any{"status": false, "error_msg": "semos_dev role required (MID-20261210-31)"})
			}
			continue
		}
		var content, state string
		var truncated bool
		var health *mirageHealth
		switch s.id {
		case "clickhouse":
			st := currentClickHouseStatus(c.Request().Context())
			health = clickHouseHealth(st)
			state = "ok"
			if !st.OK {
				state = "error"
			}
		case "mirage":
			res := currentMirageStatus(c.Request().Context())
			st := res.status
			health = &st.health
			state = "missing"
			if st.logsOK {
				state = "ok"
				content, truncated = mirageLogContent(st.lines)
			}
			if res.warn {
				rc.GetLogger().Warn("system monitor: Mirage status check failed (MID-20261208-36)", "loc", "MID-20261208-36", "url", st.health.URL, "error", st.health.Error)
			} else if res.recovered {
				rc.GetLogger().Info("system monitor: Mirage status check recovered (MID-20261210-39)", "loc", "MID-20261210-39", "url", st.health.URL)
			}
		default:
			var err error
			content, truncated, err = readTail(sourcePath(s), maxBytes)
			state = "ok"
			if os.IsNotExist(err) {
				state = "missing"
			} else if err != nil {
				state = "error"
				rc.GetLogger().Error("system monitor log read failed", "source", s.id, "error", err)
			}
		}
		if s.id == "gemini-gateway" {
			health = geminiGatewayHealth(c.Request().Context())
		}
		restartable := restartAvailable(s.id, isDeploy())
		row := map[string]any{"id": s.id, "content": content, "truncated": truncated, "state": state, "restartable": restartable}
		if s.id != "clickhouse" {
			tabs := listLogTabs(s.id)
			if tabs == nil {
				tabs = []logTab{}
			}
			row["tabs"] = tabs
		}
		if health != nil {
			row["health"] = health
		}
		if s.id == "doc-processor" || s.id == "pdf-parser" {
			var paused bool
			if err := ApiTypes.ProjectDBHandle.QueryRowContext(c.Request().Context(), `SELECT paused FROM kb.paused_work_services WHERE service=$1`, s.id).Scan(&paused); err != nil {
				if !errors.Is(err, context.Canceled) {
					rc.GetLogger().Error("processing pause status failed (MID-20261203-37)", "loc", "MID-20261203-37", "service", s.id, "error", err)
				}
			} else {
				row["processing_paused"] = paused
			}
		}
		rows = append(rows, row)
	}
	return c.JSON(http.StatusOK, map[string]any{"status": true, "sources": rows})
}

// MonitorSummary describes the current health and state of one monitored process
// for the System Dashboard without transferring log payloads.
type MonitorSummary struct {
	ID               string        `json:"id"`
	State            string        `json:"state"`
	Healthy          bool          `json:"healthy"`
	ProcessingPaused *bool         `json:"processing_paused,omitempty"`
	Health           *mirageHealth `json:"health,omitempty"`
	Detail           string        `json:"detail,omitempty"`
}

// ListSummaries returns the current status of every source monitored by System Monitor.
func ListSummaries(ctx context.Context, logger ApiTypes.JimoLogger) []MonitorSummary {
	selected, _ := selectSources("")
	rows := make([]MonitorSummary, 0, len(selected))
	for _, s := range selected {
		summary := MonitorSummary{ID: s.id, State: "ok", Healthy: true}
		switch s.id {
		case "clickhouse":
			st := currentClickHouseStatus(ctx)
			summary.Health = clickHouseHealth(st)
			summary.Healthy = st.OK
			summary.Detail = st.Error
			if !st.OK {
				summary.State = "error"
			}
		case "mirage":
			res := currentMirageStatus(ctx)
			st := res.status
			healthCopy := st.health
			summary.Health = &healthCopy
			if st.logsOK {
				summary.State = "ok"
			} else {
				summary.State = "missing"
			}
			if !st.health.OK {
				summary.Healthy = false
				summary.Detail = st.health.Error
			}
		case "gemini-gateway":
			summary.Health = geminiGatewayHealth(ctx)
			summary.Healthy = summary.Health.OK
			if !summary.Healthy {
				summary.State = "error"
			}
		default:
			_, err := os.Stat(sourcePath(s))
			if os.IsNotExist(err) {
				summary.State = "missing"
				summary.Healthy = false
			} else if err != nil {
				summary.State = "error"
				summary.Healthy = false
				summary.Detail = err.Error()
				if logger != nil {
					logger.Error("system monitor stat failed (MID-20261210-12)", "loc", "MID-20261210-12", "source", s.id, "error", err)
				}
			}
		}
		if (s.id == "doc-processor" || s.id == "pdf-parser") && ApiTypes.ProjectDBHandle != nil {
			var paused bool
			if err := ApiTypes.ProjectDBHandle.QueryRowContext(ctx, `SELECT paused FROM kb.paused_work_services WHERE service=$1`, s.id).Scan(&paused); err != nil {
				if !errors.Is(err, context.Canceled) && logger != nil {
					logger.Error("processing pause status failed (MID-20261210-20)", "loc", "MID-20261210-20", "service", s.id, "error", err)
				}
			} else {
				summary.ProcessingPaused = &paused
			}
		}
		rows = append(rows, summary)
	}
	return rows
}

package systemdashboard

import (
	"context"
	"database/sql"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/chendingplano/deepdoc/server/api/backuphealth"
	"github.com/chendingplano/deepdoc/server/api/releaseshandler"
	"github.com/chendingplano/deepdoc/server/api/systemmonitor"
	"github.com/chendingplano/deepdoc/server/buildinfo"
	"github.com/chendingplano/deepdoc/server/processhealth"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/chendingplano/shared/go/api/pgbackup"
	"github.com/labstack/echo/v4"
)

type alertCounts struct {
	Open  int64 `json:"open"`
	Total int64 `json:"total"`
}

type trendPoint struct {
	Bucket   string `json:"bucket"`
	Errors   int64  `json:"errors"`
	Warnings int64  `json:"warnings"`
}

type dashboardResponse struct {
	Status         bool                           `json:"status"`
	ReleaseVersion string                         `json:"release_version"`
	BuildNumber    string                         `json:"build_number"`
	StartedAt      string                         `json:"started_at"`
	Errors         alertCounts                    `json:"errors"`
	Warnings       alertCounts                    `json:"warnings"`
	AlertTrend     []trendPoint                   `json:"alert_trend"`
	Processes      []systemmonitor.MonitorSummary `json:"processes"`
	Backup         pgbackup.HealthReport          `json:"backup"`
}

// hooks for unit tests
var (
	listMonitorSummaries = systemmonitor.ListSummaries
	currentServerProcess = func() (buildinfo.Process, error) { return buildinfo.CurrentProcess("server") }
	currentRelease       = releaseshandler.Current
	currentBackup        = backuphealth.Current
	loadHealthState      = processhealth.LoadState
	findLiveReport       = func(dir, service string) (processhealth.Report, bool) {
		return processhealth.FindLiveReport(dir, service, nil)
	}
	nowFn = func() time.Time { return time.Now().UTC() }
)

func hasRole(u *ApiTypes.UserInfo, role string) bool {
	if u == nil {
		return false
	}
	for _, r := range u.Roles {
		if strings.EqualFold(strings.TrimSpace(r), role) {
			return true
		}
	}
	return false
}

func isAdmin(u *ApiTypes.UserInfo) bool {
	if u == nil {
		return false
	}
	return u.Admin || u.IsOwner || hasRole(u, "admin") || hasRole(u, "root")
}

func filterProcessesForUser(processes []systemmonitor.MonitorSummary, user *ApiTypes.UserInfo) []systemmonitor.MonitorSummary {
	if hasRole(user, "semos_dev") {
		return processes
	}
	filtered := make([]systemmonitor.MonitorSummary, 0, len(processes))
	for _, p := range processes {
		if p.ID == "deepseek-watcher" {
			continue
		}
		filtered = append(filtered, p)
	}
	return filtered
}

func monitorStatePath() string {
	if p := strings.TrimSpace(os.Getenv("PROCESS_HEALTH_MONITOR_STATE")); p != "" {
		return p
	}
	if root := processhealth.DefaultRoot(); root != "" {
		return filepath.Join(root, "monitor", "state.json")
	}
	return ""
}

func healthReportsDir() string {
	if p := strings.TrimSpace(os.Getenv("PROCESS_HEALTH_DIR")); p != "" {
		return p
	}
	if root := processhealth.DefaultRoot(); root != "" {
		return filepath.Join(root, "reports")
	}
	return ""
}

func applyProcessHealthStatus(summaries []systemmonitor.MonitorSummary, logger ApiTypes.JimoLogger) {
	now := nowFn()
	policy := processhealth.DefaultPolicy()

	var state processhealth.MonitorState
	stateLoaded := false
	if statePath := monitorStatePath(); statePath != "" {
		loaded, err := loadHealthState(statePath)
		if err != nil {
			if !os.IsNotExist(err) && logger != nil {
				logger.Warn("system dashboard: failed to load process health state (MID-20261210-01)", "loc", "MID-20261210-01", "error", err)
			}
		} else {
			state = loaded
			stateLoaded = true
		}
	}

	stateFresh := stateLoaded && !state.UpdatedAt.IsZero() && now.Sub(state.UpdatedAt) <= 2*policy.StaleAfter
	activeByService := make(map[string]string)
	if stateLoaded {
		for _, in := range state.Incidents {
			if in != nil && in.ResolvedAt == nil {
				if _, exists := activeByService[in.Service]; !exists {
					activeByService[in.Service] = in.Message
				}
			}
		}
	}

	reportsDir := healthReportsDir()
	for i := range summaries {
		s := &summaries[i]
		if msg, bad := activeByService[s.ID]; bad {
			s.Healthy = false
			s.State = "failed"
			if s.Detail == "" {
				s.Detail = msg
			}
			continue
		}
		if s.ID == "mirage" || s.ID == "clickhouse" {
			continue
		}
		if stateFresh {
			if st, ok := state.Services[s.ID]; ok {
				s.Healthy = st.Healthy
				if st.Healthy {
					s.State = "ok"
				} else {
					s.State = "failed"
				}
				if st.Message != "" {
					s.Detail = st.Message
				}
				continue
			}
		}
		if r, ok := findLiveReport(reportsDir, s.ID); ok {
			if now.Sub(r.ObservedAt) > policy.StaleAfter {
				s.Healthy = false
				s.State = "failed"
				s.Detail = "Functional health report stopped updating"
			} else if r.State == processhealth.Healthy || r.State == processhealth.Waiting {
				s.Healthy = true
				s.State = "ok"
				if r.Message != "" {
					s.Detail = r.Message
				}
			} else {
				s.Healthy = false
				s.State = "failed"
				if r.Message != "" {
					s.Detail = r.Message
				}
			}
			continue
		}
		s.Healthy = false
		s.State = "failed"
		if s.Detail == "" {
			s.Detail = "Not reported by process health checker"
		}
	}
}

func queryAlerts(ctx context.Context, db *sql.DB, logger ApiTypes.JimoLogger) (alertCounts, alertCounts, []trendPoint) {
	var errCounts, warnCounts alertCounts
	trend := make([]trendPoint, 0)
	if db == nil {
		return errCounts, warnCounts, trend
	}
	err := db.QueryRowContext(ctx, `
		SELECT
			COALESCE(SUM(CASE WHEN LOWER(level) = 'error' AND LOWER(COALESCE(status, '')) <> 'resolved' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN LOWER(level) = 'error' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN LOWER(level) IN ('warn', 'warning') AND LOWER(COALESCE(status, '')) <> 'resolved' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN LOWER(level) IN ('warn', 'warning') THEN 1 ELSE 0 END), 0)
		FROM public.jimo_alert_log`).
		Scan(&errCounts.Open, &errCounts.Total, &warnCounts.Open, &warnCounts.Total)
	if err != nil && ctx.Err() == nil && logger != nil {
		logger.Error("system dashboard: alert counts query failed (MID-20261210-22)", "loc", "MID-20261210-22", "error", err)
	}

	rows, err := db.QueryContext(ctx, `
		SELECT
			date_trunc('hour', created_at) AS bucket,
			COALESCE(SUM(CASE WHEN LOWER(level) = 'error' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN LOWER(level) IN ('warn', 'warning') THEN 1 ELSE 0 END), 0)
		FROM public.jimo_alert_log
		WHERE created_at >= NOW() - INTERVAL '24 hours'
		GROUP BY bucket
		ORDER BY bucket ASC`)
	if err != nil {
		if ctx.Err() == nil && logger != nil {
			logger.Error("system dashboard: alert trend query failed (MID-20261210-36)", "loc", "MID-20261210-36", "error", err)
		}
		return errCounts, warnCounts, trend
	}
	defer rows.Close()
	for rows.Next() {
		var bucket time.Time
		var errs, warns int64
		if scanErr := rows.Scan(&bucket, &errs, &warns); scanErr != nil {
			continue
		}
		trend = append(trend, trendPoint{
			Bucket:   bucket.UTC().Format(time.RFC3339),
			Errors:   errs,
			Warnings: warns,
		})
	}
	return errCounts, warnCounts, trend
}

// Get handles GET /api/v1/system-admin/system-dashboard.
func Get(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261210-401")
	defer rc.Close()
	logger := rc.GetLogger()

	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, map[string]any{"status": false, "error_msg": "authentication required (MID-20261210-64)"})
	}
	if !isAdmin(user) {
		return c.JSON(http.StatusForbidden, map[string]any{"status": false, "error_msg": "admin access required (MID-20261210-67)"})
	}

	ctx := c.Request().Context()
	proc, procErr := currentServerProcess()
	var startedAt, releaseVer, buildNum string
	if procErr == nil {
		if proc.StartedAt != nil {
			startedAt = proc.StartedAt.UTC().Format(time.RFC3339)
		}
		releaseVer = proc.ReleaseVersion
		buildNum = proc.BuildNumber
	}

	if ApiTypes.ProjectDBHandle != nil {
		if cur, build, err := currentRelease(ctx, ApiTypes.ProjectDBHandle, releaseshandler.ProjectChenWeb); err == nil {
			if s := cur.String(); s != "" && s != "00.00.00" {
				releaseVer = s
			}
			if buildNum == "" && build != "" {
				buildNum = build
			}
		} else if ctx.Err() == nil && logger != nil {
			logger.Warn("system dashboard: failed to load current release (MID-20261210-90)", "loc", "MID-20261210-90", "error", err)
		}
	}

	errCounts, warnCounts, trend := queryAlerts(ctx, ApiTypes.SharedDBHandle, logger)
	processes := filterProcessesForUser(listMonitorSummaries(ctx, logger), user)
	applyProcessHealthStatus(processes, logger)

	return c.JSON(http.StatusOK, dashboardResponse{
		Status:         true,
		ReleaseVersion: releaseVer,
		BuildNumber:    buildNum,
		StartedAt:      startedAt,
		Errors:         errCounts,
		Warnings:       warnCounts,
		AlertTrend:     trend,
		Processes:      processes,
		Backup:         currentBackup(ctx, ApiTypes.ProjectDBHandle),
	})
}

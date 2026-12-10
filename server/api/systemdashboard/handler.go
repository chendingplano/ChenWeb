package systemdashboard

import (
	"context"
	"database/sql"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/chendingplano/deepdoc/server/api/releaseshandler"
	"github.com/chendingplano/deepdoc/server/api/systemmonitor"
	"github.com/chendingplano/deepdoc/server/buildinfo"
	"github.com/chendingplano/deepdoc/server/processhealth"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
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
}

// hooks for unit tests
var (
	listMonitorSummaries = systemmonitor.ListSummaries
	currentServerProcess = func() (buildinfo.Process, error) { return buildinfo.CurrentProcess("server") }
	currentRelease       = releaseshandler.Current
	loadHealthState      = processhealth.LoadState
)

func isAdmin(u *ApiTypes.UserInfo) bool {
	if u == nil {
		return false
	}
	if u.Admin || u.IsOwner {
		return true
	}
	for _, r := range u.Roles {
		switch strings.ToLower(strings.TrimSpace(r)) {
		case "admin", "root":
			return true
		}
	}
	return false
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

func overlayProcessHealthIncidents(summaries []systemmonitor.MonitorSummary, logger ApiTypes.JimoLogger) {
	statePath := monitorStatePath()
	if statePath == "" {
		return
	}
	state, err := loadHealthState(statePath)
	if err != nil {
		if !os.IsNotExist(err) && logger != nil {
			logger.Warn("system dashboard: failed to load process health state (MID-20261210-85)", "loc", "MID-20261210-85", "error", err)
		}
		return
	}
	activeByService := make(map[string]string)
	for _, in := range state.Incidents {
		if in != nil && in.ResolvedAt == nil {
			if _, exists := activeByService[in.Service]; !exists {
				activeByService[in.Service] = in.Message
			}
		}
	}
	for i := range summaries {
		if msg, bad := activeByService[summaries[i].ID]; bad {
			summaries[i].Healthy = false
			if summaries[i].Detail == "" {
				summaries[i].Detail = msg
			}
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
	processes := listMonitorSummaries(ctx, logger)
	overlayProcessHealthIncidents(processes, logger)

	return c.JSON(http.StatusOK, dashboardResponse{
		Status:         true,
		ReleaseVersion: releaseVer,
		BuildNumber:    buildNum,
		StartedAt:      startedAt,
		Errors:         errCounts,
		Warnings:       warnCounts,
		AlertTrend:     trend,
		Processes:      processes,
	})
}

// Package backuphealth watches the database backup made by pgbackup (shared
// library) and raises an alarm when it fails.
//
// Every few minutes it checks the remote backup server still answers, then
// evaluates the backup records. When the verdict is "failed" it
//   - keeps one unsolved row in alarms_errors (kind db_backup) for the episode,
//     updated as the problems change, and marks it solved on recovery;
//   - logs an error, at most once an hour per episode, which the alert log
//     (dashboard Errors count, alert triage) picks up.
//
// The latest report is cached for the System dashboard.
package backuphealth

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/pgbackup"
)

const (
	alarmKind = "db_backup"
	// checkEvery is how often Run evaluates the backup.
	checkEvery = 5 * time.Minute
	// probeEvery is how often Run asks the remote backup server whether it
	// still answers.
	probeEvery = 10 * time.Minute
	// cacheFor bounds how stale a dashboard report may be.
	cacheFor = 30 * time.Second
	// relogEvery is how often a continuing failure is logged again.
	relogEvery = time.Hour
	// relogWarningEvery is how often a continuing warning is logged again.
	relogWarningEvery = 6 * time.Hour
)

// hooks for tests
var (
	checkHealth = pgbackup.CheckHealth
	probeRemote = func(ctx context.Context, now time.Time) error {
		if os.Getenv("PG_BACKUP_DIR") == "" {
			return nil
		}
		cfg, err := pgbackup.LoadConfig()
		if err != nil {
			return nil // CheckHealth reports invalid settings
		}
		return pgbackup.ProbeRemote(ctx, cfg, now)
	}
	nowFn = time.Now
)

var (
	cacheMu     sync.Mutex
	cached      *pgbackup.HealthReport
	cachedAt    time.Time
	lastLoggedF time.Time
	lastLoggedW time.Time
)

// Current returns the latest backup report, evaluating again when the cached
// one is older than cacheFor. It never contacts the remote server.
func Current(ctx context.Context, db *sql.DB) pgbackup.HealthReport {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	now := nowFn()
	if cached != nil && now.Sub(cachedAt) < cacheFor {
		return *cached
	}
	r := checkHealth(ctx, db, now)
	cached, cachedAt = &r, now
	return r
}

func store(r pgbackup.HealthReport, at time.Time) {
	cacheMu.Lock()
	cached, cachedAt = &r, at
	cacheMu.Unlock()
}

const upsertAlarm = `INSERT INTO alarms_errors
 (severity,message,status,scope_id,kind,occurred_at,updated_at)
 VALUES ('critical',$1,'unsolved',$2,'` + alarmKind + `',$3,$4)
 ON CONFLICT (scope_id,kind) WHERE scope_id IS NOT NULL AND kind IS NOT NULL
 DO UPDATE SET severity=EXCLUDED.severity,message=EXCLUDED.message,
 status=EXCLUDED.status,updated_at=EXCLUDED.updated_at`

const closeAlarms = `UPDATE alarms_errors
 SET status='solved', severity='info', message='Closed: ' || message, updated_at=$1
 WHERE kind='` + alarmKind + `' AND status='unsolved'`

// alarmMessage lists the failed problems in one line.
func alarmMessage(h pgbackup.Health) string {
	var parts []string
	for _, p := range h.Problems {
		if p.Level == pgbackup.HealthFailed {
			parts = append(parts, p.Message)
		}
	}
	return "Database backup failed: " + strings.Join(parts, " | ")
}

// onset is when the current failure began: the earliest start among the
// failed problems, so the alarm keeps its identity across server restarts.
func onset(h pgbackup.Health, now time.Time) time.Time {
	var first time.Time
	for _, p := range h.Problems {
		if p.Level == pgbackup.HealthFailed && !p.Since.IsZero() && (first.IsZero() || p.Since.Before(first)) {
			first = p.Since
		}
	}
	if first.IsZero() {
		return now.Truncate(24 * time.Hour)
	}
	return first
}

// Deliver writes the alarm row for a report and logs it. It is idempotent.
func Deliver(ctx context.Context, db *sql.DB, logger ApiTypes.JimoLogger, r pgbackup.HealthReport, now time.Time) error {
	h := r.Health
	switch h.Level {
	case pgbackup.HealthFailed:
		since := onset(h, now)
		msg := alarmMessage(h)
		if db != nil {
			scope := "db-backup/" + since.UTC().Format(time.RFC3339)
			// A new episode replaces older unsolved ones.
			if _, err := db.ExecContext(ctx, closeAlarms+` AND scope_id <> $2`, now, scope); err != nil {
				return fmt.Errorf("close earlier backup alarms: %w (MID-20261215-34)", err)
			}
			if _, err := db.ExecContext(ctx, upsertAlarm, msg, scope, since, now); err != nil {
				return fmt.Errorf("write backup alarm: %w (MID-20261215-37)", err)
			}
		}
		cacheMu.Lock()
		due := now.Sub(lastLoggedF) >= relogEvery
		if due {
			lastLoggedF = now
		}
		cacheMu.Unlock()
		if due && logger != nil {
			logger.Error(msg+" (MID-20261215-47)", "loc", "MID-20261215-47", "since", since.Format(time.RFC3339))
		}
	default:
		if db != nil {
			res, err := db.ExecContext(ctx, closeAlarms, now)
			if err != nil {
				return fmt.Errorf("close backup alarms: %w (MID-20261215-53)", err)
			}
			if n, _ := res.RowsAffected(); n > 0 && logger != nil {
				logger.Info("Database backup recovered; alarm closed (MID-20261215-56)", "loc", "MID-20261215-56", "level", h.Level)
			}
		}
		cacheMu.Lock()
		lastLoggedF = time.Time{}
		due := h.Level == pgbackup.HealthWarning && now.Sub(lastLoggedW) >= relogWarningEvery
		if due {
			lastLoggedW = now
		}
		cacheMu.Unlock()
		if due && logger != nil {
			var parts []string
			for _, p := range h.Problems {
				parts = append(parts, p.Message)
			}
			logger.Warn("Database backup warning: "+strings.Join(parts, " | ")+" (MID-20261215-71)", "loc", "MID-20261215-71")
		}
	}
	return nil
}

// Run checks the backup until ctx ends. It does nothing when PG_BACKUP_DIR is
// not set: this server keeps no backup of its own.
func Run(ctx context.Context, db *sql.DB, logger ApiTypes.JimoLogger) {
	if os.Getenv("PG_BACKUP_DIR") == "" {
		return
	}
	ticker := time.NewTicker(checkEvery)
	defer ticker.Stop()
	var lastProbe time.Time
	for {
		now := nowFn()
		checkCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		if now.Sub(lastProbe) >= probeEvery {
			lastProbe = now
			// A failed probe is recorded and judged by CheckHealth; its error
			// needs no separate log line.
			_ = probeRemote(checkCtx, now)
		}
		r := checkHealth(checkCtx, db, now)
		store(r, now)
		if err := Deliver(checkCtx, db, logger, r, now); err != nil && logger != nil {
			logger.Error("Could not record the database backup alarm (MID-20261215-98)", "loc", "MID-20261215-98", "error", err)
		}
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

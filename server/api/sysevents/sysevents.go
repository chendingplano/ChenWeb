// Package sysevents writes system-level events (process start/stop, restarts requested by
// the process monitor, deployments, database outages) to kb.system_events.
//
// Recording never fails the caller: an event that cannot be written is logged and dropped,
// because the thing being recorded (often a database outage) is what stops the write.
package sysevents

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"time"

	"github.com/chendingplano/shared/go/api/ApiTypes"
)

const (
	CategoryProcess    = "process"
	CategoryDeployment = "deployment"
	CategoryDatabase   = "database"
	CategoryError      = "error"

	SeverityInfo    = "info"
	SeverityWarning = "warning"
	SeverityError   = "error"

	TypeProcessStarted      = "process_started"
	TypeProcessStopping     = "process_stopping"
	TypeRestartRequested    = "restart_requested"
	TypeRestartFailed       = "restart_failed"
	TypeDeployInProgress    = "deploying-in-progress"
	TypeDeployFinished      = "deploy-finished"
	TypeDatabaseUnavailable = "database_unavailable"
	TypeDatabaseRecovered   = "database_recovered"
)

// NoPID marks an event written by one process about another, which has no PID to record.
const NoPID = -1

// Event is one row. Zero fields take defaults: now, info, this host and process.
type Event struct {
	OccurredAt  time.Time
	Category    string
	Type        string
	Severity    string
	Service     string
	PID         int
	BuildNumber string
	Message     string
	Details     map[string]any
	// DedupeKey makes the insert idempotent. Leave empty for events written live.
	DedupeKey string
}

const insertEvent = `INSERT INTO kb.system_events
 (occurred_at, category, event_type, severity, service, host, pid, build_number, message, details, dedupe_key)
 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10::jsonb,$11)
 ON CONFLICT (dedupe_key) DO NOTHING`

// Record inserts e. It returns the error so a caller can retry later, but callers that
// only want a best-effort record can use RecordBestEffort.
func Record(ctx context.Context, db *sql.DB, e Event) error {
	if db == nil {
		return sql.ErrConnDone
	}
	if e.OccurredAt.IsZero() {
		e.OccurredAt = time.Now().UTC()
	}
	if e.Severity == "" {
		e.Severity = SeverityInfo
	}
	switch {
	case e.PID == 0:
		e.PID = os.Getpid()
	case e.PID < 0: // NoPID: the event is about a process other than the caller
		e.PID = 0
	}
	host, _ := os.Hostname()
	details := []byte("{}")
	if len(e.Details) > 0 {
		if b, err := json.Marshal(e.Details); err == nil {
			details = b
		}
	}
	var dedupe any
	if e.DedupeKey != "" {
		dedupe = e.DedupeKey
	}
	_, err := db.ExecContext(ctx, insertEvent, e.OccurredAt, e.Category, e.Type, e.Severity,
		e.Service, host, e.PID, e.BuildNumber, e.Message, string(details), dedupe)
	return err
}

// RecordBestEffort writes e with its own short deadline, independent of ctx being cancelled
// (a stop event is written because ctx was cancelled). A failure is logged, never returned.
func RecordBestEffort(db *sql.DB, logger ApiTypes.JimoLogger, e Event) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := Record(ctx, db, e); err != nil && logger != nil {
		logger.Warn("system event not recorded (MID-20261129-01)",
			"event_type", e.Type, "service", e.Service, "error", err.Error())
	}
}

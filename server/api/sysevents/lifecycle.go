package sysevents

import (
	"database/sql"
	"fmt"
	"time"

	"github.com/chendingplano/deepdoc/server/processhealth"
	"github.com/chendingplano/shared/go/api/ApiTypes"
)

// RecordStarted notes that service has started and has a database to write to.
func RecordStarted(db *sql.DB, logger ApiTypes.JimoLogger, service string) {
	RecordBestEffort(db, logger, Event{
		Category: CategoryProcess, Type: TypeProcessStarted, Service: service,
		Message: service + " started",
	})
}

// RecordStopping notes that service received a stop signal and is shutting down. Write it
// when the signal arrives, before in-flight work is cancelled, because the work that is
// cancelled afterwards is what the alert table then shows.
func RecordStopping(db *sql.DB, logger ApiTypes.JimoLogger, service, reason string) {
	RecordBestEffort(db, logger, Event{
		Category: CategoryProcess, Type: TypeProcessStopping, Service: service,
		Message: service + " is stopping: " + reason,
		Details: map[string]any{"reason": reason},
	})
}

func outageKey(service string, since time.Time) string {
	return "dbout/" + service + "/" + since.UTC().Format(time.RFC3339Nano)
}

func outageDetails(o processhealth.DBOutage) map[string]any {
	return map[string]any{
		"cause": o.Cause, "temporary": o.Temporary, "since": o.Since.UTC().Format(time.RFC3339Nano),
		"pool_open": o.Pool.OpenConnections, "pool_in_use": o.Pool.InUse, "pool_idle": o.Pool.Idle,
		"pool_max": o.Pool.MaxOpenConnections, "pool_waits": o.Pool.WaitCount,
		"pool_wait_ms": o.Pool.WaitDuration.Milliseconds(),
	}
}

// OutageRecorders returns the two callbacks of a processhealth.DBCheck. When an outage
// starts, the cause and pool state are logged and written to kb.system_events; when it ends,
// a recovery event is written with its length. The outage event is written again at recovery
// under the same dedupe key, so a database that was down when the outage began (and so
// refused the first write) still gets its record, dated to the start of the outage.
func OutageRecorders(db *sql.DB, logger ApiTypes.JimoLogger, service string) (func(processhealth.DBOutage), func(processhealth.DBOutage, time.Duration)) {
	unavailable := func(o processhealth.DBOutage) {
		if logger != nil {
			logger.Warn("database unavailable (MID-20261129-52)", "service", service, "cause", o.Cause,
				"temporary", o.Temporary, "pool_in_use", o.Pool.InUse, "pool_max", o.Pool.MaxOpenConnections)
		}
		RecordBestEffort(db, logger, outageEvent(service, o))
	}
	recovered := func(o processhealth.DBOutage, lasted time.Duration) {
		if logger != nil {
			logger.Info("database available again (MID-20261129-59)", "service", service, "cause", o.Cause, "lasted_ms", lasted.Milliseconds())
		}
		RecordBestEffort(db, logger, outageEvent(service, o))
		RecordBestEffort(db, logger, Event{
			Category: CategoryDatabase, Type: TypeDatabaseRecovered, Service: service,
			Message: fmt.Sprintf("%s can reach its database again after %s", service, lasted.Round(time.Second)),
			Details: map[string]any{"cause": o.Cause, "lasted_ms": lasted.Milliseconds()},
		})
	}
	return unavailable, recovered
}

func outageEvent(service string, o processhealth.DBOutage) Event {
	sev := SeverityWarning
	if !o.Temporary {
		sev = SeverityError
	}
	return Event{
		OccurredAt: o.Since, Category: CategoryDatabase, Type: TypeDatabaseUnavailable, Severity: sev,
		Service: service, Message: fmt.Sprintf("%s cannot reach its database (%s)", service, o.Cause),
		Details: outageDetails(o), DedupeKey: outageKey(service, o.Since),
	}
}

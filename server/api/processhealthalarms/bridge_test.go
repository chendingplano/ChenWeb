package processhealthalarms

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/chendingplano/deepdoc/server/processhealth"
)

func TestSyncIncidentAndRecovery(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now().UTC()
	in := &processhealth.Incident{Key: "doc-processor/missing_config", Service: "doc-processor", Reason: "missing_config", Since: now, LastNotified: now, Occurrences: 1}
	state := processhealth.NewMonitorState()
	state.Incidents[in.Key] = in
	path := filepath.Join(t.TempDir(), "state.json")
	save := func() {
		t.Helper()
		b, e := json.Marshal(state)
		if e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(path, b, 0600); e != nil {
			t.Fatal(e)
		}
	}
	save()
	scope := "process-health/" + in.Key + "/" + now.Format(time.RFC3339Nano)
	mock.ExpectExec(regexp.QuoteMeta(upsertIncident)).WithArgs("error", sqlmock.AnyArg(), "unsolved", scope, now, now).WillReturnResult(sqlmock.NewResult(1, 1))
	if err := Sync(context.Background(), db, path); err != nil {
		t.Fatal(err)
	}
	recovered := now.Add(time.Minute)
	in.ResolvedAt = &recovered
	save()
	mock.ExpectExec(regexp.QuoteMeta(upsertIncident)).WithArgs("info", sqlmock.AnyArg(), "solved", scope, now, recovered).WillReturnResult(sqlmock.NewResult(0, 1))
	if err := Sync(context.Background(), db, path); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestSyncMissingAndInvalidState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	if err := Sync(context.Background(), nil, path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Sync(context.Background(), nil, path); err == nil {
		t.Fatal("invalid state was accepted")
	}
}

func TestSyncRetainsClosedIncidentWhenFaultRecursWhileBackendOffline(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now().UTC()
	closed := now.Add(time.Minute)
	past := processhealth.Incident{Key: "same-fault", Service: "worker", Reason: "config_invalid", Since: now, LastNotified: now, ResolvedAt: &closed}
	current := past
	current.Since = now.Add(2 * time.Minute)
	current.LastNotified = current.Since
	current.ResolvedAt = nil
	state := processhealth.NewMonitorState()
	state.History = []processhealth.Incident{past}
	state.Incidents[current.Key] = &current
	data, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "state.json")
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	mock.ExpectExec(regexp.QuoteMeta(upsertIncident)).WithArgs("info", sqlmock.AnyArg(), "solved", "process-health/same-fault/"+now.Format(time.RFC3339Nano), now, closed).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(regexp.QuoteMeta(upsertIncident)).WithArgs("error", sqlmock.AnyArg(), "unsolved", "process-health/same-fault/"+current.Since.Format(time.RFC3339Nano), current.Since, current.LastNotified).WillReturnResult(sqlmock.NewResult(1, 1))
	if err = Sync(context.Background(), db, path); err != nil {
		t.Fatal(err)
	}
	if err = mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestSyncRestartsRecordsScheduledAndFailedRestarts(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now().UTC()
	path := filepath.Join(t.TempDir(), "restarts.jsonl")
	err = processhealth.AppendRestarts(path, []processhealth.RestartRecord{
		{At: now.Add(-time.Minute), Service: "doc-processor", Unit: "doc-processor.service", Reason: "database_unavailable", Message: "pool busy", IncidentKey: "k", Scheduled: true},
		{At: now.Add(-30 * time.Second), Service: "chenweb", Unit: "chenweb.service", Reason: "health_report_stale", Scheduled: false, Error: "exit status 1"},
		{At: now.Add(-30 * 24 * time.Hour), Service: "old", Unit: "old.service", Reason: "x", Scheduled: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Event, in order: occurred_at, category, type, severity, service, host, pid, build, message, details, dedupe.
	mock.ExpectExec("INSERT INTO kb.system_events").WithArgs(sqlmock.AnyArg(), "process", "restart_requested", "warning",
		"doc-processor", sqlmock.AnyArg(), 0, "", sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec("INSERT INTO kb.system_events").WithArgs(sqlmock.AnyArg(), "process", "restart_failed", "error",
		"chenweb", sqlmock.AnyArg(), 0, "", sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(2, 1))
	if err := SyncRestarts(context.Background(), db, path, now); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil { // the 30-day-old line is outside the window
		t.Fatal(err)
	}
	if err := SyncRestarts(context.Background(), db, filepath.Join(t.TempDir(), "missing.jsonl"), now); err != nil {
		t.Fatalf("a missing restart file is not an error: %v", err)
	}
}

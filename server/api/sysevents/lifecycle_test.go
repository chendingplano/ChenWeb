package sysevents

import (
	"database/sql"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/chendingplano/deepdoc/server/processhealth"
)

func TestOutageRecordersWriteOnsetThenRecoveryWithSameKey(t *testing.T) {
	db, mock, _ := sqlmock.New()
	defer db.Close()
	since := time.Date(2026, 11, 28, 9, 58, 51, 0, time.UTC)
	o := processhealth.DBOutage{Cause: processhealth.DBCausePoolExhausted, Temporary: true, Since: since,
		Pool: sql.DBStats{MaxOpenConnections: 10, InUse: 10}}
	key := "dbout/doc-processor/2026-11-28T09:58:51Z"

	onUnavailable, onRecovered := OutageRecorders(db, nil, "doc-processor")
	// Onset: the write fails because the database is down; the outage is not lost.
	mock.ExpectExec("INSERT INTO kb.system_events").WithArgs(since, "database", "database_unavailable", "warning",
		"doc-processor", sqlmock.AnyArg(), sqlmock.AnyArg(), "", sqlmock.AnyArg(), sqlmock.AnyArg(), key).WillReturnError(sql.ErrConnDone)
	onUnavailable(o)
	// Recovery: the outage is written again under the same key, then the recovery.
	mock.ExpectExec("INSERT INTO kb.system_events").WithArgs(since, "database", "database_unavailable", "warning",
		"doc-processor", sqlmock.AnyArg(), sqlmock.AnyArg(), "", sqlmock.AnyArg(), sqlmock.AnyArg(), key).WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec("INSERT INTO kb.system_events").WithArgs(sqlmock.AnyArg(), "database", "database_recovered", "info",
		"doc-processor", sqlmock.AnyArg(), sqlmock.AnyArg(), "", sqlmock.AnyArg(), sqlmock.AnyArg(), nil).WillReturnResult(sqlmock.NewResult(2, 1))
	onRecovered(o, 3*time.Minute)
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestRecordStartedAndStopping(t *testing.T) {
	db, mock, _ := sqlmock.New()
	defer db.Close()
	mock.ExpectExec("INSERT INTO kb.system_events").WithArgs(sqlmock.AnyArg(), "process", "process_started", "info",
		"chenweb", sqlmock.AnyArg(), sqlmock.AnyArg(), "", sqlmock.AnyArg(), sqlmock.AnyArg(), nil).WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec("INSERT INTO kb.system_events").WithArgs(sqlmock.AnyArg(), "process", "process_stopping", "info",
		"chenweb", sqlmock.AnyArg(), sqlmock.AnyArg(), "", sqlmock.AnyArg(), `{"reason":"SIGTERM"}`, nil).WillReturnResult(sqlmock.NewResult(2, 1))
	RecordStarted(db, nil, "chenweb")
	RecordStopping(db, nil, "chenweb", "SIGTERM")
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

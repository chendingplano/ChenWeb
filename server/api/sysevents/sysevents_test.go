package sysevents

import (
	"context"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestRecordFillsDefaultsAndWritesJSON(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectExec("INSERT INTO kb.system_events").
		WithArgs(sqlmock.AnyArg(), CategoryDeployment, TypeDeployInProgress, SeverityInfo,
			"deploy-runner", sqlmock.AnyArg(), sqlmock.AnyArg(), "2026-1", "starting", `{"id":7}`, nil).
		WillReturnResult(sqlmock.NewResult(1, 1))

	err = Record(context.Background(), db, Event{
		Category: CategoryDeployment, Type: TypeDeployInProgress, Service: "deploy-runner",
		BuildNumber: "2026-1", Message: "starting", Details: map[string]any{"id": 7},
	})
	if err != nil {
		t.Fatalf("Record: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestRecordUsesDedupeKeyAndNilDBIsAnError(t *testing.T) {
	if err := Record(context.Background(), nil, Event{}); err == nil {
		t.Fatal("nil db must return an error, not panic")
	}
	db, mock, _ := sqlmock.New()
	defer db.Close()
	mock.ExpectExec("ON CONFLICT").WithArgs(sqlmock.AnyArg(), "process", "restart_requested", "info",
		"", sqlmock.AnyArg(), sqlmock.AnyArg(), "", "", "{}", "k1").WillReturnResult(sqlmock.NewResult(0, 0))
	if err := Record(context.Background(), db, Event{Category: CategoryProcess, Type: TypeRestartRequested, DedupeKey: "k1"}); err != nil {
		t.Fatal(err)
	}
}

func TestRecordBestEffortSwallowsFailure(t *testing.T) {
	db, mock, _ := sqlmock.New()
	defer db.Close()
	mock.ExpectExec("INSERT INTO kb.system_events").WillReturnError(errors.New("db down"))
	RecordBestEffort(db, nil, Event{Category: CategoryProcess, Type: TypeProcessStarted}) // must not panic or return
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

package pausedwork

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestSaveIfPausedPersistsBeforeSuccess(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT paused .* FOR UPDATE").WithArgs("doc-processor").WillReturnRows(sqlmock.NewRows([]string{"paused"}).AddRow(true))
	mock.ExpectExec("INSERT INTO kb.paused_work_requests").WithArgs("doc-processor", "stream", uint64(12), "subject", []byte("request")).WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()
	paused, err := SaveIfPaused(context.Background(), db, "doc-processor", "stream", 12, "subject", []byte("request"))
	if err != nil || !paused {
		t.Fatalf("paused=%v error=%v", paused, err)
	}
	if err = mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestSaveFailureIsNotAcknowledgable(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT paused .* FOR UPDATE").WillReturnRows(sqlmock.NewRows([]string{"paused"}).AddRow(true))
	mock.ExpectExec("INSERT INTO kb.paused_work_requests").WillReturnError(errors.New("database down"))
	mock.ExpectRollback()
	if _, err = SaveIfPaused(context.Background(), db, "pdf-parser", "stream", 1, "subject", []byte("request")); err == nil {
		t.Fatal("expected save failure")
	}
	if err = mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestReplayDoesNotRemoveRequestWhenPublishFails(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT paused .* FOR UPDATE").WillReturnRows(sqlmock.NewRows([]string{"paused"}).AddRow(false))
	mock.ExpectQuery("SELECT id, subject, payload").WillReturnRows(sqlmock.NewRows([]string{"id", "subject", "payload"}).AddRow(4, "subject", []byte("request")))
	mock.ExpectRollback()
	_, err = ReplayOne(context.Background(), db, "doc-processor", func(subject string, payload []byte) error { return errors.New("broker down") })
	if err == nil {
		t.Fatal("expected publish failure")
	}
	if err = mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestReplayRetainsRequestsWhilePaused(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT paused .* FOR UPDATE").WillReturnRows(sqlmock.NewRows([]string{"paused"}).AddRow(true))
	mock.ExpectCommit()
	replayed, err := ReplayOne(context.Background(), db, "pdf-parser", func(string, []byte) error { t.Fatal("published while paused"); return nil })
	if err != nil || replayed {
		t.Fatalf("replayed=%v error=%v", replayed, err)
	}
	if err = mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestReplayErrorNamesTheStepThatTimedOut(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT paused .* FOR UPDATE").WillReturnError(context.DeadlineExceeded)
	mock.ExpectRollback()
	_, err = ReplayOne(context.Background(), db, "doc-processor", func(string, []byte) error { return nil })
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("deadline error must stay detectable, got %v", err)
	}
	if want := `locking the "doc-processor" service row`; err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("error %q does not name the step %q", err, want)
	}
}

func TestReplayTimeoutIsSixtySeconds(t *testing.T) {
	if ReplayTimeout != 60*time.Second {
		t.Fatalf("ReplayTimeout=%v", ReplayTimeout)
	}
}

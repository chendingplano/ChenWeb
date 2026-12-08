package main

import (
	"context"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestCrawlWordStageRetainsProcessingOwnerAndForceScope(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectQuery("SELECT COALESCE\\(doc_origin").WithArgs(int64(12)).WillReturnRows(sqlmock.NewRows([]string{"origin", "user", "fetch"}).AddRow("web", "fixture-user", int64(42)))
	mock.ExpectQuery("SELECT COALESCE\\(payload").WithArgs(int64(12), int64(42)).WillReturnRows(sqlmock.NewRows([]string{"key"}).AddRow("fixture-execution"))
	event, err := withCrawlStageIdentity(context.Background(), db, stageEvent{RecordID: 12, Type: "pdf", Force: true})
	if err != nil {
		t.Fatal(err)
	}
	if event.CrawlFetchID != 42 || event.LLMExecutionKey != "fixture-execution" || event.UserID != "fixture-user" || event.RunScope != "force" || event.StartReason != "web_collection" || !event.Force {
		t.Fatalf("lost crawler identity: %#v", event)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestCrawlWordStageLeavesOrdinaryUploadsUnchanged(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectQuery("SELECT COALESCE\\(doc_origin").WithArgs(int64(12)).WillReturnRows(sqlmock.NewRows([]string{"origin", "user", "fetch"}).AddRow("upload", "fixture-user", int64(0)))
	original := stageEvent{RecordID: 12, Type: "pdf", Force: true}
	event, err := withCrawlStageIdentity(context.Background(), db, original)
	if err != nil {
		t.Fatal(err)
	}
	if event != original {
		t.Fatalf("ordinary upload changed: %#v", event)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestCrawlWordStageRejectsMissingExecutionIdentity(t *testing.T) {
	for _, key := range []string{"", "   "} {
		db, mock, err := sqlmock.New()
		if err != nil {
			t.Fatal(err)
		}
		mock.ExpectQuery("SELECT COALESCE\\(doc_origin").WithArgs(int64(12)).WillReturnRows(sqlmock.NewRows([]string{"origin", "user", "fetch"}).AddRow("web", "fixture-user", int64(42)))
		mock.ExpectQuery("SELECT COALESCE\\(payload").WithArgs(int64(12), int64(42)).WillReturnRows(sqlmock.NewRows([]string{"key"}).AddRow(key))
		if _, err := withCrawlStageIdentity(context.Background(), db, stageEvent{RecordID: 12}); err == nil {
			t.Error("accepted missing crawler execution identity")
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
		db.Close()
	}
}

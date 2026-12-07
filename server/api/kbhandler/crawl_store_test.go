package kbhandler

import (
	"context"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestCreateCrawlJobAtomic(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectBegin()
	mock.ExpectExec("INSERT INTO kb.crawl_jobs").WithArgs(int64(17), int64(4), "alice").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("INSERT INTO kb.crawl_job_urls").WithArgs(int64(17), "https://example.com", "https://example.com/", `["https://example.com"]`).WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()
	if err := createCrawlJob(context.Background(), db, 17, 4, "alice", []crawlURL{{Requested: "https://example.com", Canonical: "https://example.com/"}}); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestCreateCrawlJobRollsBackOnPageFailure(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectBegin()
	mock.ExpectExec("INSERT INTO kb.crawl_jobs").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("INSERT INTO kb.crawl_job_urls").WillReturnError(errors.New("write failed"))
	mock.ExpectRollback()
	if err := createCrawlJob(context.Background(), db, 17, 4, "alice", []crawlURL{{Requested: "https://example.com", Canonical: "https://example.com/"}}); err == nil {
		t.Fatal("expected failure")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

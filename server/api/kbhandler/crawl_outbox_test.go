package kbhandler

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestCrawlOutboxRetainsFailedDeliveryAndDefersRetry(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	publisher := &crawlTestPublisher{ready: true, err: errors.New("broker unavailable")}
	service := &crawlService{db: db, publisher: publisher}
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT id,subject,payload FROM kb.crawl_processing_events").WillReturnRows(sqlmock.NewRows([]string{"id", "subject", "payload"}).AddRow(8, "kb.line-file-generated", `{"record_id":42}`))
	mock.ExpectExec("UPDATE kb.crawl_processing_events SET attempt_count").WithArgs(int64(8)).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	found, err := service.publishOne(context.Background(), t.TempDir())
	if !found || err == nil || publisher.calls != 1 {
		t.Fatalf("found=%v err=%v calls=%d", found, err, publisher.calls)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
func TestCrawlStagingActionRejectsEscapesAndMissingFiles(t *testing.T) {
	dir := t.TempDir()
	for _, payload := range []string{`{"pending_path":"/tmp/outside.pending","published_path":"/tmp/outside.docx"}`, `{"pending_path":"","published_path":""}`} {
		if err := publishCrawlStagedFile(dir, []byte(payload)); err == nil {
			t.Fatal("accepted staging escape")
		}
	}
	pending := filepath.Join(dir, "source.docx.pending")
	published := filepath.Join(dir, "source.docx")
	payload := []byte(`{"pending_path":"` + pending + `","published_path":"` + published + `"}`)
	if err := publishCrawlStagedFile(dir, payload); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing file treated as delivered: %v", err)
	}
	if err := os.WriteFile(pending, []byte("source"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := publishCrawlStagedFile(dir, payload); err != nil {
		t.Fatal(err)
	}
	if err := publishCrawlStagedFile(dir, payload); err != nil {
		t.Fatalf("publication replay failed: %v", err)
	}
}

package kbhandler

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
)

func recorderFixture(t *testing.T) (*sqlCrawlRecorder, sqlmock.Sqlmock, crawlWorkItem, crawlFetchedPage) {
	t.Helper()
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	recorder := newSQLCrawlRecorder(db, t.TempDir(), t.TempDir())
	item := crawlWorkItem{ID: 30, JobID: 20, KnowledgeStoreID: 10, UserID: "alice", RequestedURL: "https://example.org/a?utm_source=x", CanonicalURL: "https://example.org/a"}
	page := crawlFetchedPage{FinalURL: item.CanonicalURL, HTML: "<h1>Article</h1>", Markdown: "# Article\n\nText\n", Title: "Article", Version: "test-version", FetchedAt: time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)}
	return recorder, mock, item, page
}

func expectRecorderStart(mock sqlmock.Sqlmock, replay bool) {
	mock.ExpectBegin()
	mock.ExpectExec("SELECT pg_advisory_xact_lock").WillReturnResult(sqlmock.NewResult(0, 1))
	rows := sqlmock.NewRows([]string{"input_id", "state"})
	if replay {
		rows.AddRow(100, "collected")
	}
	mock.ExpectQuery("SELECT p.input_id, f.state").WillReturnRows(rows)
}

func expectRecorderPage(mock sqlmock.Sqlmock, fingerprint string) {
	rows := sqlmock.NewRows([]string{"id", "input_id", "fingerprint"})
	if fingerprint != "" {
		rows.AddRow(200, 100, fingerprint)
	}
	mock.ExpectQuery("SELECT id, input_id, fingerprint FROM kb.crawl_pages").WillReturnRows(rows)
}

func expectRecorderFinish(mock sqlmock.Sqlmock, event bool) {
	mock.ExpectQuery("INSERT INTO kb.crawl_fetches").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(300))
	mock.ExpectExec("UPDATE kb.crawl_fetches").WillReturnResult(sqlmock.NewResult(0, 1))
	if !event {
		mock.ExpectQuery("SELECT COALESCE").WithArgs(int64(100)).WillReturnRows(sqlmock.NewRows([]string{"processing_fetch_id"}).AddRow(299))
	}
	mock.ExpectExec("UPDATE kb.inputs").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("UPDATE kb.crawl_pages").WillReturnResult(sqlmock.NewResult(0, 1))
	if event {
		mock.ExpectQuery("INSERT INTO kb.crawl_processing_events").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(400))
	}
	mock.ExpectCommit()
}

func TestCrawlRecorderCreatesFilesAndOutboxAtomically(t *testing.T) {
	recorder, mock, item, page := recorderFixture(t)
	expectRecorderStart(mock, false)
	expectRecorderPage(mock, "")
	mock.ExpectQuery("INSERT INTO kb.inputs").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(100))
	mock.ExpectExec("INSERT INTO kb.knowledge_store_inputs").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery("INSERT INTO kb.crawl_pages").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(200))
	expectRecorderFinish(mock, true)
	result, err := recorder.Record(context.Background(), item, page)
	if err != nil || result.InputID != 100 || result.State != "collected" {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	dir := filepath.Join(recorder.artifactDir, "0", "100")
	for _, name := range []string{"web-300.html", "web-300.md", "web-300_markdown.txt", "web-300_markdown.origin"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("missing %s: %v", name, err)
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestCrawlRecorderUnchangedKeepsIdentityAndDoesNotQueueExtraction(t *testing.T) {
	recorder, mock, item, page := recorderFixture(t)
	expectRecorderStart(mock, false)
	expectRecorderPage(mock, crawlFingerprint(page.Markdown))
	expectRecorderFinish(mock, false)
	result, err := recorder.Record(context.Background(), item, page)
	if err != nil || result.InputID != 100 || result.State != "unchanged" {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	dir := filepath.Join(recorder.artifactDir, "0", "100")
	if _, err := os.Stat(filepath.Join(dir, "web-300.html")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "web-300_markdown.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unchanged was converted: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestCrawlRecorderReplayDoesNotWriteOrRequeue(t *testing.T) {
	recorder, mock, item, page := recorderFixture(t)
	expectRecorderStart(mock, true)
	mock.ExpectCommit()
	result, err := recorder.Record(context.Background(), item, page)
	if err != nil || result.InputID != 100 || result.State != "collected" {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	files, _ := os.ReadDir(recorder.artifactDir)
	if len(files) != 0 {
		t.Fatal("replay created files")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestCrawlRecorderOutboxFailureRollsBackAndRemovesNewFiles(t *testing.T) {
	recorder, mock, item, page := recorderFixture(t)
	expectRecorderStart(mock, false)
	expectRecorderPage(mock, "")
	mock.ExpectQuery("INSERT INTO kb.inputs").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(100))
	mock.ExpectExec("INSERT INTO kb.knowledge_store_inputs").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery("INSERT INTO kb.crawl_pages").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(200))
	mock.ExpectQuery("INSERT INTO kb.crawl_fetches").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(300))
	mock.ExpectExec("UPDATE kb.crawl_fetches").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("UPDATE kb.inputs").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("UPDATE kb.crawl_pages").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery("INSERT INTO kb.crawl_processing_events").WillReturnError(errors.New("outbox unavailable"))
	mock.ExpectRollback()
	if _, err := recorder.Record(context.Background(), item, page); err == nil {
		t.Fatal("outbox error ignored")
	}
	filepath.Walk(recorder.artifactDir, func(path string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			t.Errorf("orphaned file: %s", path)
		}
		return nil
	})
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestCrawlRecorderRejectsUnconfiguredStorage(t *testing.T) {
	recorder, mock, item, page := recorderFixture(t)
	recorder.artifactDir = ""
	if _, err := recorder.Record(context.Background(), item, page); err == nil || !strings.Contains(err.Error(), "ARTIFACT_DIR") {
		t.Fatalf("error=%v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestCrawlRecorderAmbiguousCommitRetainsCommittedFiles(t *testing.T) {
	recorder, mock, item, page := recorderFixture(t)
	expectRecorderStart(mock, false)
	expectRecorderPage(mock, "")
	mock.ExpectQuery("INSERT INTO kb.inputs").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(100))
	mock.ExpectExec("INSERT INTO kb.knowledge_store_inputs").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery("INSERT INTO kb.crawl_pages").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(200))
	mock.ExpectQuery("INSERT INTO kb.crawl_fetches").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(300))
	mock.ExpectExec("UPDATE kb.crawl_fetches").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("UPDATE kb.inputs").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("UPDATE kb.crawl_pages").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery("INSERT INTO kb.crawl_processing_events").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(400))
	mock.ExpectCommit().WillReturnError(errors.New("commit acknowledgement lost"))
	mock.ExpectQuery("SELECT p.input_id, f.state").WillReturnRows(sqlmock.NewRows([]string{"input_id", "state"}).AddRow(100, "collected"))
	result, err := recorder.Record(context.Background(), item, page)
	if err != nil || result.InputID != 100 || result.State != "collected" {
		t.Fatalf("reconciled=%+v err=%v", result, err)
	}
	if _, err := os.Stat(filepath.Join(recorder.artifactDir, "0", "100", "web-300.html")); err != nil {
		t.Fatal("committed HTML was deleted", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

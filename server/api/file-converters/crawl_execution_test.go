package fileconverters

import (
	"context"
	"encoding/json"
	"github.com/DATA-DOG/go-sqlmock"
	"os"
	"path/filepath"
	"testing"
)

type crawlExecutionStore struct {
	fakeStore
	fetchID int64
}

func (s *crawlExecutionStore) CurrentCrawlFetch(context.Context, int64) (int64, error) {
	return s.fetchID, nil
}

func TestCrawlPDFConversionPreservesExecutionAcrossRedelivery(t *testing.T) {
	t.Setenv("DOC_PROCESSOR_MODE", "auto")
	dir := t.TempDir()
	source := filepath.Join(dir, "page.pdf")
	parser := filepath.Join(dir, "page_opendata.json")
	if err := os.WriteFile(parser, []byte(`{"kids":[{"type":"paragraph","content":"first"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	store := &crawlExecutionStore{fetchID: 100, fakeStore: fakeStore{rec: InputRecord{ID: 42, DocOrigin: "web", Type: "pdf", ParserName: "opendata", FileName: source, ResultFilename: parser, UserID: "alice", StatusRaw: `[{"operation":"parsed","proc_status":"success"}]`}}}
	publisher := &fakePublisher{}
	service := NewService(store, nil)
	service.Publisher = publisher
	payload := []byte(`{"record_id":42,"type":"pdf","status":"success","user_id":"alice","force":true,"run_scope":"force","crawl_fetch_id":100,"llm_execution_key":"crawl-execution-a"}`)
	if err := service.HandleMessage(context.Background(), payload); err != nil {
		t.Fatal(err)
	}
	var event map[string]any
	if len(publisher.payloads) != 1 {
		t.Fatalf("published=%d", len(publisher.payloads))
	}
	if err := json.Unmarshal(publisher.payloads[0], &event); err != nil {
		t.Fatal(err)
	}
	if event["llm_execution_key"] != "crawl-execution-a" || event["crawl_fetch_id"] != float64(100) {
		t.Fatalf("lost crawl identity: %#v", event)
	}
	store.rec.StatusRaw = store.updatedStatus
	if err := os.Remove(parser); err != nil {
		t.Fatal(err)
	}
	if err := service.HandleMessage(context.Background(), payload); err != nil {
		t.Fatalf("redelivery attempted conversion: %v", err)
	}
	if len(publisher.payloads) != 1 || store.updateCalls != 1 {
		t.Fatalf("redelivery repeated work: publishes=%d updates=%d", len(publisher.payloads), store.updateCalls)
	}
	store.rec.StatusRaw = `[{"operation":"parsed","proc_status":"success"}]`
	store.fetchID = 101
	// A stale conversion arriving while the new fetch is pending must not mark
	// the new snapshot converted or suppress its eventual extraction event.
	if err := service.HandleMessage(context.Background(), payload); err != nil {
		t.Fatal(err)
	}
	if len(publisher.payloads) != 1 || store.updateCalls != 1 {
		t.Fatal("stale fetch converted the newer snapshot")
	}
	if err := os.WriteFile(parser, []byte(`{"kids":[{"type":"paragraph","content":"changed"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	next := []byte(`{"record_id":42,"type":"pdf","status":"success","user_id":"alice","force":true,"run_scope":"force","crawl_fetch_id":101,"llm_execution_key":"crawl-execution-b"}`)
	if err := service.HandleMessage(context.Background(), next); err != nil {
		t.Fatal(err)
	}
	if len(publisher.payloads) != 2 {
		t.Fatalf("new fetch was skipped: publishes=%d", len(publisher.payloads))
	}
	if err := json.Unmarshal(publisher.payloads[1], &event); err != nil {
		t.Fatal(err)
	}
	if event["llm_execution_key"] != "crawl-execution-b" || event["crawl_fetch_id"] != float64(101) {
		t.Fatalf("new fetch identity=%#v", event)
	}
}

func TestCrawlPDFConversionRejectsIncompleteIdentity(t *testing.T) {
	for _, body := range []string{`{"record_id":42,"crawl_fetch_id":1}`, `{"record_id":42,"crawl_fetch_id":-1,"llm_execution_key":"x"}`} {
		if _, err := ParseRequest([]byte(body)); err == nil {
			t.Fatalf("accepted incomplete crawl identity: %s", body)
		}
	}
}

func TestCurrentCrawlFetchUsesProcessingOwnerRatherThanLatestFetch(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectQuery(`SELECT COALESCE\(NULLIF\(doc_metadata #>> '\{web_fetch,processing_fetch_id\}'`).WithArgs(int64(42)).WillReturnRows(sqlmock.NewRows([]string{"processing_fetch_id"}).AddRow(100))
	id, err := (SQLStore{DB: db}).CurrentCrawlFetch(context.Background(), 42)
	if err != nil || id != 100 {
		t.Fatalf("processing owner=%d err=%v", id, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

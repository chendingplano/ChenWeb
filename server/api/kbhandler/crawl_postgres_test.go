package kbhandler

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	docprocessing "github.com/chendingplano/deepdoc/server/api/doc-processing"

	_ "github.com/lib/pq"
)

type crawlPostgresFetcher struct {
	calls   atomic.Int32
	started chan struct{}
	release chan struct{}
}

func (fetcher *crawlPostgresFetcher) Fetch(ctx context.Context, raw string) (crawlFetchedPage, error) {
	fetcher.calls.Add(1)
	select {
	case fetcher.started <- struct{}{}:
	default:
	}
	select {
	case <-ctx.Done():
		return crawlFetchedPage{}, ctx.Err()
	case <-fetcher.release:
	}
	return crawlFetchedPage{HTML: "<h1>Worker</h1>", Markdown: "# Worker " + raw, FinalURL: raw, Version: "test-worker", FetchedAt: time.Now().UTC()}, nil
}

// Run only against an explicitly disposable database. Network/model clients are
// fakes; database transactions, queue locks, files and migration SQL are real.
func TestCrawlPostgresRecordingAndRecovery(t *testing.T) {
	if os.Getenv("CRAWL_TEST_DB") != "1" {
		t.Skip("set CRAWL_TEST_DB=1 with PGDATABASE=crawler_test_* in a disposable database")
	}
	if !strings.HasPrefix(os.Getenv("PGDATABASE"), "crawler_test_") {
		t.Fatal("refusing non-disposable database")
	}
	db, err := sql.Open("postgres", "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(12)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	bootstrap := `DROP SCHEMA IF EXISTS kb CASCADE; CREATE SCHEMA kb;
 CREATE TABLE kb.knowledge_stores(id BIGINT PRIMARY KEY);
 CREATE TABLE kb.inputs(id BIGSERIAL PRIMARY KEY,user_id TEXT,home_knowledge_store_id BIGINT,requested_pipeline TEXT,processing_mode TEXT,type TEXT,title TEXT,doc_no TEXT,authors JSONB,public_info JSONB,private_info TEXT,notes TEXT,parser_name TEXT,staging_filename TEXT,file_name TEXT,md5 TEXT,status JSONB,source TEXT,doc_origin TEXT NOT NULL DEFAULT 'local' CHECK(doc_origin IN ('local','remote')),doc_metadata JSONB,modify_time TIMESTAMPTZ,result_filename TEXT,error_msg TEXT,backup_filename TEXT,pipeline_state TEXT DEFAULT 'completed');
 CREATE TABLE kb.knowledge_store_inputs(knowledge_store_id BIGINT,input_id BIGINT,added_by TEXT,UNIQUE(knowledge_store_id,input_id));
 INSERT INTO kb.knowledge_stores(id) VALUES(10);`
	if _, err := db.ExecContext(ctx, bootstrap); err != nil {
		t.Fatal(err)
	}
	migrations := []string{"20261207000004_create_crawl_jobs.sql", "20261207000006_create_crawl_page_records.sql", "20261207000007_add_crawl_worker_state.sql", "20261207000008_add_crawl_delivery_retry_and_site_limits.sql"}
	for _, name := range migrations {
		contents, err := os.ReadFile(filepath.Join("../../../project_migrations", name))
		if err != nil {
			t.Fatal(err)
		}
		up := strings.Split(string(contents), "-- +goose Down")[0]
		if _, err := db.ExecContext(ctx, up); err != nil {
			t.Fatalf("%s up: %v", name, err)
		}
	}
	recorder := newSQLCrawlRecorder(db, t.TempDir(), t.TempDir())
	publisher := &crawlTestPublisher{ready: true}
	service := &crawlService{db: db, recorder: recorder, publisher: publisher, config: crawlConfig{Retries: 2, Concurrency: 2}}
	urls := make([]string, 20)
	for i := range urls {
		urls[i] = fmt.Sprintf("https://example.org/article/%d", i)
	}
	pages, err := prepareCrawlURLs(urls, 200)
	if err != nil {
		t.Fatal(err)
	}
	recordJob := func(jobID int64, changed bool) {
		t.Helper()
		if err := createCrawlJob(ctx, db, jobID, 10, "alice", pages); err != nil {
			t.Fatal(err)
		}
		for range pages {
			item, _, err := service.claim(ctx, 0)
			if err != nil {
				t.Fatal(err)
			}
			markdown := "# Article\n\n" + item.CanonicalURL
			if changed {
				markdown += "\nChanged."
			}
			page := crawlFetchedPage{HTML: "<p>article</p>", Markdown: markdown, FinalURL: item.CanonicalURL, Version: "test-fetcher", FetchedAt: time.Now().UTC()}
			result, err := recorder.Record(ctx, item, page)
			if err != nil {
				t.Fatal(err)
			}
			if err := service.finish(ctx, item, 0, result, ""); err != nil {
				t.Fatal(err)
			}
		}
		var status string
		if err := db.QueryRowContext(ctx, `SELECT status FROM kb.crawl_jobs WHERE id=$1`, jobID).Scan(&status); err != nil || status != "completed" {
			t.Fatalf("job %d status %q %v", jobID, status, err)
		}
	}
	recordJob(100, false)
	for range pages {
		if found, err := service.publishOne(ctx, recorder.stagingDir); err != nil || !found {
			t.Fatalf("publish: %v %v", found, err)
		}
	}
	if publisher.calls != 20 {
		t.Fatalf("events=%d", publisher.calls)
	}
	var allPending bool
	if err := db.QueryRowContext(ctx, `SELECT bool_and(pipeline_state='pending') FROM kb.inputs`).Scan(&allPending); err != nil || !allPending {
		t.Fatal("published documents must stay pending until processing finishes", err)
	}
	// Broker acknowledgement does not complete document processing. A changed
	// source must remain blocked until the processor clears the pending state.
	if err := createCrawlJob(ctx, db, 90, 10, "alice", pages[:1]); err != nil {
		t.Fatal(err)
	}
	pendingItem, _, err := service.claim(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = recorder.Record(ctx, pendingItem, crawlFetchedPage{HTML: "<p>new</p>", Markdown: "Changed before processing", FinalURL: pendingItem.CanonicalURL, Version: "test-fetcher", FetchedAt: time.Now().UTC()})
	if !errors.Is(err, docprocessing.ErrDocumentBusy) {
		t.Fatalf("changed pending source was accepted: %v", err)
	}
	if err := service.finish(ctx, pendingItem, 0, crawlRecordResult{State: "failed"}, "processing still pending"); err != nil {
		t.Fatal(err)
	}
	recordJob(101, false)
	var processingOwner, latestFetch int64
	if err := db.QueryRowContext(ctx, `SELECT (doc_metadata #>> '{web_fetch,processing_fetch_id}')::bigint,(doc_metadata #>> '{web_fetch,crawl_fetch_id}')::bigint FROM kb.inputs WHERE source=$1`, urls[0]).Scan(&processingOwner, &latestFetch); err != nil {
		t.Fatal(err)
	}
	if processingOwner <= 0 || latestFetch <= processingOwner {
		t.Fatalf("unchanged fetch replaced processing owner: owner=%d latest=%d", processingOwner, latestFetch)
	}
	var unchanged, documents, events int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM kb.crawl_job_urls WHERE crawl_job_id=101 AND state='unchanged'`).Scan(&unchanged); err != nil {
		t.Fatal(err)
	}
	db.QueryRowContext(ctx, `SELECT count(*) FROM kb.inputs`).Scan(&documents)
	db.QueryRowContext(ctx, `SELECT count(*) FROM kb.crawl_processing_events`).Scan(&events)
	if unchanged != 20 || documents != 20 || events != 20 {
		t.Fatalf("unchanged=%d documents=%d events=%d", unchanged, documents, events)
	}
	// The fake publisher is not a processor; explicitly simulate completion.
	if _, err := db.ExecContext(ctx, `UPDATE kb.inputs SET pipeline_state='success'`); err != nil {
		t.Fatal(err)
	}
	var oldHTML string
	db.QueryRowContext(ctx, `SELECT html_filename FROM kb.crawl_fetches ORDER BY id LIMIT 1`).Scan(&oldHTML)
	pages = pages[:1]
	recordJob(102, true)
	var payload []byte
	if err := db.QueryRowContext(ctx, `SELECT payload FROM kb.crawl_processing_events WHERE published_at IS NULL`).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	var event map[string]any
	if err := json.Unmarshal(payload, &event); err != nil {
		t.Fatal(err)
	}
	if event["run_scope"] != "force" || event["force_clear"] != true || event["llm_execution_key"] == "" {
		t.Fatalf("changed event=%v", event)
	}
	if _, err := os.Stat(oldHTML); err != nil {
		t.Fatal("previous HTML lost", err)
	}
	db.QueryRowContext(ctx, `SELECT count(*) FROM kb.inputs`).Scan(&documents)
	if documents != 20 {
		t.Fatal("changed page created new record")
	}
	// Simulate a process dying after the recorder commit and before finalization.
	if err := createCrawlJob(ctx, db, 103, 10, "alice", pages); err != nil {
		t.Fatal(err)
	}
	item, _, err := service.claim(ctx, 7)
	if err != nil {
		t.Fatal(err)
	}
	result, err := recorder.Record(ctx, item, crawlFetchedPage{HTML: "<p>article</p>", Markdown: "# Article\n\n" + item.CanonicalURL + "\nChanged.", FinalURL: item.CanonicalURL, Version: "test-fetcher", FetchedAt: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.recoverRetiredSlots(ctx); err != nil {
		t.Fatal(err)
	}
	recovered, _, err := service.claim(ctx, 0)
	if err != nil || recovered.ID != item.ID {
		t.Fatalf("recovery: %+v %v", recovered, err)
	}
	previous, err := service.recorded(ctx, recovered.ID)
	if err != nil || previous != result {
		t.Fatalf("recorded recovery %+v %v", previous, err)
	}
	if err := service.finish(ctx, recovered, 0, previous, ""); err != nil {
		t.Fatal(err)
	}
	// PDF files go to the existing durable parser, never to Markdown conversion.
	pdfPages, _ := prepareCrawlURLs([]string{"https://example.org/download.pdf"}, 200)
	if err := createCrawlJob(ctx, db, 104, 10, "alice", pdfPages); err != nil {
		t.Fatal(err)
	}
	pdfItem, _, err := service.claim(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	pdfResult, err := recorder.Record(ctx, pdfItem, crawlFetchedPage{File: []byte("%PDF-1.4 fixture"), FileType: "pdf", Filename: "source.pdf", FinalURL: pdfItem.CanonicalURL, Version: "guarded-service-1.1.0", FetchedAt: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	var subject string
	var pdfPayload []byte
	if err := db.QueryRowContext(ctx, `SELECT subject,payload FROM kb.crawl_processing_events WHERE input_id=$1`, pdfResult.InputID).Scan(&subject, &pdfPayload); err != nil {
		t.Fatal(err)
	}
	var pdfEvent map[string]any
	json.Unmarshal(pdfPayload, &pdfEvent)
	if subject != "kb.pdf.staged" || pdfEvent["user_id"] != "alice" || pdfEvent["crawl_fetch_id"] == nil || pdfEvent["run_scope"] != "force" {
		t.Fatalf("wrong PDF path: %s %v", subject, pdfEvent)
	}
	if _, err := os.Stat(pdfEvent["file_name"].(string)); err != nil {
		t.Fatal(err)
	}
	if err := service.finish(ctx, pdfItem, 0, pdfResult, ""); err != nil {
		t.Fatal(err)
	}
	// An unchanged PDF refetch must not invalidate an in-flight conversion.
	originalPDFOwner := int64(pdfEvent["crawl_fetch_id"].(float64))
	if err := createCrawlJob(ctx, db, 105, 10, "alice", pdfPages); err != nil {
		t.Fatal(err)
	}
	pdfUnchangedItem, _, err := service.claim(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	pdfUnchanged, err := recorder.Record(ctx, pdfUnchangedItem, crawlFetchedPage{File: []byte("%PDF-1.4 fixture"), FileType: "pdf", Filename: "source.pdf", FinalURL: pdfUnchangedItem.CanonicalURL, Version: "guarded-service-1.1.0", FetchedAt: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	if pdfUnchanged.State != "unchanged" || pdfUnchanged.InputID != pdfResult.InputID {
		t.Fatalf("PDF identity changed: %+v", pdfUnchanged)
	}
	var currentPDFOwner int64
	if err := db.QueryRowContext(ctx, `SELECT (doc_metadata #>> '{web_fetch,processing_fetch_id}')::bigint FROM kb.inputs WHERE id=$1`, pdfResult.InputID).Scan(&currentPDFOwner); err != nil {
		t.Fatal(err)
	}
	if currentPDFOwner != originalPDFOwner {
		t.Fatalf("pending PDF processing invalidated: %d != %d", currentPDFOwner, originalPDFOwner)
	}
	if err := service.finish(ctx, pdfUnchangedItem, 0, pdfUnchanged, ""); err != nil {
		t.Fatal(err)
	}
	// Rate reservations use one database row across independent server objects.
	service.config.SiteInterval = time.Hour
	if err := service.waitForSite(ctx, "https://example.org/a"); err != nil {
		t.Fatal(err)
	}
	other := &crawlService{db: db, config: crawlConfig{SiteInterval: time.Hour}}
	shortCtx, shortCancel := context.WithTimeout(ctx, 20*time.Millisecond)
	err = other.waitForSite(shortCtx, "https://EXAMPLE.org:443/b")
	shortCancel()
	if err != context.DeadlineExceeded {
		t.Fatalf("cross-process rate limit was bypassed: %v", err)
	}
	var reserved bool
	if err := db.QueryRowContext(ctx, `SELECT next_request_at>now()+interval '1 hour' FROM kb.crawl_site_requests WHERE host='example.org'`).Scan(&reserved); err != nil || !reserved {
		t.Fatalf("shared reservation missing: %v", err)
	}
	// Competing processes cannot own the same worker slot simultaneously.
	workerPages, _ := prepareCrawlURLs([]string{"https://example.net/worker/a", "https://example.net/worker/b"}, 200)
	if err := createCrawlJob(ctx, db, 200, 10, "alice", workerPages); err != nil {
		t.Fatal(err)
	}
	fetcher := &crawlPostgresFetcher{started: make(chan struct{}, 4), release: make(chan struct{})}
	primary := &crawlService{db: db, fetcher: fetcher, recorder: recorder, config: crawlConfig{Retries: 2, Timeout: time.Second, Concurrency: 1}}
	secondary := &crawlService{db: db, fetcher: fetcher, recorder: recorder, config: primary.config}
	workCtx, stopWorkers := context.WithCancel(ctx)
	workersDone := make(chan struct{}, 2)
	go func() { primary.runSlot(workCtx, 0); workersDone <- struct{}{} }()
	go func() { secondary.runSlot(workCtx, 0); workersDone <- struct{}{} }()
	var shutdownOnce sync.Once
	shutdown := func() { shutdownOnce.Do(func() { stopWorkers(); <-workersDone; <-workersDone }) }
	defer shutdown()
	select {
	case <-fetcher.started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case <-fetcher.started:
		t.Fatal("two owners fetched concurrently in one global slot")
	case <-time.After(50 * time.Millisecond):
	}
	if primary.workers.Load()+secondary.workers.Load() != 1 {
		t.Fatal("worker slot ownership was not exclusive")
	}
	close(fetcher.release)
	for {
		var status string
		if err := db.QueryRowContext(ctx, `SELECT status FROM kb.crawl_jobs WHERE id=200`).Scan(&status); err != nil {
			t.Fatal(err)
		}
		if status == "completed" {
			break
		}
		if !crawlWait(ctx, 10*time.Millisecond) {
			t.Fatal(ctx.Err())
		}
	}
	shutdown()
	if fetcher.calls.Load() != 2 {
		t.Fatalf("fetch count=%d", fetcher.calls.Load())
	}
	// Verify all migration reversals, then reapply on retained document records.
	for i := len(migrations) - 1; i >= 0; i-- {
		contents, _ := os.ReadFile(filepath.Join("../../../project_migrations", migrations[i]))
		down := strings.Split(string(contents), "-- +goose Down")[1]
		if _, err := db.ExecContext(ctx, down); err != nil {
			t.Fatalf("%s down: %v", migrations[i], err)
		}
	}
	for _, name := range migrations {
		contents, _ := os.ReadFile(filepath.Join("../../../project_migrations", name))
		up := strings.Split(string(contents), "-- +goose Down")[0]
		if _, err := db.ExecContext(ctx, up); err != nil {
			t.Fatalf("%s reapply: %v", name, err)
		}
	}
}

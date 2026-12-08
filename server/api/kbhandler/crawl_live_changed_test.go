package kbhandler

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	docprocessing "github.com/chendingplano/deepdoc/server/api/doc-processing"
	fileconverters "github.com/chendingplano/deepdoc/server/api/file-converters"
	"github.com/chendingplano/deepdoc/server/api/llmusage"
	appconfig "github.com/chendingplano/deepdoc/server/cmd/config"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/idmanager"
	"github.com/chendingplano/shared/go/api/loggerutil"
	"github.com/lib/pq"
)

// crawlChangedMarker is appended to the second real fetch so the page's
// fingerprint changes under test control. No public URL keeps its identity
// while its content changes on request: tracking parameters and fragments are
// removed by URL normalization.
const crawlChangedMarker = "Controlled acceptance revision: the sample holder is calibrated every 30 days."

func crawlLiveSetup(t *testing.T, ctx context.Context, flowName, logID string) (root string) {
	t.Helper()
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	logger := loggerutil.CreateDefaultLogger(logID)
	t.Cleanup(logger.Close)
	if err = appconfig.LoadConfig(context.WithValue(ctx, ApiTypes.CallFlowKey, flowName), logger, filepath.Join(root, "config.toml")); err != nil {
		t.Fatal(crawlLiveSafe(err))
	}
	if ApiTypes.ProjectDBHandle == nil || ApiTypes.SharedDBHandle == nil {
		t.Fatal("live acceptance database pools unavailable (MID-20261208-42)")
	}
	return root
}

// TestCrawlLiveChangedSource collects one real page, processes it fully, then
// records the same real page with a controlled added paragraph and verifies WC-9:
// same document, previous raw HTML retained, forced cleanup and real reprocessing.
func TestCrawlLiveChangedSource(t *testing.T) {
	pageURL := os.Getenv("CRAWL_LIVE_CHANGED_URL")
	if os.Getenv("CRAWL_LIVE_ACCEPTANCE") != "1" || pageURL == "" {
		t.Skip("set CRAWL_LIVE_ACCEPTANCE=1 and CRAWL_LIVE_CHANGED_URL for the changed-source run (MID-20261208-53)")
	}
	for _, key := range []string{"CRAWLER_SERVICE_URL", "CRAWLER_SERVICE_TOKEN"} {
		if os.Getenv(key) == "" {
			t.Fatalf("set %s for changed-source acceptance (MID-20261208-57)", key)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	crawlLiveSetup(t, ctx, "crawl-changed-acceptance", "20261208-417")
	db := ApiTypes.ProjectDBHandle
	const userID = "crawl-acceptance"
	ids, err := idmanager.New(ApiTypes.SharedDBHandle, "crawl-live-acceptance")
	if err != nil {
		t.Fatal(err)
	}
	firstJob, err := allocateCrawlJobID(ctx, ids)
	if err != nil {
		t.Fatal(err)
	}
	label := "crawl-changed-" + strconv.FormatInt(firstJob, 10)
	artifact, err := filepath.Abs(filepath.Join(os.Getenv("ARTIFACT_DIR"), "acceptance", label))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(artifact, 0750); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ARTIFACT_DIR", artifact)
	t.Setenv("DOC_PROCESSOR_MODE", "auto")
	report := map[string]any{"status": "running", "artifact_directory": artifact, "url": pageURL, "user_id": userID, "marker": crawlChangedMarker}
	reportFile := filepath.Join(artifact, "changed-acceptance-report.json")
	save := func() {
		data, e := json.MarshalIndent(report, "", "  ")
		if e == nil {
			_ = os.WriteFile(reportFile, append(data, '\n'), 0600)
		}
	}
	defer func() {
		if t.Failed() {
			report["status"] = "failed"
		}
		save()
		t.Logf("private changed-source report: %s (MID-20261208-96)", reportFile)
	}()
	var storeID int64
	if err = db.QueryRowContext(ctx, `INSERT INTO kb.knowledge_stores(name,status,access_role,description) VALUES($1,'active','["admin"]'::jsonb,'Isolated changed-source crawler acceptance') RETURNING id`, label).Scan(&storeID); err != nil {
		t.Fatal(err)
	}
	report["knowledge_store_id"] = storeID
	save()
	processors := []string{"generate_summaries", "extract_provisions"}
	runtime, err := docprocessing.NewProductionRuntime(docprocessing.ProductionRuntimeOptions{Logger: loggerutil.CreateDefaultLogger("20261208-583"), RequiredProcessors: processors, DefaultProcessors: processors})
	if err != nil {
		t.Fatal(crawlLiveSafe(err))
	}
	if err = llmusage.InstallDefaultSink(); err != nil {
		t.Fatal(err)
	}
	bus, err := fileconverters.NewNATSSubscriber(os.Getenv("NATS_URL"))
	if err != nil {
		t.Fatal(crawlLiveSafe(err))
	}
	defer bus.Close()
	subject := label + ".line-file-generated"
	if err = bus.EnsureStream(label, subject); err != nil {
		t.Fatal(crawlLiveSafe(err))
	}
	consumerCtx, stopConsumer := context.WithCancel(ctx)
	defer stopConsumer()
	outcomes := make(chan crawlLiveProcessingResult, 4)
	go func() {
		_ = bus.SubscribeConcurrent(consumerCtx, subject, label, 1, func(callCtx context.Context, payload []byte) error {
			var event struct {
				RecordID int64 `json:"record_id"`
			}
			if e := json.Unmarshal(payload, &event); e != nil {
				return e
			}
			var own bool
			if e := db.QueryRowContext(callCtx, `SELECT home_knowledge_store_id=$2 AND doc_origin='web' FROM kb.inputs WHERE id=$1`, event.RecordID, storeID).Scan(&own); e != nil {
				return e
			}
			if !own {
				return errors.New("changed-source acceptance rejected unrelated input (MID-20261208-37)")
			}
			e := runtime.Control.RunEvent(callCtx, payload)
			if errors.Is(e, docprocessing.ErrDocumentBusy) {
				return e
			}
			select {
			case outcomes <- crawlLiveProcessingResult{event.RecordID, e}:
			case <-callCtx.Done():
			}
			return nil
		})
	}()
	client, err := newCrawl4AIClient(os.Getenv("CRAWLER_SERVICE_URL"), os.Getenv("CRAWLER_SERVICE_TOKEN"), crawlFetchLimits{Timeout: 60 * time.Second, MaxBytes: 20 * 1024 * 1024})
	if err != nil {
		t.Fatal(err)
	}
	fetcher := newSelectedPageFetcher(client)
	fetcher.waitRequest = (&crawlService{db: db, config: crawlConfig{SiteInterval: time.Second}}).waitForSite
	recorder := newSQLCrawlRecorder(db, artifact, filepath.Join(artifact, "staging"))
	prepared, err := prepareCrawlURLs([]string{pageURL}, 200)
	if err != nil {
		t.Fatal(err)
	}
	// collect runs one job: real fetch, optional controlled change, record, publish, process.
	collect := func(jobID int64, change bool) (crawlRecordResult, map[string]any) {
		t.Helper()
		if e := createCrawlJob(ctx, db, jobID, storeID, userID, prepared); e != nil {
			t.Fatal(e)
		}
		item := crawlWorkItem{JobID: jobID, KnowledgeStoreID: storeID, UserID: userID}
		if e := db.QueryRowContext(ctx, `SELECT id,requested_url,canonical_url FROM kb.crawl_job_urls WHERE crawl_job_id=$1`, jobID).Scan(&item.ID, &item.RequestedURL, &item.CanonicalURL); e != nil {
			t.Fatal(e)
		}
		page, e := fetcher.Fetch(ctx, item.CanonicalURL)
		if e != nil {
			t.Fatal(crawlLiveSafe(e))
		}
		if len(page.File) > 0 {
			t.Fatal("changed-source URL returned a native document (MID-20261208-76)")
		}
		if change {
			page.Markdown = strings.TrimRight(page.Markdown, "\n") + "\n\n" + crawlChangedMarker + "\n"
			if i := strings.LastIndex(page.HTML, "</body>"); i >= 0 {
				page.HTML = page.HTML[:i] + "<p>" + crawlChangedMarker + "</p>" + page.HTML[i:]
			} else {
				page.HTML += "<p>" + crawlChangedMarker + "</p>"
			}
		}
		result, e := recorder.Record(ctx, item, page)
		if e != nil {
			t.Fatal(crawlLiveSafe(e))
		}
		if result.State != "collected" {
			t.Fatalf("expected collected, got %s (MID-20261208-91)", result.State)
		}
		var eventID int64
		var payload []byte
		if e = db.QueryRowContext(ctx, `SELECT id,payload FROM kb.crawl_processing_events WHERE input_id=$1 AND published_at IS NULL`, result.InputID).Scan(&eventID, &payload); e != nil {
			t.Fatal(e)
		}
		var event map[string]any
		if e = json.Unmarshal(payload, &event); e != nil {
			t.Fatal(e)
		}
		event["operation"] = processors
		encoded, e := json.Marshal(event)
		if e != nil {
			t.Fatal(e)
		}
		if e = bus.PublishDurableWithID(ctx, subject, encoded, "crawl-changed-event/"+strconv.FormatInt(eventID, 10)); e != nil {
			t.Fatal(crawlLiveSafe(e))
		}
		if _, e = db.ExecContext(ctx, `UPDATE kb.crawl_processing_events SET published_at=now() WHERE id=$1`, eventID); e != nil {
			t.Fatal(e)
		}
		if _, e = db.ExecContext(ctx, `UPDATE kb.crawl_job_urls SET state=$1,input_id=$2 WHERE id=$3`, result.State, result.InputID, item.ID); e != nil {
			t.Fatal(e)
		}
		select {
		case outcome := <-outcomes:
			if outcome.err != nil || outcome.id != result.InputID {
				t.Fatalf("processing input %d failed: %s (MID-20261208-19)", outcome.id, crawlLiveSafe(outcome.err))
			}
		case <-ctx.Done():
			t.Fatal("changed-source processing timed out (MID-20261208-22)")
		}
		if _, e = db.ExecContext(ctx, `UPDATE kb.crawl_jobs SET status='completed',completed_at=now() WHERE id=$1`, jobID); e != nil {
			t.Fatal(e)
		}
		return result, event
	}
	first, firstEvent := collect(firstJob, false)
	if firstEvent["run_scope"] != nil || firstEvent["force_clear"] != nil {
		t.Fatal("first collection must not request forced reprocessing (MID-20261208-31)")
	}
	before, err := crawlLiveEvidence(ctx, db, first.InputID, storeID)
	if err != nil {
		t.Fatal(crawlLiveSafe(err))
	}
	var callsBefore int
	if err = db.QueryRowContext(ctx, `SELECT count(*) FROM public.llm_usage_event WHERE record_id=$1 AND user_id=$2`, first.InputID, userID).Scan(&callsBefore); err != nil {
		t.Fatal(err)
	}
	report["first"] = map[string]any{"job_id": firstJob, "evidence": before, "model_calls": callsBefore}
	save()
	secondJob, err := allocateCrawlJobID(ctx, ids)
	if err != nil {
		t.Fatal(err)
	}
	changedAt := time.Now()
	second, secondEvent := collect(secondJob, true)
	if second.InputID != first.InputID {
		t.Fatalf("changed page created document %d instead of updating %d (MID-20261208-50)", second.InputID, first.InputID)
	}
	if secondEvent["run_scope"] != "force" || secondEvent["force_clear"] != true {
		t.Fatal("changed page did not request forced cleanup and reprocessing (MID-20261208-53)")
	}
	after, err := crawlLiveEvidence(ctx, db, second.InputID, storeID)
	if err != nil {
		t.Fatal(crawlLiveSafe(err))
	}
	// Both fetches keep their own raw HTML; only the second contains the change.
	rows, err := db.QueryContext(ctx, `SELECT f.html_filename,f.fingerprint FROM kb.crawl_fetches f JOIN kb.crawl_pages p ON p.id=f.crawl_page_id WHERE p.input_id=$1 ORDER BY f.id`, first.InputID)
	if err != nil {
		t.Fatal(err)
	}
	var htmlFiles, fingerprints []string
	for rows.Next() {
		var name, fingerprint string
		if err = rows.Scan(&name, &fingerprint); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		htmlFiles = append(htmlFiles, name)
		fingerprints = append(fingerprints, fingerprint)
	}
	rows.Close()
	if len(htmlFiles) != 2 || htmlFiles[0] == htmlFiles[1] || fingerprints[0] == fingerprints[1] {
		t.Fatalf("expected two fetches with distinct raw HTML and fingerprints, got %d (MID-20261208-76)", len(htmlFiles))
	}
	for i, name := range htmlFiles {
		data, e := os.ReadFile(name)
		if e != nil {
			t.Fatalf("raw HTML of fetch %d is missing (MID-20261208-81)", i+1)
		}
		if strings.Contains(string(data), crawlChangedMarker) != (i == 1) {
			t.Fatalf("raw HTML of fetch %d has unexpected content (MID-20261208-84)", i+1)
		}
	}
	// Forced cleanup: one chunk run and every summary come from the reprocessing
	// run. Chunk rows hold line ranges, so the change is checked in the line file.
	var oldChunks, chunkRuns, oldSummaries, callsAfter int
	var lineFile string
	if err = db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM kb.chunks WHERE source_record_id=$1 AND create_time<$2),(SELECT count(*) FROM kb.chunks WHERE source_record_id=$1),(SELECT count(*) FROM kb.summaries WHERE input_record_id=$1 AND created_at<$2),(SELECT count(*) FROM public.llm_usage_event WHERE record_id=$1 AND user_id=$3),(SELECT COALESCE(result_filename,'') FROM kb.inputs WHERE id=$1)`, first.InputID, changedAt, userID).Scan(&oldChunks, &chunkRuns, &oldSummaries, &callsAfter, &lineFile); err != nil {
		t.Fatal(err)
	}
	lines, err := os.ReadFile(lineFile)
	lineHasChange := err == nil && strings.Contains(string(lines), "calibrated every 30 days")
	report["second"] = map[string]any{"job_id": secondJob, "evidence": after, "model_calls_total": callsAfter, "chunk_runs": chunkRuns, "chunk_runs_before_change_remaining": oldChunks, "summaries_before_change_remaining": oldSummaries, "line_file_has_change": lineHasChange, "raw_html_files": len(htmlFiles)}
	save()
	if oldChunks != 0 || chunkRuns != 1 || oldSummaries != 0 {
		t.Fatalf("forced cleanup left %d of %d chunk runs and %d summaries from the first run (MID-20261208-99)", oldChunks, chunkRuns, oldSummaries)
	}
	if !lineHasChange {
		t.Fatal("the reprocessed line file does not contain the changed content (MID-20261208-02)")
	}
	if callsAfter <= callsBefore {
		t.Fatal("changed page ran no new model calls (MID-20261208-05)")
	}
	var events int
	if err = db.QueryRowContext(ctx, `SELECT count(*) FROM kb.crawl_processing_events WHERE input_id=$1`, first.InputID).Scan(&events); err != nil || events != 2 {
		t.Fatalf("expected two processing events, got %d (MID-20261208-09) %v", events, err)
	}
	report["status"] = "passed_changed_source"
}

// TestCrawlLiveNativeUnchanged refetches the native fixtures of a passed native
// report into its store: both must be unchanged, with no new events or model calls.
func TestCrawlLiveNativeUnchanged(t *testing.T) {
	filename := os.Getenv("CRAWL_LIVE_NATIVE_REPORT")
	if os.Getenv("CRAWL_LIVE_ACCEPTANCE") != "1" || filename == "" {
		t.Skip("set CRAWL_LIVE_ACCEPTANCE=1 and CRAWL_LIVE_NATIVE_REPORT for the native refetch (MID-20261208-19)")
	}
	data, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	var native struct {
		Status   string            `json:"status"`
		StoreID  int64             `json:"knowledge_store_id"`
		UserID   string            `json:"user_id"`
		InputIDs []int64           `json:"input_ids"`
		URLs     map[string]string `json:"urls"`
	}
	if err = json.Unmarshal(data, &native); err != nil || native.Status != "passed_native_pdf_and_word" || len(native.InputIDs) != 2 {
		t.Fatal("native refetch requires a passed native report (MID-20261208-33)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	crawlLiveSetup(t, ctx, "crawl-native-unchanged", "20261208-726")
	db := ApiTypes.ProjectDBHandle
	count := func() (events, calls int) {
		t.Helper()
		if e := db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM kb.crawl_processing_events WHERE input_id=ANY($1)),(SELECT count(*) FROM public.llm_usage_event WHERE record_id=ANY($1))`, pq.Array(native.InputIDs)).Scan(&events, &calls); e != nil {
			t.Fatal(e)
		}
		return
	}
	eventsBefore, callsBefore := count()
	ids, err := idmanager.New(ApiTypes.SharedDBHandle, "crawl-live-acceptance")
	if err != nil {
		t.Fatal(err)
	}
	jobID, err := allocateCrawlJobID(ctx, ids)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := prepareCrawlURLs([]string{native.URLs["pdf"], native.URLs["docx"]}, 200)
	if err != nil {
		t.Fatal(err)
	}
	if err = createCrawlJob(ctx, db, jobID, native.StoreID, native.UserID, prepared); err != nil {
		t.Fatal(err)
	}
	client, err := newCrawl4AIClient(os.Getenv("CRAWLER_SERVICE_URL"), os.Getenv("CRAWLER_SERVICE_TOKEN"), crawlFetchLimits{Timeout: 60 * time.Second, MaxBytes: 20 * 1024 * 1024})
	if err != nil {
		t.Fatal(err)
	}
	fetcher := newSelectedPageFetcher(client)
	fetcher.waitRequest = (&crawlService{db: db, config: crawlConfig{SiteInterval: time.Second}}).waitForSite
	artifact := filepath.Dir(filename)
	recorder := newSQLCrawlRecorder(db, artifact, filepath.Join(artifact, "staging"))
	rows, err := db.QueryContext(ctx, `SELECT id,requested_url,canonical_url FROM kb.crawl_job_urls WHERE crawl_job_id=$1 ORDER BY id`, jobID)
	if err != nil {
		t.Fatal(err)
	}
	var items []crawlWorkItem
	for rows.Next() {
		item := crawlWorkItem{JobID: jobID, KnowledgeStoreID: native.StoreID, UserID: native.UserID}
		if err = rows.Scan(&item.ID, &item.RequestedURL, &item.CanonicalURL); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		items = append(items, item)
	}
	rows.Close()
	owned := map[int64]bool{native.InputIDs[0]: true, native.InputIDs[1]: true}
	for _, item := range items {
		page, e := fetcher.Fetch(ctx, item.CanonicalURL)
		if e != nil {
			t.Fatal(crawlLiveSafe(e))
		}
		result, e := recorder.Record(ctx, item, page)
		if e != nil {
			t.Fatal(crawlLiveSafe(e))
		}
		if result.State != "unchanged" || !owned[result.InputID] {
			t.Fatalf("native refetch: state=%s input=%d (MID-20261208-95)", result.State, result.InputID)
		}
		if _, e = db.ExecContext(ctx, `UPDATE kb.crawl_job_urls SET state=$1,input_id=$2 WHERE id=$3`, result.State, result.InputID, item.ID); e != nil {
			t.Fatal(e)
		}
	}
	if _, err = db.ExecContext(ctx, `UPDATE kb.crawl_jobs SET status='completed',completed_at=now() WHERE id=$1`, jobID); err != nil {
		t.Fatal(err)
	}
	eventsAfter, callsAfter := count()
	if eventsAfter != eventsBefore || callsAfter != callsBefore {
		t.Fatalf("native refetch created work: events %d→%d, calls %d→%d (MID-20261208-06)", eventsBefore, eventsAfter, callsBefore, callsAfter)
	}
	t.Logf("native refetch passed: job %d, 2 unchanged, events %d, model calls %d (MID-20261208-08)", jobID, eventsAfter, callsAfter)
}

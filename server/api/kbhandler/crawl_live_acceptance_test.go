package kbhandler

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	docprocessing "github.com/chendingplano/deepdoc/server/api/doc-processing"
	fileconverters "github.com/chendingplano/deepdoc/server/api/file-converters"
	"github.com/chendingplano/deepdoc/server/api/llmusage"
	"github.com/chendingplano/deepdoc/server/api/searchengine"
	appconfig "github.com/chendingplano/deepdoc/server/cmd/config"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/idmanager"
	"github.com/chendingplano/shared/go/api/loggerutil"
	"github.com/lib/pq"
)

// This test makes paid model calls and writes its own store/documents when explicitly
// enabled. It never starts global consumers, sets rollout flags, or migrates schemas.
// Run from ChenWeb with mise so the existing private environment is inherited:
// CRAWL_LIVE_ACCEPTANCE=1 \
// CRAWLER_SERVICE_URL=<verified-service-or-private-tunnel> \
// mise exec -- go test ./server/api/kbhandler -run '^TestCrawlLiveAcceptance$' -count=1 -timeout=90m
// Supply secrets through the launch environment, never command-line arguments.
// An optional CRAWL_LIVE_URLS_FILE overrides the twenty redistributable manual pages.
func TestCrawlLiveAcceptance(t *testing.T) {
	if os.Getenv("CRAWL_LIVE_ACCEPTANCE") != "1" {
		t.Skip("set CRAWL_LIVE_ACCEPTANCE=1 to authorize real fetching, model calls and isolated acceptance data (MID-20261208-36)")
	}
	for _, key := range []string{"CRAWLER_SERVICE_URL", "CRAWLER_SERVICE_TOKEN", "NATS_URL", "ARTIFACT_DIR", "MODEL_DEF_FILE", "PG_HOST", "PG_PORT", "PG_DB_NAME", "PG_USER_NAME", "PG_PASSWORD"} {
		if strings.TrimSpace(os.Getenv(key)) == "" {
			t.Fatalf("set %s before live acceptance (MID-20261208-40)", key)
		}
	}
	userID := strings.TrimSpace(os.Getenv("CRAWL_LIVE_USER_ID"))
	if userID == "" {
		userID = "crawl-acceptance"
	}
	if strings.EqualFold(strings.TrimSpace(os.Getenv("CRAWLER_ENABLED")), "true") {
		t.Fatal("keep the global crawler disabled during private acceptance (MID-20261208-48)")
	}
	if userID == "-" {
		t.Fatal("live acceptance requires an explicit attributed user (MID-20261208-51)")
	}
	urls, err := crawlLiveURLs(os.Getenv("CRAWL_LIVE_URLS_FILE"))
	if err != nil {
		t.Fatal(crawlLiveSafe(err))
	}
	prepared, err := prepareCrawlURLs(urls, 200)
	if err != nil || len(prepared) != 20 {
		t.Fatalf("provide exactly twenty distinct public page URLs (MID-20261208-59): %v", err)
	}
	timeout := 80 * time.Minute
	if raw := os.Getenv("CRAWL_LIVE_TIMEOUT"); raw != "" {
		timeout, err = time.ParseDuration(raw)
		if err != nil || timeout <= 0 {
			t.Fatal("invalid CRAWL_LIVE_TIMEOUT (MID-20261208-65)")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	logger := loggerutil.CreateDefaultLogger("20261208-684")
	defer logger.Close()
	oldProject, oldShared := ApiTypes.ProjectDBHandle, ApiTypes.SharedDBHandle
	t.Cleanup(func() { ApiTypes.ProjectDBHandle = oldProject; ApiTypes.SharedDBHandle = oldShared })
	configPath, err := filepath.Abs("../../../config.toml")
	if err != nil {
		t.Fatal(crawlLiveSafe(err))
	}
	if err = appconfig.LoadConfig(context.WithValue(ctx, ApiTypes.CallFlowKey, "crawl-live-acceptance"), logger, configPath); err != nil {
		t.Fatal(crawlLiveSafe(err))
	}
	db := ApiTypes.ProjectDBHandle
	if db == nil || ApiTypes.SharedDBHandle == nil {
		t.Fatal("live acceptance requires centralized database pools (MID-20261208-83)")
	}
	// LoadConfig opens the same centralized pools as the application. Do not call
	// RunMigrations: missing prerequisites must fail without changing other data.
	for _, table := range []string{"kb.crawl_fetches", "kb.crawl_processing_events", "kb.crawl_site_requests", "kb.summaries", "kb.provisions", "kb.search_artifacts"} {
		var present bool
		if err = db.QueryRowContext(ctx, `SELECT to_regclass($1) IS NOT NULL`, table).Scan(&present); err != nil || !present {
			t.Fatalf("missing acceptance prerequisite %s (MID-20261208-90)", table)
		}
	}
	ids, err := idmanager.New(ApiTypes.SharedDBHandle, "crawl-live-acceptance")
	if err != nil {
		t.Fatal(crawlLiveSafe(err))
	}
	firstJob, err := allocateCrawlJobID(ctx, ids)
	if err != nil {
		t.Fatal(crawlLiveSafe(err))
	}
	label := "crawl-live-" + strconv.FormatInt(firstJob, 10)
	artifactRoot, err := filepath.Abs(filepath.Join(os.Getenv("ARTIFACT_DIR"), "acceptance", label))
	if err != nil {
		t.Fatal(crawlLiveSafe(err))
	}
	if err = os.MkdirAll(artifactRoot, 0750); err != nil {
		t.Fatal(crawlLiveSafe(err))
	}
	t.Setenv("ARTIFACT_DIR", artifactRoot)
	t.Setenv("DOC_PROCESSOR_MODE", "auto")
	report := crawlLiveReport{StartedAt: time.Now().UTC(), UserID: userID, ArtifactDirectory: artifactRoot, ReportFile: filepath.Join(artifactRoot, "acceptance-report.json"), Stream: label, Subject: "crawl.acceptance." + strconv.FormatInt(firstJob, 10) + ".line-file-generated", ChangedCheck: "not run: selected public pages are outside test control", NativeCheck: "not run: PDF and Word handoffs require separate acceptance", SourceLicense: "https://www.gnu.org/software/coreutils/manual/html_node/GNU-Free-Documentation-License.html", URLs: urls}
	save := func() {
		report.CompletedAt = time.Now().UTC()
		data, e := json.MarshalIndent(report, "", "  ")
		if e == nil {
			_ = os.WriteFile(report.ReportFile, append(data, '\n'), 0600)
		}
	}
	defer func() {
		if t.Failed() {
			report.Status = "failed"
		}
		save()
		t.Logf("private live acceptance report: %s (MID-20261208-24)", report.ReportFile)
	}()
	save()
	if err = db.QueryRowContext(ctx, `INSERT INTO kb.knowledge_stores (name,status,access_role,description) VALUES ($1,'active','["admin"]'::jsonb,$2) RETURNING id`, label, "Isolated live crawler acceptance: "+label).Scan(&report.StoreID); err != nil {
		t.Fatal(crawlLiveSafe(err))
	}
	save()
	// Explicit runtime selection includes real summaries and extraction regardless
	// of the operator's unrelated default optional processor selection.
	processors := []string{"generate_summaries", "extract_provisions"}
	runtime, err := docprocessing.NewProductionRuntime(docprocessing.ProductionRuntimeOptions{Logger: logger, RequiredProcessors: processors, DefaultProcessors: processors})
	if err != nil {
		t.Fatal(crawlLiveSafe(err))
	}
	for _, required := range processors {
		found := false
		for _, processor := range runtime.Processors {
			if processor.Name() == required {
				found = true
			}
		}
		if !found {
			t.Fatalf("required acceptance processor %s was not initialized (MID-20261208-46)", required)
		}
	}
	if err = llmusage.InstallDefaultSink(); err != nil {
		t.Fatal(crawlLiveSafe(err))
	}
	subscriber, err := fileconverters.NewNATSSubscriber(os.Getenv("NATS_URL"))
	if err != nil {
		t.Fatal(crawlLiveSafe(err))
	}
	defer subscriber.Close()
	if err = subscriber.EnsureStream(report.Stream, report.Subject); err != nil {
		t.Fatal(crawlLiveSafe(err))
	}
	consumerCtx, stopConsumer := context.WithCancel(ctx)
	defer stopConsumer()
	outcomes := make(chan crawlLiveProcessingResult, 64)
	subscriptionDone := make(chan error, 1)
	go func() {
		subscriptionDone <- subscriber.SubscribeConcurrent(consumerCtx, report.Subject, label, 1, func(callCtx context.Context, payload []byte) error {
			var event struct {
				RecordID int64  `json:"record_id"`
				UserID   string `json:"user_id"`
			}
			if e := json.Unmarshal(payload, &event); e != nil {
				return e
			}
			var own bool
			e := db.QueryRowContext(callCtx, `SELECT EXISTS(SELECT 1 FROM kb.inputs i JOIN kb.knowledge_store_inputs m ON m.input_id=i.id WHERE i.id=$1 AND i.user_id=$2 AND m.knowledge_store_id=$3)`, event.RecordID, userID, report.StoreID).Scan(&own)
			if e != nil {
				return e
			}
			if !own || event.UserID != userID {
				return fmt.Errorf("private acceptance consumer rejected unrelated input (MID-20261208-79)")
			}
			e = runtime.Control.RunEvent(callCtx, payload)
			select {
			case outcomes <- crawlLiveProcessingResult{event.RecordID, e}:
			case <-callCtx.Done():
			}
			// Keep failed model runs reviewable without automatically repeating paid calls.
			return nil
		})
	}()
	readyCtx, stopReady := context.WithTimeout(ctx, 15*time.Second)
	for subscriber.CheckHealth(readyCtx) != nil {
		select {
		case e := <-subscriptionDone:
			stopReady()
			t.Fatalf("acceptance consumer failed: %v", e)
		case <-readyCtx.Done():
			stopReady()
			t.Fatal("private acceptance consumer did not bind (MID-20261208-98)")
		case <-time.After(100 * time.Millisecond):
		}
	}
	stopReady()
	client, err := newCrawl4AIClient(os.Getenv("CRAWLER_SERVICE_URL"), os.Getenv("CRAWLER_SERVICE_TOKEN"), crawlFetchLimits{Timeout: 60 * time.Second, MaxBytes: 20 * 1024 * 1024})
	if err != nil {
		t.Fatal(crawlLiveSafe(err))
	}
	fetcher := newSelectedPageFetcher(client)
	fetcher.waitRequest = (&crawlService{db: db, config: crawlConfig{SiteInterval: time.Second}}).waitForSite
	recorder := newSQLCrawlRecorder(db, artifactRoot, filepath.Join(artifactRoot, "staging"))
	recordJob := func(jobID int64, expected string) {
		t.Helper()
		if e := createCrawlJob(ctx, db, jobID, report.StoreID, userID, prepared); e != nil {
			t.Fatal(crawlLiveSafe(e))
		}
		report.JobIDs = append(report.JobIDs, jobID)
		save()
		rows, e := db.QueryContext(ctx, `SELECT id,requested_url,canonical_url FROM kb.crawl_job_urls WHERE crawl_job_id=$1 ORDER BY id`, jobID)
		if e != nil {
			t.Fatal(crawlLiveSafe(e))
		}
		var items []crawlWorkItem
		for rows.Next() {
			item := crawlWorkItem{JobID: jobID, KnowledgeStoreID: report.StoreID, UserID: userID}
			if e = rows.Scan(&item.ID, &item.RequestedURL, &item.CanonicalURL); e != nil {
				rows.Close()
				t.Fatal(crawlLiveSafe(e))
			}
			items = append(items, item)
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			t.Fatal(crawlLiveSafe(e))
		}
		for _, item := range items {
			page, e := fetcher.Fetch(ctx, item.CanonicalURL)
			if e != nil {
				report.Errors = append(report.Errors, item.CanonicalURL+": "+crawlLiveSafe(e))
				save()
				t.Fatal(crawlLiveSafe(e))
			}
			if len(page.File) > 0 {
				t.Fatal("live page manifest returned a native document; use the native acceptance path (MID-20261208-43)")
			}
			result, e := recorder.Record(ctx, item, page)
			if e != nil {
				t.Fatal(crawlLiveSafe(e))
			}
			if result.State != expected {
				t.Fatalf("URL %s outcome %s, expected %s (MID-20261208-50)", item.CanonicalURL, result.State, expected)
			}
			if _, e = db.ExecContext(ctx, `UPDATE kb.crawl_job_urls SET state=$1,input_id=$2 WHERE id=$3`, result.State, result.InputID, item.ID); e != nil {
				t.Fatal(crawlLiveSafe(e))
			}
			if expected == "collected" {
				report.InputIDs = append(report.InputIDs, result.InputID)
				report.Collected++
			} else {
				report.Unchanged++
			}
			save()
		}
		if _, e = db.ExecContext(ctx, `UPDATE kb.crawl_jobs SET status='completed',completed_at=now() WHERE id=$1`, jobID); e != nil {
			t.Fatal(crawlLiveSafe(e))
		}
	}
	recordJob(firstJob, "collected")
	rows, err := db.QueryContext(ctx, `SELECT id,input_id,subject,payload FROM kb.crawl_processing_events WHERE input_id=ANY($1) AND published_at IS NULL ORDER BY id`, pq.Array(report.InputIDs))
	if err != nil {
		t.Fatal(crawlLiveSafe(err))
	}
	type eventRow struct {
		id, input int64
		subject   string
		payload   []byte
	}
	var events []eventRow
	for rows.Next() {
		var event eventRow
		if err = rows.Scan(&event.id, &event.input, &event.subject, &event.payload); err != nil {
			rows.Close()
			t.Fatal(crawlLiveSafe(err))
		}
		events = append(events, event)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		t.Fatal(crawlLiveSafe(err))
	}
	if len(events) != 20 {
		t.Fatalf("expected twenty owned processing events, got %d (MID-20261208-92)", len(events))
	}
	for _, event := range events {
		if event.subject != "kb.line-file-generated" {
			t.Fatal("unexpected native processing event in page acceptance (MID-20261208-96)")
		}
		var payload map[string]any
		if err = json.Unmarshal(event.payload, &payload); err != nil {
			t.Fatal(crawlLiveSafe(err))
		}
		payload["operation"] = processors
		encoded, e := json.Marshal(payload)
		if e != nil {
			t.Fatal(crawlLiveSafe(e))
		}
		if e = subscriber.PublishDurableWithID(ctx, report.Subject, encoded, "crawl-live-event/"+strconv.FormatInt(event.id, 10)); e != nil {
			t.Fatal(crawlLiveSafe(e))
		}
		if _, e = db.ExecContext(ctx, `UPDATE kb.crawl_processing_events SET published_at=now() WHERE id=$1 AND input_id=$2`, event.id, event.input); e != nil {
			t.Fatal(crawlLiveSafe(e))
		}
	}
	completed := map[int64]bool{}
	for len(completed) < 20 {
		select {
		case result := <-outcomes:
			if result.err != nil {
				report.Errors = append(report.Errors, fmt.Sprintf("input %d processing: %s", result.id, crawlLiveSafe(result.err)))
				save()
				t.Fatal(crawlLiveSafe(result.err))
			}
			if completed[result.id] {
				continue
			}
			completed[result.id] = true
			evidence, e := crawlLiveEvidence(ctx, db, result.id, report.StoreID)
			if e != nil {
				t.Fatal(crawlLiveSafe(e))
			}
			report.Documents = append(report.Documents, evidence)
			save()
		case <-ctx.Done():
			t.Fatal("live acceptance timed out (MID-20261208-34)")
		case e := <-subscriptionDone:
			t.Fatalf("private acceptance consumer exited: %v", e)
		}
	}
	if err = db.QueryRowContext(ctx, `SELECT count(*) FROM public.llm_usage_event WHERE record_id=ANY($1) AND user_id=$2`, pq.Array(report.InputIDs), userID).Scan(&report.ModelCalls); err != nil {
		t.Fatal(crawlLiveSafe(err))
	}
	if report.ModelCalls == 0 {
		t.Fatal("no attributed real model calls were recorded (MID-20261208-43)")
	}
	var beforeEvents int
	if err = db.QueryRowContext(ctx, `SELECT count(*) FROM kb.crawl_processing_events WHERE input_id=ANY($1)`, pq.Array(report.InputIDs)).Scan(&beforeEvents); err != nil {
		t.Fatal(crawlLiveSafe(err))
	}
	secondJob, err := allocateCrawlJobID(ctx, ids)
	if err != nil {
		t.Fatal(crawlLiveSafe(err))
	}
	recordJob(secondJob, "unchanged")
	var afterEvents int
	if err = db.QueryRowContext(ctx, `SELECT count(*) FROM kb.crawl_processing_events WHERE input_id=ANY($1)`, pq.Array(report.InputIDs)).Scan(&afterEvents); err != nil {
		t.Fatal(crawlLiveSafe(err))
	}
	if err = db.QueryRowContext(ctx, `SELECT count(*) FROM public.llm_usage_event WHERE record_id=ANY($1) AND user_id=$2`, pq.Array(report.InputIDs), userID).Scan(&report.ModelCallsAfterUnchanged); err != nil {
		t.Fatal(crawlLiveSafe(err))
	}
	if afterEvents != beforeEvents || report.ModelCallsAfterUnchanged != report.ModelCalls {
		t.Fatal("unchanged refetch created extraction work (MID-20261208-62)")
	}
	var documents int
	if err = db.QueryRowContext(ctx, `SELECT count(*) FROM kb.knowledge_store_inputs WHERE knowledge_store_id=$1`, report.StoreID).Scan(&documents); err != nil || documents != 20 {
		t.Fatal("refetch changed document identity (MID-20261208-66)")
	}
	report.Status = "passed_selected_pages_and_unchanged"
	save()
	stopConsumer()
	select {
	case <-subscriptionDone:
	case <-time.After(10 * time.Second):
		t.Error("private consumer did not stop within grace (MID-20261208-74)")
	}
}

type crawlLiveProcessingResult struct {
	id  int64
	err error
}
type crawlLiveDocumentEvidence struct {
	InputID    int64 `json:"input_id"`
	Chunks     int   `json:"chunks"`
	Summaries  int   `json:"summaries"`
	Provisions int   `json:"provisions"`
	Indexed    int   `json:"indexed_artifacts"`
	SearchHit  bool  `json:"search_hit"`
}
type crawlLiveReport struct {
	Status                   string                      `json:"status"`
	StartedAt                time.Time                   `json:"started_at"`
	CompletedAt              time.Time                   `json:"completed_at"`
	UserID                   string                      `json:"user_id"`
	StoreID                  int64                       `json:"knowledge_store_id"`
	ArtifactDirectory        string                      `json:"artifact_directory"`
	ReportFile               string                      `json:"report_file"`
	Stream                   string                      `json:"private_stream"`
	Subject                  string                      `json:"private_subject"`
	URLs                     []string                    `json:"urls"`
	SourceLicense            string                      `json:"default_source_license"`
	JobIDs                   []int64                     `json:"job_ids"`
	InputIDs                 []int64                     `json:"input_ids"`
	Collected                int                         `json:"collected"`
	Unchanged                int                         `json:"unchanged"`
	ModelCalls               int                         `json:"model_calls"`
	ModelCallsAfterUnchanged int                         `json:"model_calls_after_unchanged"`
	Documents                []crawlLiveDocumentEvidence `json:"documents"`
	ChangedCheck             string                      `json:"changed_check"`
	NativeCheck              string                      `json:"native_check"`
	Errors                   []string                    `json:"errors,omitempty"`
}

func crawlLiveEvidence(ctx context.Context, db *sql.DB, id, storeID int64) (crawlLiveDocumentEvidence, error) {
	result := crawlLiveDocumentEvidence{InputID: id}
	var summaryOK, extractionOK, pipelineOK bool
	err := db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM kb.chunks WHERE source_record_id=$1),(SELECT count(*) FROM kb.summaries WHERE input_record_id=$1),(SELECT count(*) FROM kb.provisions WHERE input_record_id=$1),(SELECT count(*) FROM kb.search_artifacts WHERE input_record_id=$1),status @> '[{"operation":"generate_summaries","proc_status":"success"}]'::jsonb,status @> '[{"operation":"extract_provisions","proc_status":"success"}]'::jsonb,pipeline_state='success' FROM kb.inputs WHERE id=$1`, id).Scan(&result.Chunks, &result.Summaries, &result.Provisions, &result.Indexed, &summaryOK, &extractionOK, &pipelineOK)
	if err != nil {
		return result, err
	}
	if result.Chunks < 1 || result.Summaries < 1 || result.Indexed < 1 || !summaryOK || !extractionOK || !pipelineOK {
		return result, fmt.Errorf("input %d lacks completed chunk/summary/extraction/index evidence (MID-20261208-22)", id)
	}
	var ref searchengine.ArtifactRef
	err = db.QueryRowContext(ctx, `SELECT artifact_type,artifact_id FROM kb.search_artifacts WHERE input_record_id=$1 AND embedding IS NOT NULL ORDER BY artifact_type,artifact_id LIMIT 1`, id).Scan(&ref.Type, &ref.ID)
	if err != nil {
		return result, err
	}
	cfg := searchengine.LoadConfig()
	cfg.Backend = searchengine.BackendPostgres
	cfg.SemanticEnabled = true
	response, err := searchengine.Search(ctx, db, cfg, searchengine.Request{Query: searchengine.Query{Ref: &ref}, Filters: searchengine.Filters{KnowledgeStoreIDs: []int64{storeID}, RecordIDs: []int64{id}}, Options: searchengine.Options{Limit: 5, KeywordExtraction: searchengine.KeywordExtractionOff}})
	if err != nil {
		return result, err
	}
	for _, hit := range response.Results {
		if hit.InputRecordID == id {
			result.SearchHit = true
		}
	}
	if !result.SearchHit {
		return result, fmt.Errorf("input %d could not be retrieved through scoped artifact search (MID-20261208-42)", id)
	}
	return result, nil
}

func crawlLiveURLs(filename string) ([]string, error) {
	if filename != "" {
		data, err := os.ReadFile(filename)
		if err != nil {
			return nil, err
		}
		var urls []string
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if line != "" && !strings.HasPrefix(line, "#") {
				urls = append(urls, line)
			}
		}
		return urls, nil
	}
	// These nodes are linked from the GNU Coreutils manual's current table of
	// contents. The manual permits redistribution under its linked GNU FDL.
	nodes := []string{"basename", "dirname", "pwd", "echo", "printf", "yes", "true", "false", "sleep", "seq", "uname", "hostname", "whoami", "id", "groups", "logname", "tty", "nproc", "arch", "uptime"}
	urls := make([]string, 0, len(nodes))
	for _, node := range nodes {
		urls = append(urls, "https://www.gnu.org/software/coreutils/manual/html_node/"+node+"-invocation.html")
	}
	return urls, nil
}

// Acceptance reports are private, but launch credentials must never be copied
// into their errors or the test transcript by a transport error.
func crawlLiveSafe(value any) string {
	message := fmt.Sprint(value)
	for _, entry := range os.Environ() {
		key, secret, ok := strings.Cut(entry, "=")
		upper := strings.ToUpper(key)
		if ok && secret != "" && (strings.Contains(upper, "PASSWORD") || strings.Contains(upper, "TOKEN") || strings.Contains(upper, "SECRET") || strings.HasSuffix(upper, "API_KEY") || upper == "PG_PASSWORD" || upper == "NATS_PASS" || upper == "NATS_URL") {
			message = strings.ReplaceAll(message, secret, "[redacted]")
		}
	}
	return message
}

// Resume only the real unchanged-refetch checks after an interrupted acceptance
// run. It never starts processors or republishes processing events.
func TestCrawlLiveUnchangedResume(t *testing.T) {
	filename := os.Getenv("CRAWL_LIVE_RESUME_REPORT")
	if os.Getenv("CRAWL_LIVE_ACCEPTANCE") != "1" || filename == "" {
		t.Skip("set CRAWL_LIVE_ACCEPTANCE=1 and CRAWL_LIVE_RESUME_REPORT for refetch-only acceptance (MID-20261208-91)")
	}
	data, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	var report crawlLiveReport
	if err = json.Unmarshal(data, &report); err != nil {
		t.Fatal(err)
	}
	if report.Collected != 20 || len(report.InputIDs) != 20 || len(report.Documents) != 20 || report.StoreID < 1 {
		t.Fatal("resume requires twenty completed document evidence rows (MID-20261208-02)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	logger := loggerutil.CreateDefaultLogger("20261208-925")
	defer logger.Close()
	configPath, err := filepath.Abs("../../../config.toml")
	if err != nil {
		t.Fatal(err)
	}
	if err = appconfig.LoadConfig(context.WithValue(ctx, ApiTypes.CallFlowKey, "crawl-refetch-acceptance"), logger, configPath); err != nil {
		t.Fatal(crawlLiveSafe(err))
	}
	db := ApiTypes.ProjectDBHandle
	if db == nil || ApiTypes.SharedDBHandle == nil {
		t.Fatal("acceptance database pools unavailable (MID-20261208-17)")
	}
	report.ReportFile = filepath.Join(report.ArtifactDirectory, "acceptance-refetch-report.json")
	report.Status = "running_unchanged_resume"
	report.Unchanged = 0
	report.Errors = nil
	save := func() {
		report.CompletedAt = time.Now().UTC()
		payload, e := json.MarshalIndent(report, "", "  ")
		if e == nil {
			_ = os.WriteFile(report.ReportFile, append(payload, '\n'), 0600)
		}
	}
	defer func() {
		if t.Failed() {
			report.Status = "failed_unchanged_resume"
		}
		save()
		t.Logf("private refetch report: %s (MID-20261208-35)", report.ReportFile)
	}()
	save()
	for _, id := range report.InputIDs {
		if _, err = crawlLiveEvidence(ctx, db, id, report.StoreID); err != nil {
			t.Fatal(crawlLiveSafe(err))
		}
	}
	var beforeEvents int
	if err = db.QueryRowContext(ctx, `SELECT count(*) FROM public.llm_usage_event WHERE record_id=ANY($1) AND user_id=$2`, pq.Array(report.InputIDs), report.UserID).Scan(&report.ModelCalls); err != nil {
		t.Fatal(crawlLiveSafe(err))
	}
	if err = db.QueryRowContext(ctx, `SELECT count(*) FROM kb.crawl_processing_events WHERE input_id=ANY($1)`, pq.Array(report.InputIDs)).Scan(&beforeEvents); err != nil {
		t.Fatal(err)
	}
	// Retire only this report's unfinished jobs so future workers cannot replay
	// an interrupted test queue. Completed collection evidence stays intact.
	if _, err = db.ExecContext(ctx, `UPDATE kb.crawl_job_urls SET state='failed',reason='interrupted acceptance run' WHERE crawl_job_id=ANY($1) AND state IN ('pending','running')`, pq.Array(report.JobIDs)); err != nil {
		t.Fatal(err)
	}
	if _, err = db.ExecContext(ctx, `UPDATE kb.crawl_jobs SET status='completed',completed_at=now() WHERE id=ANY($1) AND status IN ('pending','running')`, pq.Array(report.JobIDs)); err != nil {
		t.Fatal(err)
	}
	ids, err := idmanager.New(ApiTypes.SharedDBHandle, "crawl-live-acceptance")
	if err != nil {
		t.Fatal(err)
	}
	jobID, err := allocateCrawlJobID(ctx, ids)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := prepareCrawlURLs(report.URLs, 200)
	if err != nil {
		t.Fatal(err)
	}
	if err = createCrawlJob(ctx, db, jobID, report.StoreID, report.UserID, prepared); err != nil {
		t.Fatal(err)
	}
	report.JobIDs = append(report.JobIDs, jobID)
	save()
	client, err := newCrawl4AIClient(os.Getenv("CRAWLER_SERVICE_URL"), os.Getenv("CRAWLER_SERVICE_TOKEN"), crawlFetchLimits{Timeout: 60 * time.Second, MaxBytes: 20 * 1024 * 1024})
	if err != nil {
		t.Fatal(crawlLiveSafe(err))
	}
	fetcher := newSelectedPageFetcher(client)
	fetcher.waitRequest = (&crawlService{db: db, config: crawlConfig{SiteInterval: time.Second}}).waitForSite
	recorder := newSQLCrawlRecorder(db, report.ArtifactDirectory, filepath.Join(report.ArtifactDirectory, "staging"))
	rows, err := db.QueryContext(ctx, `SELECT id,requested_url,canonical_url FROM kb.crawl_job_urls WHERE crawl_job_id=$1 ORDER BY id`, jobID)
	if err != nil {
		t.Fatal(err)
	}
	var items []crawlWorkItem
	for rows.Next() {
		item := crawlWorkItem{JobID: jobID, KnowledgeStoreID: report.StoreID, UserID: report.UserID}
		if err = rows.Scan(&item.ID, &item.RequestedURL, &item.CanonicalURL); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		items = append(items, item)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		t.Fatal(err)
	}
	owned := map[int64]bool{}
	for _, id := range report.InputIDs {
		owned[id] = true
	}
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
			t.Fatalf("refetch changed content or document identity: state=%s input=%d (MID-20261208-14)", result.State, result.InputID)
		}
		if _, e = db.ExecContext(ctx, `UPDATE kb.crawl_job_urls SET state=$1,input_id=$2 WHERE id=$3`, result.State, result.InputID, item.ID); e != nil {
			t.Fatal(e)
		}
		report.Unchanged++
		save()
	}
	var afterEvents int
	if err = db.QueryRowContext(ctx, `SELECT count(*) FROM kb.crawl_processing_events WHERE input_id=ANY($1)`, pq.Array(report.InputIDs)).Scan(&afterEvents); err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRowContext(ctx, `SELECT count(*) FROM public.llm_usage_event WHERE record_id=ANY($1) AND user_id=$2`, pq.Array(report.InputIDs), report.UserID).Scan(&report.ModelCallsAfterUnchanged); err != nil {
		t.Fatal(err)
	}
	if report.Unchanged != 20 || beforeEvents != afterEvents || report.ModelCalls != report.ModelCallsAfterUnchanged {
		t.Fatal("unchanged refetch created processing work (MID-20261208-30)")
	}
	if _, err = db.ExecContext(ctx, `UPDATE kb.crawl_jobs SET status='completed',completed_at=now() WHERE id=$1`, jobID); err != nil {
		t.Fatal(err)
	}
	report.Status = "passed_selected_pages_and_unchanged"
}

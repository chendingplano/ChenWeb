package kbhandler

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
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

// Native acceptance runs real services against private subjects and directories.
// The URL manifest contains two operator-owned public fixtures (pdf and docx).
// It does not start any consumer for the application's normal subjects.
func TestCrawlLiveNativeAcceptance(t *testing.T) {
	if os.Getenv("CRAWL_LIVE_ACCEPTANCE") != "1" || os.Getenv("CRAWL_LIVE_NATIVE_URLS_FILE") == "" {
		t.Skip("set live acceptance and a native fixture manifest to run real native processing (MID-20261208-29)")
	}
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(os.Getenv("CRAWL_LIVE_NATIVE_URLS_FILE"))
	if err != nil {
		t.Fatal(err)
	}
	var urls map[string]string
	if err = json.Unmarshal(data, &urls); err != nil || urls["pdf"] == "" || urls["docx"] == "" {
		t.Fatal("native fixture manifest requires PDF and Word URLs (MID-20261208-41)")
	}
	for _, key := range []string{"CRAWL_LIVE_DOC_SERVICE_BINARY", "SOFFICE_PATH", "CRAWLER_SERVICE_URL", "CRAWLER_SERVICE_TOKEN"} {
		if os.Getenv(key) == "" {
			t.Fatalf("set %s for native acceptance (MID-20261208-45)", key)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	logger := loggerutil.CreateDefaultLogger("20261208-618")
	defer logger.Close()
	if err = appconfig.LoadConfig(context.WithValue(ctx, ApiTypes.CallFlowKey, "crawl-native-acceptance"), logger, filepath.Join(root, "config.toml")); err != nil {
		t.Fatal(crawlLiveSafe(err))
	}
	db := ApiTypes.ProjectDBHandle
	if db == nil || ApiTypes.SharedDBHandle == nil {
		t.Fatal("native acceptance database pools unavailable (MID-20261208-57)")
	}
	ids, err := idmanager.New(ApiTypes.SharedDBHandle, "crawl-live-acceptance")
	if err != nil {
		t.Fatal(err)
	}
	jobID, err := allocateCrawlJobID(ctx, ids)
	if err != nil {
		t.Fatal(err)
	}
	label := "crawl-native-" + strconv.FormatInt(jobID, 10)
	artifact, err := filepath.Abs(filepath.Join(os.Getenv("ARTIFACT_DIR"), "acceptance", label))
	if err != nil {
		t.Fatal(err)
	}
	staging, backup := filepath.Join(artifact, "staging"), filepath.Join(artifact, "backup")
	for _, dir := range []string{artifact, staging, backup} {
		if err = os.MkdirAll(dir, 0750); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("ARTIFACT_DIR", artifact)
	t.Setenv("DATA_HOME_DIR", artifact)
	t.Setenv("DOC_PROCESSOR_MODE", "auto")
	report := map[string]any{"status": "running", "artifact_directory": artifact, "job_id": jobID, "user_id": "crawl-acceptance", "urls": urls}
	reportFile := filepath.Join(artifact, "native-acceptance-report.json")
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
		t.Logf("private native report: %s (MID-20261208-94)", reportFile)
	}()
	var storeID int64
	if err = db.QueryRowContext(ctx, `INSERT INTO kb.knowledge_stores(name,status,access_role,description) VALUES($1,'active','["admin"]'::jsonb,'Isolated native crawler acceptance') RETURNING id`, label).Scan(&storeID); err != nil {
		t.Fatal(err)
	}
	report["knowledge_store_id"] = storeID
	save()
	processors := []string{"generate_summaries", "extract_provisions"}
	runtime, err := docprocessing.NewProductionRuntime(docprocessing.ProductionRuntimeOptions{Logger: logger, RequiredProcessors: processors, DefaultProcessors: processors})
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
	stageSubject, parsedSubject, lineSubject := label+".pdf-staged", label+".pdf-parsed", label+".line-file-generated"
	for suffix, subject := range map[string]string{"stage": stageSubject, "parsed": parsedSubject, "line": lineSubject} {
		if err = bus.EnsureStream(label+"-"+suffix, subject); err != nil {
			t.Fatal(crawlLiveSafe(err))
		}
	}
	consumerCtx, stopConsumers := context.WithCancel(ctx)
	defer stopConsumers()
	outcomes := make(chan crawlLiveProcessingResult, 8)
	converter := fileconverters.NewService(fileconverters.SQLStore{DB: db}, nil)
	converter.Publisher = bus
	converter.PublishSubject = lineSubject
	go func() {
		_ = bus.SubscribeConcurrent(consumerCtx, parsedSubject, label+"-converter", 1, func(callCtx context.Context, payload []byte) error {
			request, e := fileconverters.ParseRequest(payload)
			if e != nil {
				return e
			}
			var own bool
			if e = db.QueryRowContext(callCtx, `SELECT home_knowledge_store_id=$2 AND doc_origin='web' FROM kb.inputs WHERE id=$1`, request.RecordID, storeID).Scan(&own); e != nil {
				return e
			}
			if !own || request.CrawlFetchID < 1 || request.LLMExecutionKey == "" {
				return errors.New("native acceptance rejected unrelated or unattributed conversion (MID-20261208-38)")
			}
			request.Operations = &processors
			return converter.HandleRequest(callCtx, request)
		})
	}()
	go func() {
		_ = bus.SubscribeConcurrent(consumerCtx, lineSubject, label+"-processor", 1, func(callCtx context.Context, payload []byte) error {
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
				return errors.New("native acceptance rejected unrelated processing input (MID-20261208-57)")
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
	environment := []string{"ARTIFACT_DIR=" + artifact, "DATA_HOME_DIR=" + artifact, "UPLOAD_FILE_STAGING_DIR=" + staging, "DATA_BACKUP_DIR=" + backup, "PDF_BACKUP_DIR=" + backup, "PDF_PIPELINE_MODE=jetstream", "PDF_STAGE_EVENT_SUBJECT=" + stageSubject, "PDF_PARSED_EVENT_SUBJECT=" + parsedSubject, "PDF_STAGE_EVENT_STREAM=" + label + "-stage", "PDF_PARSED_EVENT_STREAM=" + label + "-parsed", "PDF_STAGE_EVENT_DURABLE=" + label + "-parser"}
	start := func(binary, dir, name string, args ...string) <-chan error {
		t.Helper()
		childCtx, stop := context.WithCancel(ctx)
		command := exec.CommandContext(childCtx, binary, args...)
		command.Dir = dir
		command.Env = append(os.Environ(), environment...)
		command.Cancel = func() error { return command.Process.Signal(os.Interrupt) }
		command.WaitDelay = 5 * time.Second
		file, e := os.OpenFile(filepath.Join(artifact, name+".log"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
		if e != nil {
			t.Fatal(e)
		}
		command.Stdout = file
		command.Stderr = file
		if e = command.Start(); e != nil {
			file.Close()
			t.Fatal(crawlLiveSafe(e))
		}
		done := make(chan error, 1)
		go func() { done <- command.Wait(); close(done) }()
		t.Cleanup(func() {
			stop()
			select {
			case <-done:
			case <-time.After(8 * time.Second):
				_ = command.Process.Kill()
			}
			file.Close()
		})
		return done
	}
	parserDone := start(filepath.Join(root, "python/pdf-parser/.venv/bin/python"), filepath.Join(root, "python/pdf-parser"), "pdf-parser", "pdf_parser.py")
	docDone := start(os.Getenv("CRAWL_LIVE_DOC_SERVICE_BINARY"), root, "doc-service", "-config", filepath.Join(root, "config.toml"))
	client, err := newCrawl4AIClient(os.Getenv("CRAWLER_SERVICE_URL"), os.Getenv("CRAWLER_SERVICE_TOKEN"), crawlFetchLimits{Timeout: 60 * time.Second, MaxBytes: 20 * 1024 * 1024})
	if err != nil {
		t.Fatal(err)
	}
	fetcher := newSelectedPageFetcher(client)
	fetcher.waitRequest = (&crawlService{db: db, config: crawlConfig{SiteInterval: time.Second}}).waitForSite
	recorder := newSQLCrawlRecorder(db, artifact, staging)
	prepared, err := prepareCrawlURLs([]string{urls["pdf"], urls["docx"]}, 200)
	if err != nil {
		t.Fatal(err)
	}
	if err = createCrawlJob(ctx, db, jobID, storeID, "crawl-acceptance", prepared); err != nil {
		t.Fatal(err)
	}
	rows, err := db.QueryContext(ctx, `SELECT id,requested_url,canonical_url FROM kb.crawl_job_urls WHERE crawl_job_id=$1 ORDER BY id`, jobID)
	if err != nil {
		t.Fatal(err)
	}
	var items []crawlWorkItem
	for rows.Next() {
		item := crawlWorkItem{JobID: jobID, KnowledgeStoreID: storeID, UserID: "crawl-acceptance"}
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
	var inputIDs []int64
	for _, item := range items {
		page, e := fetcher.Fetch(ctx, item.CanonicalURL)
		if e != nil {
			t.Fatal(crawlLiveSafe(e))
		}
		if page.FileType != "pdf" && page.FileType != "docx" {
			t.Fatalf("unexpected native type %s (MID-20261208-43)", page.FileType)
		}
		result, e := recorder.Record(ctx, item, page)
		if e != nil {
			t.Fatal(crawlLiveSafe(e))
		}
		if result.State != "collected" {
			t.Fatal("native source was not collected (MID-20261208-50)")
		}
		inputIDs = append(inputIDs, result.InputID)
		report["input_ids"] = inputIDs
		save()
		var eventID int64
		var subject string
		var payload []byte
		if e = db.QueryRowContext(ctx, `SELECT id,subject,payload FROM kb.crawl_processing_events WHERE input_id=$1 AND published_at IS NULL`, result.InputID).Scan(&eventID, &subject, &payload); e != nil {
			t.Fatal(e)
		}
		switch subject {
		case "kb.pdf.staged":
			e = bus.PublishDurableWithID(ctx, stageSubject, payload, "crawl-native-stage/"+strconv.FormatInt(eventID, 10))
		case "crawl.publish-staged-file":
			e = publishCrawlStagedFile(staging, payload)
		default:
			t.Fatalf("unexpected native outbox subject %s (MID-20261208-67)", subject)
		}
		if e != nil {
			t.Fatal(crawlLiveSafe(e))
		}
		if _, e = db.ExecContext(ctx, `UPDATE kb.crawl_processing_events SET published_at=now() WHERE id=$1`, eventID); e != nil {
			t.Fatal(e)
		}
		if _, e = db.ExecContext(ctx, `UPDATE kb.crawl_job_urls SET state=$1,input_id=$2 WHERE id=$3`, result.State, result.InputID, item.ID); e != nil {
			t.Fatal(e)
		}
	}
	completed := map[int64]bool{}
	var evidence []crawlLiveDocumentEvidence
	for len(completed) < 2 {
		select {
		case result := <-outcomes:
			if result.err != nil {
				t.Fatal(crawlLiveSafe(result.err))
			}
			if completed[result.id] {
				continue
			}
			found, e := crawlLiveEvidence(ctx, db, result.id, storeID)
			if e != nil {
				t.Fatal(crawlLiveSafe(e))
			}
			if found.Provisions < 1 {
				t.Fatal("native fixture provision was not extracted (MID-20261208-95)")
			}
			completed[result.id] = true
			evidence = append(evidence, found)
			report["documents"] = evidence
			save()
		case e := <-parserDone:
			t.Fatalf("private PDF parser exited: %s (MID-20261208-02)", crawlLiveSafe(e))
		case e := <-docDone:
			t.Fatalf("private Word staging service exited: %s (MID-20261208-04)", crawlLiveSafe(e))
		case <-ctx.Done():
			t.Fatal("native acceptance timed out; inspect private service logs (MID-20261208-06)")
		}
	}
	var snapshots int
	if err = db.QueryRowContext(ctx, `SELECT count(*) FROM kb.crawl_fetches f JOIN kb.crawl_pages p ON p.id=f.crawl_page_id WHERE p.input_id=ANY($1) AND f.provenance->'pdf_parse_result' IS NOT NULL`, pq.Array(inputIDs)).Scan(&snapshots); err != nil || snapshots != 2 {
		t.Fatal("native durable parse snapshots are missing (MID-20261208-11)", err)
	}
	var calls int
	if err = db.QueryRowContext(ctx, `SELECT count(*) FROM public.llm_usage_event WHERE record_id=ANY($1) AND user_id='crawl-acceptance'`, pq.Array(inputIDs)).Scan(&calls); err != nil {
		t.Fatal(err)
	}
	report["parse_snapshots"] = snapshots
	report["model_calls"] = calls
	report["status"] = "passed_native_pdf_and_word"
	if _, err = db.ExecContext(ctx, `UPDATE kb.crawl_jobs SET status='completed',completed_at=now() WHERE id=$1`, jobID); err != nil {
		t.Fatal(err)
	}
}

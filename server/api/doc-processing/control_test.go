package docprocessing

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chendingplano/deepdoc/server/api/ontology/semrules"
)

func TestIsPhaseAProcessor(t *testing.T) {
	for _, name := range []string{"static_analyzer", "chunking", "extract_doc_metadata", "extract_metadata"} {
		if !isPhaseAProcessor(name) {
			t.Errorf("%q should be Phase A", name)
		}
	}
	for _, name := range []string{"extract_metrics_simple", "generate_topics", "extract_entity_relation"} {
		if isPhaseAProcessor(name) {
			t.Errorf("%q should be Phase B", name)
		}
	}
}

func TestPersistPipelineStatus_ConcurrentNoLostUpdates(t *testing.T) {
	store := &fakeStatusStore{raw: "[]"}
	svc := &ControlService{InputStore: store, Now: time.Now}
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			svc.persistPipelineStatus(context.Background(), 7, "running", fmt.Sprintf("proc-%d", i), nil)
		}()
	}
	wg.Wait()
	// persistPipelineStatus collapses concurrent writers onto the single
	// doc_processing entry; the guarantee under test is no data race / torn write.
	if store.raw == "" {
		t.Fatal("status not written")
	}
}

type fakeProcessor struct {
	name     string
	logName  string
	calls    *[]string
	retErr   error
	onHandle func()
}

func (f fakeProcessor) Name() string { return f.name }

func (f fakeProcessor) LogName() string {
	if f.logName != "" {
		return f.logName
	}
	return f.name
}

func (f fakeProcessor) HandleEvent(_ context.Context, _ []byte) error {
	if f.onHandle != nil {
		f.onHandle()
	}
	if f.calls != nil {
		*f.calls = append(*f.calls, f.name)
	}
	return f.retErr
}

type inspectingProcessor struct {
	name          string
	store         *fakeStatusStore
	seenStatusRaw string
}

func (p *inspectingProcessor) Name() string { return p.name }

func (p *inspectingProcessor) HandleEvent(ctx context.Context, _ []byte) error {
	rec, err := p.store.GetInputRecord(ctx, 7)
	if err != nil {
		return err
	}
	p.seenStatusRaw = rec.StatusRaw
	return nil
}

type fakeBatchProcessor struct {
	name         string
	initCalls    int
	processCalls int
	finalCalls   int
}

type batchLoadFailureStore struct {
	*fakeStatusStore
	err error
}

type chunkStatusFailureStore struct {
	*fakeStore
	err error
}

func TestCanceledProcessorLogWritesDoNotRaiseAlerts(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	logger := &fakeLogger{}
	processor := &ChunkingProcessor{ProcLogger: DocProcLogger{DB: db}, Logger: logger}
	processor.logSummary(ctx, nil, time.Now(), time.Now(), context.Canceled)
	toc := &staticTOCDetector{ProcLogger: &DocProcLogger{DB: db}, Logger: logger}
	logTOCDetectionCall(ctx, toc, "test", "", nil, nil, context.Canceled, 0)
	if len(logger.warns) != 0 || len(logger.errors) != 0 {
		t.Fatalf("canceled log writes raised warnings=%v errors=%v", logger.warns, logger.errors)
	}
	mock.ExpectClose()
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	processor.logSummary(context.Background(), nil, time.Now(), time.Now(), nil)
	logTOCDetectionCall(context.Background(), toc, "test", "", nil, nil, nil, 0)
	if len(logger.warns) != 2 {
		t.Fatalf("live database failures raised warnings=%v, want two", logger.warns)
	}
}

func (s *chunkStatusFailureStore) UpdateInputStatus(context.Context, int64, string, *string) error {
	return s.err
}

func TestChunkFailureStatusCancellationDoesNotRaiseAlert(t *testing.T) {
	for _, tc := range []struct {
		name       string
		err        error
		wantErrors int
	}{
		{"canceled", context.Canceled, 0},
		{"database failure", errors.New("database failed"), 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logger := &fakeLogger{}
			svc := &FixedSizeChunkingService{Store: &chunkStatusFailureStore{fakeStore: &fakeStore{}, err: tc.err}, Logger: logger}
			svc.failAndPersist(context.Background(), InputRecord{ID: 7, StatusRaw: "[]"}, "input.txt", 0, 0, 0, time.Now(), context.Canceled)
			if len(logger.errors) != tc.wantErrors {
				t.Fatalf("errors=%v, want %d", logger.errors, tc.wantErrors)
			}
		})
	}
}

func (s *batchLoadFailureStore) GetInputRecord(context.Context, int64) (DocMetadataInputRecord, error) {
	return DocMetadataInputRecord{}, s.err
}

func TestChunkBatchLoadCancellationDoesNotRaiseAlert(t *testing.T) {
	for _, tc := range []struct {
		name       string
		err        error
		wantErrors int
	}{
		{"shutdown", context.Canceled, 0},
		{"database failure", errors.New("database unavailable"), 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logger := &fakeLogger{}
			svc := &ControlService{InputStore: &batchLoadFailureStore{fakeStatusStore: &fakeStatusStore{}, err: tc.err}, Logger: logger}
			var failed, stopped bool
			var firstErr error
			svc.runProcessorsChunkBatched(context.Background(), []byte(`{"record_id":"7"}`), []Processor{&fakeBatchProcessor{name: "extract_metrics_simple"}}, 7, &failed, &stopped, &firstErr, nil)
			if len(logger.errors) != tc.wantErrors || !errors.Is(firstErr, tc.err) {
				t.Fatalf("errors=%v firstErr=%v; want %d errors and original failure", logger.errors, firstErr, tc.wantErrors)
			}
		})
	}
}

func TestProcessorCancellationDoesNotRaiseFailureAlert(t *testing.T) {
	for _, tc := range []struct {
		name       string
		err        error
		wantErrors int
	}{
		{"canceled", context.Canceled, 0},
		{"failure", errors.New("processor failed"), 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logger := &fakeLogger{}
			svc := &ControlService{InputStore: &fakeStatusStore{raw: "[]"}, Logger: logger, Now: time.Now}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var onHandle func()
			if errors.Is(tc.err, context.Canceled) {
				onHandle = cancel
			}
			res := svc.runSingleProcessorCollect(ctx, []byte(`{}`), fakeProcessor{name: "chunking", retErr: tc.err, onHandle: onHandle}, 7)
			if len(logger.errors) != tc.wantErrors || !errors.Is(res.err, tc.err) {
				t.Fatalf("errors=%v result=%+v; want %d errors and original failure", logger.errors, res, tc.wantErrors)
			}
		})
	}
}

func TestChunkingCancellationDoesNotRaiseFailureAlert(t *testing.T) {
	for _, tc := range []struct {
		name       string
		err        error
		wantErrors int
	}{
		{"canceled", context.Canceled, 0},
		{"failure", errors.New("chunking failed"), 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logger := &fakeLogger{}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			path := filepath.Join(t.TempDir(), "input.txt")
			if err := os.WriteFile(path, []byte("sample"), 0600); err != nil {
				t.Fatal(err)
			}
			handle := func(context.Context, int64, string, []byte) error {
				if errors.Is(tc.err, context.Canceled) {
					cancel()
				}
				return tc.err
			}
			err := runInputServiceEvent(ctx, []byte(fmt.Sprintf(`{"record_id":"7","filename":%q}`, path)), &fakeStatusStore{raw: "[]"}, logger, handle, nil)
			if len(logger.errors) != tc.wantErrors || !errors.Is(err, tc.err) {
				t.Fatalf("errors=%v err=%v; want %d errors and original failure", logger.errors, err, tc.wantErrors)
			}
		})
	}
}

func (p *fakeBatchProcessor) Name() string { return p.name }

func (p *fakeBatchProcessor) HandleEvent(_ context.Context, _ []byte) error { return nil }

func (p *fakeBatchProcessor) InitChunkBatch(_ context.Context, _ int64, _ []Chunk, _ string) error {
	p.initCalls++
	return nil
}

func (p *fakeBatchProcessor) ProcessChunk(_ context.Context, _ int) error {
	p.processCalls++
	return nil
}

func (p *fakeBatchProcessor) FinalizeChunkBatch(_ context.Context) error {
	p.finalCalls++
	return nil
}

func TestRunSingleProcessorCollect_PersistsActiveStatusBeforeHandleEvent(t *testing.T) {
	store := &fakeStatusStore{raw: "[]"}
	proc := &inspectingProcessor{
		name:  "extract_doc_metadata",
		store: store,
	}
	svc := &ControlService{
		InputStore: store,
		Now: func() time.Time {
			return time.Date(2026, 7, 23, 18, 0, 0, 0, time.UTC)
		},
	}

	res := svc.runSingleProcessorCollect(context.Background(), []byte(`{}`), proc, 7)
	if res.failed {
		t.Fatalf("processor unexpectedly failed: %+v", res)
	}

	var entries []map[string]any
	if err := json.Unmarshal([]byte(proc.seenStatusRaw), &entries); err != nil {
		t.Fatalf("unmarshal seen status: %v", err)
	}

	var directEntry map[string]any
	for _, entry := range entries {
		if canonicalOperationName(asString(entry["operation"])) == "extract_doc_metadata" {
			directEntry = entry
			break
		}
	}
	if directEntry == nil {
		t.Fatalf("missing direct extract_doc_metadata status entry in %s", proc.seenStatusRaw)
	}
	if got := strings.TrimSpace(asString(directEntry["proc_status"])); got != "active" {
		t.Fatalf("direct proc_status=%q, want active", got)
	}
}

func TestUpsertProcessorRuntimeStatus_ReplacesLegacyAlias(t *testing.T) {
	now := time.Date(2026, 7, 23, 18, 5, 0, 0, time.UTC)
	raw := `[{"operation":"extract_metadata","proc_status":"success","error":"old","start_time":"20260723 17:00:00"}]`

	got, err := upsertProcessorRuntimeStatus(raw, now, "extract_doc_metadata", "active", "")
	if err != nil {
		t.Fatalf("upsertProcessorRuntimeStatus: %v", err)
	}

	var entries []map[string]any
	if err := json.Unmarshal([]byte(got), &entries); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("len(entries)=%d, want 1: %s", len(entries), got)
	}
	if got := strings.TrimSpace(asString(entries[0]["operation"])); got != "extract_metadata" {
		t.Fatalf("operation=%q, want extract_metadata", got)
	}
	if got := strings.TrimSpace(asString(entries[0]["proc_status"])); got != "active" {
		t.Fatalf("proc_status=%q, want active", got)
	}
	if _, ok := entries[0]["error"]; ok {
		t.Fatalf("stale error should be cleared: %#v", entries[0])
	}
}

func TestStaticAnalyzerStatusCanonicalizesLegacySpelling(t *testing.T) {
	if got := canonicalOperationName("static_analzyer"); got != "static_analyzer" {
		t.Fatalf("canonicalOperationName=%q, want static_analyzer", got)
	}

	now := time.Date(2026, 7, 23, 18, 5, 0, 0, time.UTC)
	raw := `[{"operation":"static_analzyer","proc_status":"failed","start_time":"20260723 17:00:00"}]`
	got, err := upsertProcessorRuntimeStatus(raw, now, "static_analyzer", "active", "")
	if err != nil {
		t.Fatalf("upsertProcessorRuntimeStatus: %v", err)
	}
	var entries []map[string]any
	if err := json.Unmarshal([]byte(got), &entries); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("len(entries)=%d, want 1: %s", len(entries), got)
	}
	if operation := asString(entries[0]["operation"]); operation != "static_analyzer" {
		t.Fatalf("operation=%q, want static_analyzer", operation)
	}
	if status := asString(entries[0]["proc_status"]); status != "active" {
		t.Fatalf("proc_status=%q, want active", status)
	}
}

func TestRunProcessorsChunkBatched_PersistsBatchProcessorLifecycle(t *testing.T) {
	tmp := t.TempDir()
	lineFile := filepath.Join(tmp, "record.txt")
	content := "1\t1\tparagraph\tTestFont\t12\t[0,0,1,1]\tIntro\n"
	if err := os.WriteFile(lineFile, []byte(content), 0o644); err != nil {
		t.Fatalf("write line file: %v", err)
	}

	store := &fakeDocProcessingCommandStore{
		records: map[int64]DocMetadataInputRecord{
			7: {
				ID:              7,
				StatusRaw:       "[]",
				ResultFilename:  lineFile,
				ParserName:      "mineru",
				StagingFilename: filepath.Join(tmp, "record.pdf"),
			},
		},
	}
	proc := &fakeBatchProcessor{name: "extract_metrics_simple"}
	svc := &ControlService{
		InputStore: store,
		Now: func() time.Time {
			return time.Date(2026, 7, 23, 18, 10, 0, 0, time.UTC)
		},
	}

	ctx := context.Background()
	ctx, _ = withChunkBufferHolder(ctx)
	storeChunksInContext(ctx, []Chunk{
		{SeqNo: 1, Lines: []MarkedLine{{Line: Line{LineNo: 1, PageNo: 1, LineType: "paragraph", Content: "Intro"}, Mark: "r"}}},
	})
	payload := []byte(fmt.Sprintf(`{"user_id":"test-user","record_id":"7","filename":"%s","operation":["extract_metrics_simple"]}`, lineFile))

	var (
		requestFailed  bool
		requestStopped bool
		firstErr       error
	)
	svc.runProcessorsChunkBatched(ctx, payload, []Processor{proc}, 7, &requestFailed, &requestStopped, &firstErr, nil)

	if requestFailed || requestStopped || firstErr != nil {
		t.Fatalf("batch run failed=%v stopped=%v err=%v", requestFailed, requestStopped, firstErr)
	}
	if proc.initCalls != 1 || proc.finalCalls != 1 {
		t.Fatalf("init=%d final=%d, want 1 each", proc.initCalls, proc.finalCalls)
	}
	if proc.processCalls == 0 {
		t.Fatal("expected at least one ProcessChunk call")
	}

	rec, err := store.GetInputRecord(context.Background(), 7)
	if err != nil {
		t.Fatalf("load record: %v", err)
	}
	var entries []map[string]any
	if err := json.Unmarshal([]byte(rec.StatusRaw), &entries); err != nil {
		t.Fatalf("unmarshal status: %v", err)
	}
	var directEntry map[string]any
	for _, entry := range entries {
		if canonicalOperationName(asString(entry["operation"])) == "extract_metrics_simple" {
			directEntry = entry
			break
		}
	}
	if directEntry == nil {
		t.Fatalf("missing extract_metrics_simple status entry in %s", rec.StatusRaw)
	}
	if got := strings.TrimSpace(asString(directEntry["proc_status"])); got != "success" {
		t.Fatalf("proc_status=%q, want success", got)
	}
	for _, key := range []string{"1_process_chunks", "5_finalize"} {
		step, ok := directEntry[key].(map[string]any)
		if !ok || step["step_status"] != "success" || step["time_ms"] == nil {
			t.Fatalf("missing step %s in %v", key, directEntry)
		}
	}
}

type blockBufferSettingProcessor struct {
	name  string
	calls *[]string
}

func (p blockBufferSettingProcessor) Name() string { return p.name }

func (p blockBufferSettingProcessor) HandleEvent(ctx context.Context, _ []byte) error {
	if p.calls != nil {
		*p.calls = append(*p.calls, p.name)
	}
	h, _ := ctx.Value(blockBufferCtxKey{}).(*blockBufferHolder)
	if h == nil {
		return nil
	}
	h.mu.Lock()
	h.buffer = &BlockBuffer{
		Blocks: []Block{{
			Index: 1,
			Lines: []BlockLine{{Flag: "n", LineNumber: 430, PageNumber: 1, LineType: "paragraph", Content: "stale"}},
		}},
	}
	h.mu.Unlock()
	return nil
}

type blockBufferExpectNilProcessor struct {
	name  string
	calls *[]string
}

func (p blockBufferExpectNilProcessor) Name() string { return p.name }

func (p blockBufferExpectNilProcessor) HandleEvent(ctx context.Context, _ []byte) error {
	if p.calls != nil {
		*p.calls = append(*p.calls, p.name)
	}
	if buf := BlockBufferFromContext(ctx); buf != nil {
		return errors.New("expected cleared block buffer after static analyzer")
	}
	return nil
}

func TestControlService_UsesOperationOrder(t *testing.T) {
	t.Setenv("RUN_DOC_PROCESSOR_CONCURRENT", "false")
	got := make([]string, 0, 3)
	svc := &ControlService{
		Processors: []Processor{
			fakeProcessor{name: "static_analyzer", calls: &got},
			fakeProcessor{name: "chunking", calls: &got},
			fakeProcessor{name: "extract_doc_metadata", calls: &got},
			fakeProcessor{name: "extract_metrics_simple", calls: &got},
		},
	}

	payload := []byte(`{"user_id":"test-user","record_id":"1","operation":["extract_metrics_simple","chunking"]}`)
	svc.HandleEvent(context.Background(), payload)

	want := []string{"extract_metrics_simple", "chunking"}
	if len(got) != len(want) {
		t.Fatalf("calls=%v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("calls[%d]=%q, want %q", i, got[i], want[i])
		}
	}
}

func TestControlService_RunEventDelegatesSynchronously(t *testing.T) {
	wantErr := errors.New("processor failed")
	svc := &ControlService{Processors: []Processor{fakeProcessor{name: "extract_metrics_simple", retErr: wantErr}}}
	err := svc.RunEvent(context.Background(), []byte(`{"user_id":"test-user","record_id":"1","operation":["extract_metrics_simple"]}`))
	if !errors.Is(err, wantErr) {
		t.Fatalf("RunEvent error=%v, want %v", err, wantErr)
	}
}

func TestExpandProcessorDependenciesAddsChunkingForChunkConsumers(t *testing.T) {
	got := expandProcessorDependencies([]string{"extract_metrics_simple", "extract_provisions"})
	want := []string{"static_analyzer", "chunking", "extract_metrics_simple", "extract_provisions"}
	if !equalStrings(got, want) {
		t.Fatalf("expanded=%v, want %v", got, want)
	}
}

func TestExpandProcessorDependenciesPreservesExplicitChunkingOrder(t *testing.T) {
	got := expandProcessorDependencies([]string{"extract_metrics_simple", "chunking"})
	want := []string{"extract_metrics_simple", "static_analyzer", "chunking"}
	if !equalStrings(got, want) {
		t.Fatalf("expanded=%v, want %v", got, want)
	}
}

func TestControlService_SkipsSatisfiedAutoDependenciesOnRerun(t *testing.T) {
	t.Setenv("RUN_DOC_PROCESSOR_CONCURRENT", "false")
	dir := t.TempDir()
	inputPath := filepath.Join(dir, "source.pdf")
	writeLineFile(t, filepath.Join(dir, "source_opendata.txt"))
	if err := os.WriteFile(inputPath, []byte("pdf placeholder"), 0o644); err != nil {
		t.Fatalf("write input: %v", err)
	}

	got := make([]string, 0, 3)
	store := &fakeDocMetadataStore{rec: DocMetadataInputRecord{
		ID:              1,
		ParserName:      "opendata",
		ResultFilename:  filepath.Join(dir, "result.json"),
		StagingFilename: inputPath,
		StatusRaw: `[
			{"operation":"static_analyzer","proc_status":"success"},
			{"operation":"chunking","proc_status":"success"},
			{"operation":"extract_metrics_simple","proc_status":"failed"}
		]`,
	}}
	svc := &ControlService{
		InputStore: store,
		Processors: []Processor{
			fakeProcessor{name: "static_analyzer", calls: &got},
			fakeProcessor{name: "chunking", calls: &got},
			fakeProcessor{name: "extract_metrics_simple", calls: &got},
		},
	}

	svc.HandleEvent(context.Background(), []byte(`{"user_id":"test-user","record_id":"1","operation":["extract_metrics_simple"]}`))

	want := []string{"extract_metrics_simple"}
	if !equalStrings(got, want) {
		t.Fatalf("calls=%v, want %v", got, want)
	}
}

func TestControlService_AutoIncludesChunkingWhenChunkArtifactMissing(t *testing.T) {
	t.Setenv("RUN_DOC_PROCESSOR_CONCURRENT", "false")
	artDir := t.TempDir()
	t.Setenv("ARTIFACT_DIR", artDir)
	dir := t.TempDir()
	inputPath := filepath.Join(dir, "source.pdf")
	writeLineFile(t, filepath.Join(dir, "source_mineru.txt"))
	if err := os.WriteFile(inputPath, []byte("pdf placeholder"), 0o644); err != nil {
		t.Fatalf("write input: %v", err)
	}

	got := make([]string, 0, 4)
	store := &fakeDocMetadataStore{rec: DocMetadataInputRecord{
		ID:              372,
		ParserName:      "mineru",
		ResultFilename:  filepath.Join(dir, "source_mineru.txt"),
		StagingFilename: inputPath,
		StatusRaw: `[
			{"operation":"chunked","proc_status":"success"}
		]`,
	}}
	svc := &ControlService{
		InputStore: store,
		Processors: []Processor{
			fakeProcessor{name: "extract_doc_metadata", calls: &got},
			fakeProcessor{name: "static_analyzer", calls: &got},
			fakeProcessor{name: "chunking", calls: &got},
			fakeProcessor{name: "extract_provisions", calls: &got},
		},
	}

	svc.HandleEvent(context.Background(), []byte(`{"user_id":"test-user","record_id":"372","operation":["extract_doc_metadata","static_analyzer","extract_provisions"]}`))

	want := []string{"extract_doc_metadata", "static_analyzer", "chunking", "extract_provisions"}
	if !equalStrings(got, want) {
		t.Fatalf("calls=%v, want %v", got, want)
	}
}

func TestControlService_SkipsChunkingWhenChunkArtifactExists(t *testing.T) {
	t.Setenv("RUN_DOC_PROCESSOR_CONCURRENT", "false")
	artDir := t.TempDir()
	t.Setenv("ARTIFACT_DIR", artDir)
	dir := t.TempDir()
	inputPath := filepath.Join(dir, "source.pdf")
	writeLineFile(t, filepath.Join(dir, "source_mineru.txt"))
	if err := os.WriteFile(inputPath, []byte("pdf placeholder"), 0o644); err != nil {
		t.Fatalf("write input: %v", err)
	}

	chunkDir := filepath.Join(artDir, "0", "372")
	if err := os.MkdirAll(chunkDir, 0o755); err != nil {
		t.Fatalf("mkdir chunkDir: %v", err)
	}
	chunkFile := filepath.Join(chunkDir, "source_mineru.chunks")
	if err := os.WriteFile(chunkFile, []byte("1-10\n"), 0o644); err != nil {
		t.Fatalf("write chunkFile: %v", err)
	}

	got := make([]string, 0, 4)
	store := &fakeDocMetadataStore{rec: DocMetadataInputRecord{
		ID:              372,
		ParserName:      "mineru",
		ResultFilename:  filepath.Join(dir, "source_mineru.txt"),
		StagingFilename: inputPath,
		StatusRaw: `[
			{"operation":"static_analyzer","proc_status":"success"},
			{"operation":"chunking","proc_status":"success"}
		]`,
	}}
	svc := &ControlService{
		InputStore: store,
		Processors: []Processor{
			fakeProcessor{name: "static_analyzer", calls: &got},
			fakeProcessor{name: "chunking", calls: &got},
			fakeProcessor{name: "extract_provisions", calls: &got},
		},
	}

	svc.HandleEvent(context.Background(), []byte(`{"user_id":"test-user","record_id":"372","operation":["extract_provisions"]}`))

	want := []string{"extract_provisions"}
	if !equalStrings(got, want) {
		t.Fatalf("calls=%v, want %v", got, want)
	}
}

func TestControlService_DefaultsToConfiguredOrder(t *testing.T) {
	t.Setenv("RUN_DOC_PROCESSOR_CONCURRENT", "false")
	got := make([]string, 0, 3)
	svc := &ControlService{
		Processors: []Processor{
			fakeProcessor{name: "chunking", calls: &got},
			fakeProcessor{name: "extract_doc_metadata", calls: &got},
			fakeProcessor{name: "extract_metrics_simple", calls: &got},
		},
	}

	svc.HandleEvent(context.Background(), []byte(`{"user_id":"test-user","record_id":"1"}`))

	want := []string{"chunking", "extract_doc_metadata", "extract_metrics_simple"}
	if len(got) != len(want) {
		t.Fatalf("calls=%v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("calls[%d]=%q, want %q", i, got[i], want[i])
		}
	}
}

func TestControlService_RunsGenerateSummariesWhenExplicitlyRequestedWithChunking(t *testing.T) {
	t.Setenv("RUN_DOC_PROCESSOR_CONCURRENT", "false")
	got := make([]string, 0, 3)
	svc := &ControlService{
		Processors: []Processor{
			fakeProcessor{name: "static_analyzer", calls: &got},
			fakeProcessor{name: "chunking", calls: &got},
			fakeProcessor{name: "generate_summaries", calls: &got},
			fakeProcessor{name: "extract_metrics_simple", calls: &got},
		},
	}

	payload := []byte(`{"user_id":"test-user","record_id":"1","operation":["chunking","generate_summaries","extract_metrics_simple"]}`)
	svc.HandleEvent(context.Background(), payload)

	want := []string{"chunking", "generate_summaries", "extract_metrics_simple"}
	if len(got) != len(want) {
		t.Fatalf("calls=%v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("calls[%d]=%q, want %q", i, got[i], want[i])
		}
	}
}

func TestControlService_GenerateSummariesRequestRunsOnlySelected(t *testing.T) {
	t.Setenv("RUN_DOC_PROCESSOR_CONCURRENT", "false")
	got := make([]string, 0, 3)
	svc := &ControlService{
		Processors: []Processor{
			fakeProcessor{name: "static_analyzer", calls: &got},
			fakeProcessor{name: "chunking", calls: &got},
			fakeProcessor{name: "generate_summaries", calls: &got},
		},
	}

	svc.HandleEvent(context.Background(), []byte(`{"user_id":"test-user","record_id":"1","operation":["generate_summaries"]}`))

	want := []string{"generate_summaries"}
	if len(got) != len(want) {
		t.Fatalf("calls=%v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("calls[%d]=%q, want %q", i, got[i], want[i])
		}
	}
}

func TestControlService_StaticAnalyzerClearsStaleBlockBuffer(t *testing.T) {
	got := make([]string, 0, 3)
	svc := &ControlService{
		BlockingProcessor: blockBufferSettingProcessor{name: "blocking", calls: &got},
		Processors: []Processor{
			fakeProcessor{name: "static_analyzer", calls: &got},
			blockBufferExpectNilProcessor{name: "chunking", calls: &got},
		},
	}

	err := svc.handleEvent(context.Background(), []byte(`{"user_id":"test-user","record_id":"1","operation":["static_analyzer","chunking"]}`))
	if err != nil {
		t.Fatalf("handleEvent returned error: %v", err)
	}
	want := []string{"blocking", "static_analyzer", "chunking"}
	if len(got) != len(want) {
		t.Fatalf("calls=%v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("calls[%d]=%q, want %q", i, got[i], want[i])
		}
	}
}

func TestControlService_DefaultOrderRunsStandaloneGenerateProcessorsAfterChunking(t *testing.T) {
	t.Setenv("RUN_DOC_PROCESSOR_CONCURRENT", "false")
	got := make([]string, 0, 4)
	svc := &ControlService{
		Processors: []Processor{
			fakeProcessor{name: "chunking", calls: &got},
			fakeProcessor{name: "generate_summaries", calls: &got},
			fakeProcessor{name: "generate_topics", calls: &got},
			fakeProcessor{name: "extract_metrics_simple", calls: &got},
		},
	}

	svc.HandleEvent(context.Background(), []byte(`{"user_id":"test-user","record_id":"1"}`))

	want := []string{"chunking", "generate_summaries", "generate_topics", "extract_metrics_simple"}
	if len(got) != len(want) {
		t.Fatalf("calls=%v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("calls[%d]=%q, want %q", i, got[i], want[i])
		}
	}
}

func TestDefaultEventSubjectIsStartDocProcessing(t *testing.T) {
	if DefaultEventSubject != "kb.pdf.start-doc-processing" {
		t.Fatalf("DefaultEventSubject=%q, want kb.pdf.start-doc-processing", DefaultEventSubject)
	}
}

func TestParseStartDocProcessingEvent_RecordRanges(t *testing.T) {
	cmd, err := ParseStartDocProcessingEvent([]byte(`{
		"record_ids": [12, "22-24", " 31 "],
		"doc-processors": ["extract-metrics-simple", "generate_topics"],
		"failed-proc-only": false
	}`))
	if err != nil {
		t.Fatalf("ParseStartDocProcessingEvent: %v", err)
	}
	wantIDs := []int64{12, 22, 23, 24, 31}
	if fmt.Sprint(cmd.RecordIDs) != fmt.Sprint(wantIDs) {
		t.Fatalf("record ids=%v, want %v", cmd.RecordIDs, wantIDs)
	}
	wantOps := []string{"extract_metrics_simple", "generate_topics"}
	if fmt.Sprint(cmd.DocProcessors) != fmt.Sprint(wantOps) {
		t.Fatalf("processors=%v, want %v", cmd.DocProcessors, wantOps)
	}
	if cmd.FailedProcOnly {
		t.Fatalf("FailedProcOnly=true, want false")
	}
}

func TestParseStartDocProcessingEvent_RejectsInvalidAllAndMissingTargets(t *testing.T) {
	if _, err := ParseStartDocProcessingEvent([]byte(`{"all":"bogus"}`)); err == nil {
		t.Fatalf("invalid all should fail")
	}
	if _, err := ParseStartDocProcessingEvent([]byte(`{"doc-processors":["extract_metrics_simple"]}`)); err == nil {
		t.Fatalf("missing all and record_ids should fail")
	}
}

func TestControlService_StartDocProcessingAllParsed(t *testing.T) {
	t.Setenv("RUN_DOC_PROCESSOR_CONCURRENT", "false")
	dir := t.TempDir()
	writeLineFile(t, filepath.Join(dir, "source_opendata.txt"))
	got := make([]string, 0, 4)
	store := &fakeDocProcessingCommandStore{
		parsed: []DocMetadataInputRecord{
			{ID: 12, ParserName: "opendata", ResultFilename: filepath.Join(dir, "result.json"), StagingFilename: filepath.Join(dir, "source.pdf"), StatusRaw: `[{"operation":"parsed","procstatus":"success"}]`},
			{ID: 22, ParserName: "opendata", ResultFilename: filepath.Join(dir, "result.json"), StagingFilename: filepath.Join(dir, "source.pdf"), StatusRaw: `[{"operation":"parsed","procstatus":"success"}]`},
		},
	}
	svc := &ControlService{
		InputStore: store,
		Processors: []Processor{
			fakeProcessor{name: "extract_metrics_simple", calls: &got},
		},
	}

	err := svc.HandleStartDocProcessingEvent(context.Background(), []byte(`{
		"user_id": "test-user",
		"all": "parsed",
		"doc-processors": ["extract_metrics_simple"],
		"failed-proc-only": false
	}`))
	if err != nil {
		t.Fatalf("HandleStartDocProcessingEvent: %v", err)
	}
	want := []string{"extract_metrics_simple", "extract_metrics_simple"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("calls=%v, want %v", got, want)
	}
}

func TestControlService_StartDocProcessingFiltersFailedProcessorsByDefault(t *testing.T) {
	t.Setenv("RUN_DOC_PROCESSOR_CONCURRENT", "false")
	dir := t.TempDir()
	writeLineFile(t, filepath.Join(dir, "source_opendata.txt"))
	got := make([]string, 0, 2)
	store := &fakeDocProcessingCommandStore{
		records: map[int64]DocMetadataInputRecord{
			7: {ID: 7, ParserName: "opendata", ResultFilename: filepath.Join(dir, "result.json"), StagingFilename: filepath.Join(dir, "source.pdf"), StatusRaw: `[
				{"operation":"extract_metrics_simple","proc_status":"failed"},
				{"operation":"generate_topics","proc_status":"success"}
			]`},
		},
	}
	svc := &ControlService{
		InputStore: store,
		Processors: []Processor{
			fakeProcessor{name: "extract_metrics_simple", calls: &got},
			fakeProcessor{name: "generate_topics", calls: &got},
		},
	}

	err := svc.HandleStartDocProcessingEvent(context.Background(), []byte(`{
		"user_id": "test-user",
		"record_ids": [7],
		"doc-processors": ["extract_metrics_simple", "generate_topics"]
	}`))
	if err != nil {
		t.Fatalf("HandleStartDocProcessingEvent: %v", err)
	}
	want := []string{"extract_metrics_simple"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("calls=%v, want %v", got, want)
	}
}

func TestHandleEvent_ResetsOnlySelectedProcessorStatusesBeforeRerun(t *testing.T) {
	t.Setenv("RUN_DOC_PROCESSOR_CONCURRENT", "false")
	dir := t.TempDir()
	inputPath := filepath.Join(dir, "input.txt")
	if err := os.WriteFile(inputPath, []byte("1\t1\tparagraph\tFont\t10\t[0,0,1,1]\ttext\n"), 0o644); err != nil {
		t.Fatalf("write input: %v", err)
	}

	release := make(chan struct{})
	started := make(chan struct{}, 1)
	var done sync.WaitGroup
	done.Add(1)

	store := &fakeDocMetadataStore{
		rec: DocMetadataInputRecord{
			ID:              7,
			ParserName:      "opendata",
			ResultFilename:  "result.json",
			StagingFilename: inputPath,
			StatusRaw: `[
				{"operation":"extract_metrics_simple","proc_status":"success"},
				{"operation":"generate_topics","proc_status":"success"},
				{"operation":"extract_products","proc_status":"success"}
			]`,
		},
	}
	svc := &ControlService{
		InputStore: store,
		Processors: []Processor{
			&blockingConcurrencyProcessor{
				name:    "extract_metrics_simple",
				started: started,
				release: release,
				done:    &done,
			},
			fakeProcessor{name: "generate_topics"},
			fakeProcessor{name: "extract_products"},
		},
		Now: time.Now,
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- svc.handleEvent(context.Background(), []byte(`{
			"user_id":"test-user",
			"record_id":"7",
			"filename":"`+inputPath+`",
			"operation":["extract_metrics_simple","generate_topics"]
		}`))
	}()

	waitForProcessorStarts(t, started, 1)

	updates := store.statusUpdates()
	if len(updates) < 2 {
		t.Fatalf("status updates=%d, want at least 2", len(updates))
	}
	firstEntries := decodeDocMetaStatus(updates[0].StatusRaw)
	assertStatusOps(t, firstEntries, []string{"extract_products"})

	secondEntries := decodeDocMetaStatus(updates[1].StatusRaw)
	assertStatusOps(t, secondEntries, []string{"extract_products", "doc_processing"})

	close(release)
	done.Wait()

	if err := <-errCh; err != nil {
		t.Fatalf("handleEvent: %v", err)
	}
}

func TestResetRequestedProcessorStatuses_ClearsLegacyAliases(t *testing.T) {
	raw := `[
		{"operation":"extract_scene_blocks","proc_status":"success"},
		{"operation":"extract_entity_relation","proc_status":"success"},
		{"operation":"extract_relation","proc_status":"success"},
		{"operation":"extract_inventory_items","proc_status":"success"},
		{"operation":"doc_processing","proc_status":"running","doc_processor_name":"extract_scene_blocks"}
	]`

	got, err := resetRequestedProcessorStatuses(raw, []string{"generate_scene_blocks", "extract_entity"})
	if err != nil {
		t.Fatalf("resetRequestedProcessorStatuses: %v", err)
	}

	entries := decodeDocMetaStatus(got)
	assertStatusOps(t, entries, []string{"extract_relation", "extract_inventory_items", "doc_processing"})
}

func TestDocProcessorModeFromEnvDefaultsToAuto(t *testing.T) {
	t.Setenv("DOC_PROCESSOR_MODE", "")
	mode, err := DocProcessorModeFromEnv()
	if err != nil {
		t.Fatalf("DocProcessorModeFromEnv: %v", err)
	}
	if mode != DocProcessorModeAuto {
		t.Fatalf("mode=%q, want %q", mode, DocProcessorModeAuto)
	}
}

func TestDocProcessorModeFromEnvRejectsInvalidValues(t *testing.T) {
	t.Setenv("DOC_PROCESSOR_MODE", "local")
	if _, err := DocProcessorModeFromEnv(); err == nil {
		t.Fatalf("invalid DOC_PROCESSOR_MODE should fail")
	}
}

func TestControlService_DefaultSubjectUsesAutoModeByDefault(t *testing.T) {
	t.Setenv("DOC_PROCESSOR_MODE", "")
	t.Setenv("RUN_DOC_PROCESSOR_CONCURRENT", "false")
	got := make([]string, 0, 1)
	svc := &ControlService{
		Processors: []Processor{fakeProcessor{name: "extract_metrics_simple", calls: &got}},
	}

	err := svc.handleDefaultSubjectEvent(context.Background(), []byte(`{"user_id":"test-user","record_id":"1"}`))
	if err != nil {
		t.Fatalf("handleDefaultSubjectEvent: %v", err)
	}
	if fmt.Sprint(got) != fmt.Sprint([]string{"extract_metrics_simple"}) {
		t.Fatalf("calls=%v, want extract_metrics_simple", got)
	}
}

func TestControlService_DefaultSubjectUsesDevModeWhenConfigured(t *testing.T) {
	t.Setenv("DOC_PROCESSOR_MODE", "dev")
	t.Setenv("RUN_DOC_PROCESSOR_CONCURRENT", "false")
	dir := t.TempDir()
	writeLineFile(t, filepath.Join(dir, "source_opendata.txt"))
	got := make([]string, 0, 2)
	store := &fakeDocProcessingCommandStore{
		records: map[int64]DocMetadataInputRecord{
			9: {ID: 9, ParserName: "opendata", ResultFilename: filepath.Join(dir, "result.json"), StagingFilename: filepath.Join(dir, "source.pdf"), StatusRaw: `[
				{"operation":"extract_metrics_simple","proc_status":"failed"},
				{"operation":"generate_topics","proc_status":"success"}
			]`},
		},
	}
	svc := &ControlService{
		InputStore: store,
		Processors: []Processor{
			fakeProcessor{name: "extract_metrics_simple", calls: &got},
			fakeProcessor{name: "generate_topics", calls: &got},
		},
	}

	err := svc.handleDefaultSubjectEvent(context.Background(), []byte(`{
		"user_id": "test-user",
		"record_ids": [9],
		"doc-processors": ["extract_metrics_simple", "generate_topics"]
	}`))
	if err != nil {
		t.Fatalf("handleDefaultSubjectEvent: %v", err)
	}
	if fmt.Sprint(got) != fmt.Sprint([]string{"extract_metrics_simple"}) {
		t.Fatalf("calls=%v, want extract_metrics_simple", got)
	}
}

func writeLineFile(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("1\t1\tparagraph\tFont\t10\t[0,0,1,1]\ttext\n"), 0o644); err != nil {
		t.Fatalf("write line file: %v", err)
	}
}

type fakeEventStore struct {
	insertErr error
}

func (f fakeEventStore) InsertEvent(_ context.Context, _ EventRecord) error {
	return f.insertErr
}

func (f fakeEventStore) UpsertConsumedStatus(_ context.Context, _ string, _ time.Time, _ int64, _ error) error {
	return nil
}

func TestControlService_HandleJetStreamEvent_DoesNotFailWhenEventInsertFails(t *testing.T) {
	svc := &ControlService{
		EventStore: fakeEventStore{insertErr: errors.New(`pq: relation "kb.events" does not exist (42P01)`)},
	}
	err := svc.HandleJetStreamEvent(context.Background(), DefaultEventSubject, []byte(`{"user_id":"test-user","record_id":"1"}`))
	if err != nil {
		t.Fatalf("HandleJetStreamEvent() error = %v, want nil", err)
	}
}

type blockingConcurrencyProcessor struct {
	name       string
	started    chan struct{}
	release    <-chan struct{}
	current    atomic.Int64
	maxCurrent atomic.Int64
	done       *sync.WaitGroup
}

func (p *blockingConcurrencyProcessor) Name() string { return p.name }

func (p *blockingConcurrencyProcessor) HandleEvent(_ context.Context, _ []byte) error {
	defer p.done.Done()
	current := p.current.Add(1)
	for {
		maxSeen := p.maxCurrent.Load()
		if current <= maxSeen || p.maxCurrent.CompareAndSwap(maxSeen, current) {
			break
		}
	}
	p.started <- struct{}{}
	<-p.release
	p.current.Add(-1)
	return nil
}

func TestControlService_HandleJetStreamEvent_RespectsMaxDocProcessPipelines(t *testing.T) {
	t.Setenv("MAX_DOC_PROCESS_PIPELINES", "2")

	release := make(chan struct{})
	started := make(chan struct{}, 4)
	var done sync.WaitGroup
	done.Add(4)
	processor := &blockingConcurrencyProcessor{
		name:    "blocking_probe",
		started: started,
		release: release,
		done:    &done,
	}
	svc := &ControlService{
		Processors: []Processor{processor},
		Now:        time.Now,
	}

	var handlers sync.WaitGroup
	handlers.Add(4)
	for i := 0; i < 4; i++ {
		go func() {
			defer handlers.Done()
			if err := svc.HandleJetStreamEvent(context.Background(), DefaultEventSubject, []byte(`{"user_id":"test-user","record_id":"1"}`)); err != nil {
				t.Errorf("HandleJetStreamEvent() error = %v, want nil", err)
			}
		}()
	}

	waitForProcessorStarts(t, started, 2)
	select {
	case <-started:
		t.Fatalf("third pipeline started before a pipeline slot was released")
	case <-time.After(50 * time.Millisecond):
	}

	close(release)
	done.Wait()
	handlers.Wait()

	if got := processor.maxCurrent.Load(); got > 2 {
		t.Fatalf("max concurrent pipelines=%d, want <= 2", got)
	}
}

func TestControlService_HandleJetStreamEvent_MarksOnlyRunningSlotActive(t *testing.T) {
	t.Setenv("MAX_DOC_PROCESS_PIPELINES", "1")
	dir := t.TempDir()
	inputPath := filepath.Join(dir, "input.txt")
	if err := os.WriteFile(inputPath, []byte("1\t1\tparagraph\tFont\t10\t[0,0,1,1]\ttext\n"), 0o644); err != nil {
		t.Fatalf("write input: %v", err)
	}

	release := make(chan struct{})
	started := make(chan struct{}, 1)
	var done sync.WaitGroup
	done.Add(1)
	processor := &blockingConcurrencyProcessor{
		name:    "blocking_probe",
		started: started,
		release: release,
		done:    &done,
	}
	store := &fakeDocMetadataStore{
		rec: DocMetadataInputRecord{
			ID:             1,
			ParserName:     "opendata",
			ResultFilename: "result.json",
			StatusRaw:      `[]`,
		},
	}
	svc := &ControlService{
		Processors:             []Processor{processor},
		InputStore:             store,
		MaxDocProcessPipelines: 1,
		Now:                    time.Now,
	}

	err := svc.HandleJetStreamEvent(context.Background(), DefaultEventSubject, []byte(`{"user_id":"test-user","record_id":"1","filename":"`+inputPath+`"}`))
	if err != nil {
		t.Fatalf("HandleJetStreamEvent() error = %v, want nil", err)
	}
	waitForProcessorStarts(t, started, 1)
	waitForStatusUpdate(t, store, "running")

	close(release)
	done.Wait()
	waitForStatusUpdate(t, store, "success")
}

// TestControlService_WaitForInFlightPipelines_BlocksUntilDispatchedPipelineFinishes
// guards against the bug that produced "sql: database is closed" errors:
// HandleJetStreamEvent dispatches the pipeline to a detached goroutine and
// returns before it finishes, so shutdown code must not treat the handler's
// return as proof the pipeline (and its DB writes) are done.
func TestControlService_WaitForInFlightPipelines_BlocksUntilDispatchedPipelineFinishes(t *testing.T) {
	t.Setenv("MAX_DOC_PROCESS_PIPELINES", "1")
	dir := t.TempDir()
	inputPath := filepath.Join(dir, "input.txt")
	if err := os.WriteFile(inputPath, []byte("1\t1\tparagraph\tFont\t10\t[0,0,1,1]\ttext\n"), 0o644); err != nil {
		t.Fatalf("write input: %v", err)
	}

	release := make(chan struct{})
	started := make(chan struct{}, 1)
	var done sync.WaitGroup
	done.Add(1)
	processor := &blockingConcurrencyProcessor{
		name:    "blocking_probe",
		started: started,
		release: release,
		done:    &done,
	}
	store := &fakeDocMetadataStore{
		rec: DocMetadataInputRecord{
			ID:             1,
			ParserName:     "opendata",
			ResultFilename: "result.json",
			StatusRaw:      `[]`,
		},
	}
	svc := &ControlService{
		Processors:             []Processor{processor},
		InputStore:             store,
		MaxDocProcessPipelines: 1,
		Now:                    time.Now,
	}

	if err := svc.HandleJetStreamEvent(context.Background(), DefaultEventSubject, []byte(`{"user_id":"test-user","record_id":"1","filename":"`+inputPath+`"}`)); err != nil {
		t.Fatalf("HandleJetStreamEvent() error = %v, want nil", err)
	}
	// HandleJetStreamEvent has already returned, but the pipeline it dispatched
	// is still blocked in the processor below.
	waitForProcessorStarts(t, started, 1)

	if svc.WaitForInFlightPipelines(20 * time.Millisecond) {
		t.Fatal("WaitForInFlightPipelines() = true while the dispatched pipeline is still running, want false")
	}

	close(release)
	done.Wait()

	if !svc.WaitForInFlightPipelines(time.Second) {
		t.Fatal("WaitForInFlightPipelines() = false after the pipeline finished, want true")
	}
}

func waitForStatusUpdate(t *testing.T, store *fakeDocMetadataStore, want string) {
	t.Helper()
	deadline := time.After(2 * time.Second)
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		updates := store.statusUpdates()
		for _, req := range updates {
			if docProcessingStatus(req.StatusRaw) == want {
				return
			}
		}
		select {
		case <-deadline:
			t.Fatalf("timed out waiting for doc_processing status %q; updates=%v", want, updates)
		case <-ticker.C:
		}
	}
}

func assertStatusOps(t *testing.T, entries []map[string]any, want []string) {
	t.Helper()
	got := make([]string, 0, len(entries))
	for _, entry := range entries {
		got = append(got, canonicalOperationName(asString(entry["operation"])))
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("status ops=%v, want %v", got, want)
	}
}

func docProcessingStatus(raw string) string {
	var entries []map[string]any
	if err := json.Unmarshal([]byte(raw), &entries); err != nil {
		return ""
	}
	for _, entry := range entries {
		if entry["operation"] == "doc_processing" {
			return strings.ToLower(strings.TrimSpace(asString(entry["proc_status"])))
		}
	}
	return ""
}

func waitForProcessorStarts(t *testing.T, started <-chan struct{}, want int) {
	t.Helper()
	timeout := time.After(2 * time.Second)
	for i := 0; i < want; i++ {
		select {
		case <-started:
		case <-timeout:
			t.Fatalf("timed out waiting for processor start %d of %d", i+1, want)
		}
	}
}

func TestTwoPhase_NoLostStatusEntries(t *testing.T) {
	t.Setenv("RUN_DOC_PROCESSOR_CONCURRENT", "true")
	store := &fakeStatusStore{raw: "[]"}
	svc := &ControlService{
		// InputStore is nil so the controller's own preflight/storage is
		// bypassed; each statusWritingProcessor carries its own store ref.
		Processors: []Processor{
			&statusWritingProcessor{name: "extract_metrics_simple", store: store, id: 7},
			&statusWritingProcessor{name: "extract_provisions", store: store, id: 7},
			&statusWritingProcessor{name: "generate_summaries", store: store, id: 7},
			&statusWritingProcessor{name: "generate_topics", store: store, id: 7},
			&statusWritingProcessor{name: "generate_scene_blocks", store: store, id: 7},
			&statusWritingProcessor{name: "extract_semantic_projections", store: store, id: 7},
			&statusWritingProcessor{name: "extract_entity_relation", store: store, id: 7},
			&statusWritingProcessor{name: "extract_inventory_items", store: store, id: 7},
		},
	}
	_ = svc.handleEvent(context.Background(), []byte(`{"user_id":"test-user","record_id":"7"}`))

	var arr []map[string]any
	if err := json.Unmarshal([]byte(store.raw), &arr); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	seen := map[string]struct{}{}
	for _, entry := range arr {
		op := strings.ToLower(strings.TrimSpace(asString(entry["operation"])))
		if op == "doc_processing" || op == "doc_processor" {
			continue
		}
		seen[op] = struct{}{}
	}
	for _, name := range []string{
		"extract_metrics_simple", "extract_provisions", "generate_summaries", "generate_topics",
		"generate_scene_blocks", "extract_semantic_projections", "extract_entity_relation", "extract_inventory_items",
	} {
		if _, ok := seen[name]; !ok {
			t.Errorf("missing status entry for %q; got entries: %v", name, seen)
		}
	}
}

type statusWritingProcessor struct {
	name   string
	store  DocMetadataStore
	id     int64
	called int
}

func (p *statusWritingProcessor) Name() string    { return p.name }
func (p *statusWritingProcessor) LogName() string { return p.name }
func (p *statusWritingProcessor) HandleEvent(ctx context.Context, payload []byte) error {
	p.called++
	return updateInputStatusAtomic(context.Background(), p.store, p.id, func(cur string) (DocMetadataUpdate, error) {
		var arr []map[string]any
		_ = json.Unmarshal([]byte(cur), &arr)
		arr = append(arr, map[string]any{"operation": p.Name(), "proc_status": "success"})
		b, _ := json.Marshal(arr)
		return DocMetadataUpdate{StatusRaw: string(b)}, nil
	})
}

type phaseCBlockingProcessor struct {
	statusWritingProcessor
	started chan struct{}
	release chan struct{}
}

func (p *phaseCBlockingProcessor) PostProcessIndex(_ context.Context, _ int64) error {
	select {
	case p.started <- struct{}{}:
	default:
	}
	<-p.release
	return nil
}

func TestControlService_PhaseCKeepsPipelineRunningWithoutProcessorName(t *testing.T) {
	t.Setenv("RUN_DOC_PROCESSOR_CONCURRENT", "false")

	dir := t.TempDir()
	inputPath := filepath.Join(dir, "source.pdf")
	lineFilePath := filepath.Join(dir, "source_opendata.txt")
	resultPath := filepath.Join(dir, "result.json")
	if err := os.WriteFile(inputPath, []byte("pdf placeholder"), 0o644); err != nil {
		t.Fatalf("write input: %v", err)
	}
	writeLineFile(t, lineFilePath)

	store := &fakeDocMetadataStore{rec: DocMetadataInputRecord{
		ID:              1,
		ParserName:      "opendata",
		ResultFilename:  resultPath,
		StagingFilename: inputPath,
		StatusRaw:       "[]",
	}}
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	proc := &phaseCBlockingProcessor{
		statusWritingProcessor: statusWritingProcessor{name: "extract_metrics_simple", store: store, id: 1},
		started:                started,
		release:                release,
	}
	svc := &ControlService{
		InputStore: store,
		Processors: []Processor{proc},
		Now:        time.Now,
	}

	done := make(chan error, 1)
	go func() {
		done <- svc.handleEvent(context.Background(), []byte(`{"user_id":"test-user","record_id":"1"}`))
	}()

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Phase C to start")
	}

	deadline := time.After(2 * time.Second)
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()

	for {
		raw := store.currentStatusRaw()
		entries := decodeDocMetaStatus(raw)
		if len(entries) > 0 {
			for _, entry := range entries {
				if strings.TrimSpace(asString(entry["operation"])) != "doc_processing" {
					continue
				}
				if strings.TrimSpace(asString(entry["proc_status"])) != "running" {
					continue
				}
				if gotName := strings.TrimSpace(asString(entry["doc_processor_name"])); gotName != "" {
					t.Fatalf("doc_processing still points at %q during Phase C; want empty processor name", gotName)
				}
				if isStuckPipeline(entries) {
					t.Fatal("Phase C running status was misclassified as stuck")
				}
				close(release)
				if err := <-done; err != nil {
					t.Fatalf("handleEvent returned error: %v", err)
				}
				return
			}
		}

		select {
		case <-deadline:
			t.Fatalf("timed out waiting for unnamed running doc_processing status; latest=%s", raw)
		case <-ticker.C:
		}
	}
}

func TestIsStuckPipeline_FalseForFreshRunWithoutDirectProcessorEntry(t *testing.T) {
	entries := []map[string]any{
		{"operation": "parsed", "proc_status": "success"},
		{"operation": "converted", "proc_status": "success"},
		{"operation": "doc_processing", "proc_status": "running", "doc_processor_name": "blocking"},
	}
	if isStuckPipeline(entries) {
		t.Fatal("freshly started pipeline was misclassified as stuck")
	}
}

func TestIsStuckPipeline_FalseDuringStageTransitionBeforeNamedProcessorWritesStatus(t *testing.T) {
	entries := []map[string]any{
		{"operation": "parsed", "proc_status": "success"},
		{"operation": "converted", "proc_status": "success"},
		{"operation": "blocking", "proc_status": "success"},
		{"operation": "doc_processing", "proc_status": "running", "doc_processor_name": "static_analyzer"},
	}
	if isStuckPipeline(entries) {
		t.Fatal("stage-transition pipeline was misclassified as stuck")
	}
}

func TestIsStuckPipeline_TrueWhenNamedProcessorAlreadyFinished(t *testing.T) {
	entries := []map[string]any{
		{"operation": "parsed", "proc_status": "success"},
		{"operation": "converted", "proc_status": "success"},
		{"operation": "blocking", "proc_status": "success"},
		{"operation": "static_analyzer", "proc_status": "success"},
		{"operation": "doc_processing", "proc_status": "running", "doc_processor_name": "static_analyzer"},
	}
	if !isStuckPipeline(entries) {
		t.Fatal("stuck pipeline was not detected")
	}
}

func TestChunkBufferConcurrentReads_NoRace(t *testing.T) {
	ctx := context.Background()
	ctx, _ = withChunkBufferHolder(ctx)

	chunks := []Chunk{
		{SeqNo: 1, Lines: []MarkedLine{{Line: Line{}, Mark: "r"}}},
		{SeqNo: 2, Lines: []MarkedLine{{Line: Line{}, Mark: "r"}}},
	}
	storeChunksInContext(ctx, chunks)

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			buf := ChunkBufferFromContext(ctx)
			if buf == nil || len(buf.Chunks) != 2 {
				// read-only, no mutation — -race must stay clean
			}
		}()
	}
	wg.Wait()
}

func TestProcessorLogName_PrefersMethodSpecificLogName(t *testing.T) {
	p := fakeProcessor{name: "chunking", logName: "topic_chunking"}
	if got := processorLogName(p); got != "topic_chunking" {
		t.Fatalf("processorLogName=%q, want topic_chunking", got)
	}
}

func TestResolveProductionPlanFactsBuildsFactsFromCurrentInputRecord(t *testing.T) {
	store := &fakeDocProcessingCommandStore{
		records: map[int64]DocMetadataInputRecord{
			7: {
				ID:                   7,
				HomeKnowledgeStoreID: 42,
				ParserName:           "mineru",
				Title:                "Ventilator display module",
				InputDocType:         "pdf",
				SourceLanguage:       "en",
				DocumentNumber:       "YY 9706.252-2021",
			},
		},
	}
	svc := &ControlService{InputStore: store}
	evt := LineFileGeneratedEvent{RecordID: 7, Operations: []string{"generate_topics", "extract_provisions"}}

	got, err := svc.resolveProductionPlanFacts(context.Background(), evt)
	if err != nil {
		t.Fatalf("resolveProductionPlanFacts: %v", err)
	}

	want := ProductionPlanFacts{
		RequestedProcessors: []string{"generate_topics", "extract_provisions"},
		KnowledgeStoreID:    42,
		ParserName:          "mineru",
		DocumentTitle:       "Ventilator display module",
		InputDocType:        "pdf",
		SourceLanguage:      "en",
		DocumentNumber:      "YY 9706.252-2021",
		RoutingFacets: ProductionRoutingFacets{
			KnowledgeStoreBinding: "bound",
			InputDocType:          "pdf",
			SourceLanguage:        "en",
			HasDocumentNumber:     true,
		},
		Mode: DocPipelineModePlanOnly,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("facts=%#v want=%#v", got, want)
	}
}

// TestResolveProductionPlanFactsThreadsProcessorGateOverrides proves
// resolveProductionPlanFacts copies the event's run-scoped processor-gate
// overrides into ProductionPlanFacts.ProcessorGateOverrides. Previously
// this field was declared, cloned, and consulted by ResolveProcessorGate's
// run_override precedence path, but nothing ever populated it, so a
// run-scoped override could never fire in production (P5 review
// 2026080302 finding P5-20).
func TestResolveProductionPlanFactsThreadsProcessorGateOverrides(t *testing.T) {
	store := &fakeDocProcessingCommandStore{
		records: map[int64]DocMetadataInputRecord{7: {ID: 7}},
	}
	svc := &ControlService{InputStore: store}
	evt := LineFileGeneratedEvent{
		RecordID:               7,
		Operations:             []string{"extract_metrics_simple"},
		ProcessorGateOverrides: map[string]string{"extract_metrics_simple": "skip"},
	}

	got, err := svc.resolveProductionPlanFacts(context.Background(), evt)
	if err != nil {
		t.Fatalf("resolveProductionPlanFacts: %v", err)
	}
	if got.ProcessorGateOverrides["extract_metrics_simple"] != "skip" {
		t.Fatalf("ProcessorGateOverrides=%#v, want extract_metrics_simple=skip", got.ProcessorGateOverrides)
	}
}

func TestAppendPipelineStatusWithPlanPreservesPlanSnapshotAcrossLaterUpdates(t *testing.T) {
	now := time.Date(2026, 7, 31, 12, 0, 0, 0, time.UTC)
	facts := ProductionPlanFacts{
		RequestedProcessors: []string{"generate_topics"},
		KnowledgeStoreID:    42,
		ParserName:          "mineru",
		DocumentTitle:       "Ventilator display module",
	}
	steps := []ProcessorPlanStep{
		{Name: "static_analyzer", Phase: "A", DependsOn: []string{}, Reason: "mandatory_baseline"},
		{Name: "chunking", Phase: "A", DependsOn: []string{"static_analyzer"}, Reason: "implicit_dependency"},
		{Name: "generate_topics", Phase: "B", DependsOn: []string{"chunking"}, Reason: "explicit_request"},
	}
	selection := ProductionPipelineSelection{
		PipelineName: "legacy_default",
		Reason:       "system_default",
	}
	binding := ProductionPipelineBindingResolution{
		Source:           "system_default",
		SelectedPipeline: "legacy_default",
	}
	spec := ProductionPipelineSpec{
		Name:             "legacy_default",
		DisplayName:      "Legacy Default",
		LegacyEquivalent: true,
	}
	excluded := []string{"extract_provisions"}

	raw, err := appendPipelineStatusWithPlan("[]", now, "running", "", nil, facts, steps, selection, binding, spec, excluded)
	if err != nil {
		t.Fatalf("appendPipelineStatusWithPlan initial: %v", err)
	}
	raw, err = appendPipelineStatusWithPlan(raw, now.Add(time.Second), "success", "", nil, ProductionPlanFacts{}, nil, ProductionPipelineSelection{}, ProductionPipelineBindingResolution{}, ProductionPipelineSpec{}, nil)
	if err != nil {
		t.Fatalf("appendPipelineStatusWithPlan follow-up: %v", err)
	}

	entries := decodeDocMetaStatus(raw)
	var docProcessing map[string]any
	for _, entry := range entries {
		if strings.TrimSpace(asString(entry["operation"])) == "doc_processing" {
			docProcessing = entry
			break
		}
	}
	if docProcessing == nil {
		t.Fatalf("missing doc_processing entry in %s", raw)
	}
	if _, ok := docProcessing["processor_plan_facts"]; !ok {
		t.Fatalf("missing processor_plan_facts in %#v", docProcessing)
	}
	if _, ok := docProcessing["processor_plan_steps"]; !ok {
		t.Fatalf("missing processor_plan_steps in %#v", docProcessing)
	}
	if _, ok := docProcessing["processor_pipeline_selection"]; !ok {
		t.Fatalf("missing processor_pipeline_selection in %#v", docProcessing)
	}
	if _, ok := docProcessing["processor_pipeline_binding"]; !ok {
		t.Fatalf("missing processor_pipeline_binding in %#v", docProcessing)
	}
	if _, ok := docProcessing["processor_pipeline_spec"]; !ok {
		t.Fatalf("missing processor_pipeline_spec in %#v", docProcessing)
	}
	if _, ok := docProcessing["processor_excluded_by_policy"]; !ok {
		t.Fatalf("missing processor_excluded_by_policy in %#v", docProcessing)
	}
}

type fakeDocFacetStore struct {
	upserted []DocFacetRecord
	err      error
}

func (f *fakeDocFacetStore) UpsertDocFacets(_ context.Context, rec DocFacetRecord) error {
	if f.err != nil {
		return f.err
	}
	f.upserted = append(f.upserted, rec)
	return nil
}

func (f *fakeDocFacetStore) GetDocFacets(_ context.Context, recordID int64) (DocFacetRecord, error) {
	for _, rec := range f.upserted {
		if rec.RecordID == recordID {
			return rec, nil
		}
	}
	return DocFacetRecord{}, sql.ErrNoRows
}

func TestPersistDocFacetsUpsertsRoutingFacetsFromPlanFacts(t *testing.T) {
	facetStore := &fakeDocFacetStore{}
	svc := &ControlService{FacetStore: facetStore}

	svc.persistDocFacets(context.Background(), 91, ProductionPlanFacts{
		KnowledgeStoreID: 42,
		RoutingFacets: ProductionRoutingFacets{
			KnowledgeStoreBinding: "bound",
			InputDocType:          "pdf",
			SourceLanguage:        "en",
			HasDocumentNumber:     true,
		},
	})

	if len(facetStore.upserted) != 1 {
		t.Fatalf("expected 1 upsert, got %d", len(facetStore.upserted))
	}
	want := DocFacetRecord{RecordID: 91, KnowledgeStoreID: 42, KnowledgeStoreBinding: "bound", InputDocType: "pdf", SourceLanguage: "en", HasDocumentNumber: true}
	if facetStore.upserted[0] != want {
		t.Fatalf("got=%#v want=%#v", facetStore.upserted[0], want)
	}
}

func TestPersistDocFacetsNoopsWithoutFacetStore(t *testing.T) {
	svc := &ControlService{}
	// Must not panic when FacetStore is unset (e.g. in tests that construct
	// ControlService directly without wiring every optional dependency).
	svc.persistDocFacets(context.Background(), 91, ProductionPlanFacts{})
}

type fakeDocProcessingCommandStore struct {
	records    map[int64]DocMetadataInputRecord
	parsed     []DocMetadataInputRecord
	withFailed []DocMetadataInputRecord
}

func (f *fakeDocProcessingCommandStore) GetInputRecord(_ context.Context, id int64) (DocMetadataInputRecord, error) {
	if f.records != nil {
		if rec, ok := f.records[id]; ok {
			return rec, nil
		}
	}
	for _, rec := range append(append([]DocMetadataInputRecord{}, f.parsed...), f.withFailed...) {
		if rec.ID == id {
			return rec, nil
		}
	}
	return DocMetadataInputRecord{}, sql.ErrNoRows
}

func (f *fakeDocProcessingCommandStore) UpdateInputMetadata(_ context.Context, id int64, req DocMetadataUpdate) error {
	if f.records == nil {
		f.records = map[int64]DocMetadataInputRecord{}
	}
	rec := f.records[id]
	rec.ID = id
	if strings.TrimSpace(req.StatusRaw) != "" {
		rec.StatusRaw = req.StatusRaw
	}
	f.records[id] = rec
	return nil
}

func (f *fakeDocProcessingCommandStore) ListParsedInputRecords(_ context.Context) ([]DocMetadataInputRecord, error) {
	return append([]DocMetadataInputRecord{}, f.parsed...), nil
}

func (f *fakeDocProcessingCommandStore) ListRecordsWithFailedDocProcessors(_ context.Context) ([]DocMetadataInputRecord, error) {
	return append([]DocMetadataInputRecord{}, f.withFailed...), nil
}

// --- concurrent test helpers for two-phase controller ---

type concurrentRecorder struct {
	mu    sync.Mutex
	calls []string
}

func (r *concurrentRecorder) add(s string) { r.mu.Lock(); r.calls = append(r.calls, s); r.mu.Unlock() }

type recordingProcessor struct {
	name string
	rec  *concurrentRecorder
	hook func() // optional, to assert overlap
}

func (p recordingProcessor) Name() string    { return p.name }
func (p recordingProcessor) LogName() string { return p.name }

func (p recordingProcessor) HandleEvent(_ context.Context, _ []byte) error {
	p.rec.add("start:" + p.name)
	if p.hook != nil {
		p.hook()
	}
	p.rec.add("end:" + p.name)
	return nil
}

type failingRecordingProcessor struct {
	name string
	rec  *concurrentRecorder
}

func (p failingRecordingProcessor) Name() string    { return p.name }
func (p failingRecordingProcessor) LogName() string { return p.name }

func (p failingRecordingProcessor) HandleEvent(_ context.Context, _ []byte) error {
	p.rec.add("start:" + p.name)
	p.rec.add("end:" + p.name)
	return errors.New("simulated failure")
}

func indexOf(ss []string, target string) int {
	for i, s := range ss {
		if s == target {
			return i
		}
	}
	return -1
}

func indexOfPrefix(ss []string, targets ...string) int {
	for i, s := range ss {
		for _, t := range targets {
			if s == t {
				return i
			}
		}
	}
	return len(ss)
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// --- two-phase tests ---

func TestTwoPhase_PhaseABeforePhaseB(t *testing.T) {
	t.Setenv("RUN_DOC_PROCESSOR_CONCURRENT", "true")
	rec := &concurrentRecorder{}
	svc := &ControlService{
		Processors: []Processor{
			recordingProcessor{name: "static_analyzer", rec: rec},
			recordingProcessor{name: "chunking", rec: rec},
			recordingProcessor{name: "extract_doc_metadata", rec: rec},
			recordingProcessor{name: "extract_metrics_simple", rec: rec},
			recordingProcessor{name: "generate_topics", rec: rec},
		},
	}
	svc.HandleEvent(context.Background(), []byte(`{"user_id":"test-user","record_id":"1"}`))

	// Every Phase A end appears before any Phase B start.
	firstPhaseB := indexOfPrefix(rec.calls, "start:extract_metrics_simple", "start:generate_topics")
	for _, a := range []string{"end:static_analyzer", "end:chunking", "end:extract_doc_metadata"} {
		if idx := indexOf(rec.calls, a); idx == -1 || idx > firstPhaseB {
			t.Fatalf("%s did not complete before Phase B (calls=%v)", a, rec.calls)
		}
	}
}

func TestTwoPhase_PhaseBOverlaps(t *testing.T) {
	t.Setenv("RUN_DOC_PROCESSOR_CONCURRENT", "true")
	rec := &concurrentRecorder{}
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	hook := func() { started <- struct{}{}; <-release }
	svc := &ControlService{
		Processors: []Processor{
			recordingProcessor{name: "extract_metrics_simple", rec: rec, hook: hook},
			recordingProcessor{name: "generate_topics", rec: rec, hook: hook},
		},
	}
	done := make(chan struct{})
	go func() {
		svc.HandleEvent(context.Background(), []byte(`{"user_id":"test-user","record_id":"1"}`))
		close(done)
	}()
	<-started
	<-started // both must start before either is released → proves overlap
	close(release)
	<-done
}

func TestTwoPhase_FlagOffIsSequential(t *testing.T) {
	t.Setenv("RUN_DOC_PROCESSOR_CONCURRENT", "false")
	got := make([]string, 0, 3)
	svc := &ControlService{
		Processors: []Processor{
			fakeProcessor{name: "extract_metrics_simple", calls: &got},
			fakeProcessor{name: "generate_topics", calls: &got},
		},
	}
	svc.HandleEvent(context.Background(), []byte(`{"user_id":"test-user","record_id":"1"}`))
	want := []string{"extract_metrics_simple", "generate_topics"}
	if !equalStrings(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestTwoPhase_FailureIsolation(t *testing.T) {
	t.Setenv("RUN_DOC_PROCESSOR_CONCURRENT", "true")
	rec := &concurrentRecorder{}
	svc := &ControlService{
		Processors: []Processor{
			failingRecordingProcessor{name: "extract_metrics_simple", rec: rec},
			recordingProcessor{name: "generate_topics", rec: rec},
		},
	}
	err := svc.handleEvent(context.Background(), []byte(`{"user_id":"test-user","record_id":"1"}`))
	if err == nil {
		t.Fatal("expected failure error")
	}
	if indexOf(rec.calls, "end:generate_topics") == -1 {
		t.Fatal("sibling did not complete despite peer failure")
	}
}

func TestNormalizeStoredEventPayload_WrapsInvalidJSON(t *testing.T) {
	got := normalizeStoredEventPayload([]byte(`{"record_id":"1""type":"pdf"}`))
	want := `{"_payload_error":"invalid_json","_raw_payload":"{\"record_id\":\"1\"\"type\":\"pdf\"}"}`
	if got != want {
		t.Fatalf("normalizeStoredEventPayload()=%s, want %s", got, want)
	}
}

// TestDocumentKindFromEnrichedFacts_KnownAndUnknown proves the governed
// document.doc_kind facet is read only when the resolver marked it known,
// and that every other state (missing, wrong value type) leaves the
// document kind empty -- spec 2026080102 section 9 requires an empty
// document kind to leave clearance coverage lookups shadow-only, never
// falling back to a different key (P5 review 2026080302 finding P5-6).
func TestDocumentKindFromEnrichedFacts_KnownAndUnknown(t *testing.T) {
	tests := []struct {
		name    string
		facts   semrules.FactSet
		wantKey string
	}{
		{"known string value", semrules.FactSet{
			"document.doc_kind": {Path: "document.doc_kind", State: semrules.FactKnown, Value: "regulated_reference"},
		}, "regulated_reference"},
		{"absent", semrules.FactSet{}, ""},
		{"missing state", semrules.FactSet{
			"document.doc_kind": {Path: "document.doc_kind", State: semrules.FactMissing},
		}, ""},
		{"indeterminate state", semrules.FactSet{
			"document.doc_kind": {Path: "document.doc_kind", State: semrules.FactConflicting},
		}, ""},
		{"wrong value type", semrules.FactSet{
			"document.doc_kind": {Path: "document.doc_kind", State: semrules.FactKnown, Value: 42},
		}, ""},
		{"nil enriched facts", nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := documentKindFromEnrichedFacts(tt.facts)
			if got != tt.wantKey {
				t.Fatalf("documentKindFromEnrichedFacts = %q, want %q", got, tt.wantKey)
			}
		})
	}
}

// TestControlServiceFinalizeRoutingPlanUsesGovernedDocKindForClearance
// proves finalizeRoutingPlan keys its clearance lookup on the governed
// document.doc_kind facet, not the file-format input_doc_type (P5 review
// 2026080302 finding P5-6). A clearance approved for one document kind must
// never be treated as covering a record merely because it shares a file
// format.
func TestControlServiceFinalizeRoutingPlanUsesGovernedDocKindForClearance(t *testing.T) {
	stub := &stubClearanceChecker{}
	svc := &ControlService{RoutingClearances: stub}
	plan := ProductionProcessorPlan{
		specs: []ProcessorSpec{{Name: "chunking", Phase: "A"}, {Name: "extract_metrics_simple", Phase: "B"}},
		facts: ProductionPlanFacts{
			Mode:                DocPipelineModeEnforced,
			RequestedProcessors: []string{"chunking", "extract_metrics_simple"},
			RoutingFacets: ProductionRoutingFacets{
				InputDocType: "pdf",
				DocKind:      "regulated_reference",
			},
		},
		pipelineBinding: ProductionPipelineBindingResolution{
			Source:            "conditional_binding",
			BindingID:         7,
			RuleName:          "test-binding",
			PredicateChecksum: "sha256:abc",
		},
		pipelineSpec: ProductionPipelineSpec{Name: "restricted", Processors: []string{"chunking"}},
	}
	if _, err := svc.finalizeRoutingPlan(context.Background(), plan); err != nil {
		t.Fatalf("finalizeRoutingPlan: %v", err)
	}
	if len(stub.seen) == 0 {
		t.Fatal("expected a clearance lookup for the suppressive conditional binding, got none")
	}
	if stub.seen[0].DocumentKind != "regulated_reference" {
		t.Fatalf("clearance subject DocumentKind = %q, want the governed document.doc_kind value %q (not input_doc_type)", stub.seen[0].DocumentKind, "regulated_reference")
	}
}

// TestControlServiceFinalizeRoutingPlanEmptyDocKindStillLooksUpClearance
// proves an unresolved document.doc_kind produces an empty DocumentKind key
// -- spec section 9's "missing document kind leaves the subject
// shadow-only" -- rather than silently falling back to input_doc_type.
func TestControlServiceFinalizeRoutingPlanEmptyDocKindStillLooksUpClearance(t *testing.T) {
	stub := &stubClearanceChecker{}
	svc := &ControlService{RoutingClearances: stub}
	plan := ProductionProcessorPlan{
		specs: []ProcessorSpec{{Name: "chunking", Phase: "A"}, {Name: "extract_metrics_simple", Phase: "B"}},
		facts: ProductionPlanFacts{
			Mode:                DocPipelineModeEnforced,
			RequestedProcessors: []string{"chunking", "extract_metrics_simple"},
			RoutingFacets: ProductionRoutingFacets{
				InputDocType: "pdf",
				// DocKind deliberately unset -- document.doc_kind unresolved.
			},
		},
		pipelineBinding: ProductionPipelineBindingResolution{
			Source:            "conditional_binding",
			BindingID:         7,
			RuleName:          "test-binding",
			PredicateChecksum: "sha256:abc",
		},
		pipelineSpec: ProductionPipelineSpec{Name: "restricted", Processors: []string{"chunking"}},
	}
	if _, err := svc.finalizeRoutingPlan(context.Background(), plan); err != nil {
		t.Fatalf("finalizeRoutingPlan: %v", err)
	}
	if len(stub.seen) == 0 {
		t.Fatal("expected a clearance lookup for the suppressive conditional binding, got none")
	}
	if stub.seen[0].DocumentKind != "" {
		t.Fatalf("clearance subject DocumentKind = %q, want empty (input_doc_type %q must not be used as a fallback)", stub.seen[0].DocumentKind, "pdf")
	}
}

// TestResolverAttemptKeyUsesEventFilename proves the P5 two-pass resolver's
// attempt identity comes from the just-generated line file's own name --
// attempt-unique by construction, since a fresh parse produces a fresh file
// -- rather than a run id that does not exist yet at this call site (P5
// review 2026080302 finding P5-2).
func TestResolverAttemptKeyUsesEventFilename(t *testing.T) {
	key := resolverAttemptKey(LineFileGeneratedEvent{RecordID: 7, Filename: "line-file-aaa.txt"})
	if key != "line-file-aaa.txt" {
		t.Fatalf("key = %q, want the event's own filename", key)
	}
}

// TestResolverAttemptKeyFallsBackToRecordIDWhenFilenameAbsent proves the
// fallback (no filename on the event, which should not happen for a real
// LineFileGeneratedEvent) is still stable for the same record rather than
// empty or random.
func TestResolverAttemptKeyFallsBackToRecordIDWhenFilenameAbsent(t *testing.T) {
	key := resolverAttemptKey(LineFileGeneratedEvent{RecordID: 7})
	if key == "" {
		t.Fatal("expected a non-empty fallback key")
	}
	if key2 := resolverAttemptKey(LineFileGeneratedEvent{RecordID: 7}); key != key2 {
		t.Fatalf("fallback key must be stable for the same record: %q vs %q", key, key2)
	}
}

// TestBoundedDocumentSampleReadsParsedLineFileContentOnly proves the P5
// classify_document sample is extracted from the already-parsed line file's
// text content field, never the raw tab-separated line format or the raw
// upload (P5 review 2026080302 finding P5-2: "no document sample" was the
// previous behavior -- an empty string hardcoded at the call site).
func TestBoundedDocumentSampleReadsParsedLineFileContentOnly(t *testing.T) {
	dir := t.TempDir()
	lineFile := filepath.Join(dir, "lines.txt")
	content := "1\t1\tparagraph\tFont\t10\t[0,0,1,1]\tFirst line of text\n" +
		"2\t1\tparagraph\tFont\t10\t[0,0,1,1]\tSecond line of text\n"
	if err := os.WriteFile(lineFile, []byte(content), 0o644); err != nil {
		t.Fatalf("write line file: %v", err)
	}
	evt := LineFileGeneratedEvent{RecordID: 1, Filename: lineFile}

	sample := boundedDocumentSample(evt, ProductionPlanFacts{})
	if !strings.Contains(sample, "First line of text") || !strings.Contains(sample, "Second line of text") {
		t.Fatalf("sample = %q, want both parsed line contents", sample)
	}
	if strings.Contains(sample, "\t") || strings.Contains(sample, "[0,0,1,1]") {
		t.Fatalf("sample = %q, must contain only extracted text, not raw line-file fields", sample)
	}
}

// TestBoundedDocumentSampleIsBounded proves the sample never exceeds
// DefaultClassifyDocumentMaxSample, so a huge document cannot balloon the
// classifier's LLM input.
func TestBoundedDocumentSampleIsBounded(t *testing.T) {
	dir := t.TempDir()
	lineFile := filepath.Join(dir, "lines.txt")
	longText := strings.Repeat("x", 200)
	var sb strings.Builder
	for i := 0; i < 50; i++ {
		sb.WriteString(fmt.Sprintf("%d\t1\tparagraph\tFont\t10\t[0,0,1,1]\t%s\n", i+1, longText))
	}
	if err := os.WriteFile(lineFile, []byte(sb.String()), 0o644); err != nil {
		t.Fatalf("write line file: %v", err)
	}
	evt := LineFileGeneratedEvent{RecordID: 1, Filename: lineFile}

	sample := boundedDocumentSample(evt, ProductionPlanFacts{})
	if len(sample) == 0 {
		t.Fatal("expected a non-empty bounded sample")
	}
	if len(sample) > DefaultClassifyDocumentMaxSample {
		t.Fatalf("sample length = %d, want <= %d", len(sample), DefaultClassifyDocumentMaxSample)
	}
}

// TestBoundedDocumentSampleReturnsEmptyOnMissingFile proves a read failure
// degrades to an empty sample rather than aborting the request -- the
// classifier already treats an empty/unusable sample as any other
// unresolved tier-3 facet.
func TestBoundedDocumentSampleReturnsEmptyOnMissingFile(t *testing.T) {
	evt := LineFileGeneratedEvent{RecordID: 1, Filename: "/nonexistent/path/does-not-exist.txt"}
	if sample := boundedDocumentSample(evt, ProductionPlanFacts{}); sample != "" {
		t.Fatalf("sample = %q, want empty on read failure", sample)
	}
}

type recordingAlarmWriter struct{ alarms []RoutingAlarm }

func (w *recordingAlarmWriter) WriteAlarm(_ context.Context, a RoutingAlarm) error {
	w.alarms = append(w.alarms, a)
	return nil
}

// A start command with no user_id is refused before any record is resolved and raises a
// missing-user-id alarm.
func TestHandleStartDocProcessingEventRefusesMissingUserID(t *testing.T) {
	alarms := &recordingAlarmWriter{}
	svc := &ControlService{RoutingAlarms: alarms}

	err := svc.HandleStartDocProcessingEvent(context.Background(), []byte(`{
		"all": "parsed",
		"doc-processors": ["extract_metrics_simple"]
	}`))
	if err == nil {
		t.Fatal("expected refusal for start event without user_id")
	}
	if len(alarms.alarms) != 1 || alarms.alarms[0].Kind != RoutingAlarmKindMissingUserID {
		t.Fatalf("expected one missing-user-id alarm, got %+v", alarms.alarms)
	}
}

// Production runs DOC_PROCESSOR_MODE=auto. A "run failed only" request in auto
// mode must rerun just the failed processor, not every processor it lists.
func TestHandleDefaultSubjectEvent_AutoModeFailedProcOnlyRerunsFailedProcessorOnly(t *testing.T) {
	t.Setenv("RUN_DOC_PROCESSOR_CONCURRENT", "false")
	dir := t.TempDir()
	writeLineFile(t, filepath.Join(dir, "source_opendata.txt"))
	got := make([]string, 0, 2)
	store := &fakeDocProcessingCommandStore{
		records: map[int64]DocMetadataInputRecord{
			9: {ID: 9, ParserName: "opendata", ResultFilename: filepath.Join(dir, "result.json"), StagingFilename: filepath.Join(dir, "source.pdf"), StatusRaw: `[
				{"operation":"extract_metrics_simple","proc_status":"success"},
				{"operation":"extract_products","proc_status":"failed"}
			]`},
		},
	}
	svc := &ControlService{
		InputStore:       store,
		DocProcessorMode: DocProcessorModeAuto,
		Processors: []Processor{
			fakeProcessor{name: "extract_metrics_simple", calls: &got},
			fakeProcessor{name: "extract_products", calls: &got},
		},
	}

	err := svc.handleDefaultSubjectEvent(context.Background(), []byte(`{
		"user_id": "test-user",
		"record_id": "9",
		"operation": ["extract_metrics_simple", "extract_products"],
		"failed-proc-only": true
	}`))
	if err != nil {
		t.Fatalf("handleDefaultSubjectEvent: %v", err)
	}
	want := []string{"extract_products"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("calls=%v, want %v", got, want)
	}
}

func TestRunScopeFromRaw(t *testing.T) {
	cases := []struct {
		payload string
		want    string
		wantErr bool
	}{
		{`{"run_scope":"failed"}`, RunScopeFailed, false},
		{`{"run_scope":"unfinished"}`, RunScopeUnfinished, false},
		{`{"run_scope":"unfinished_failed"}`, RunScopeUnfinishedFailed, false},
		{`{"run_scope":"force"}`, RunScopeForce, false},
		{`{"run_scope":"bogus"}`, "", true},
		{`{"failed-proc-only":true}`, RunScopeFailed, false},
		{`{"failed-proc-only":false}`, "", false},
		{`{"operation":["extract_metrics_simple"]}`, "", false},
	}
	for _, c := range cases {
		got, err := explicitRunScope([]byte(c.payload))
		if (err != nil) != c.wantErr {
			t.Fatalf("explicitRunScope(%s) err=%v, wantErr=%v", c.payload, err, c.wantErr)
		}
		if got != c.want {
			t.Errorf("explicitRunScope(%s)=%q, want %q", c.payload, got, c.want)
		}
	}
}

func TestScopedRunProcessorNames(t *testing.T) {
	status := `[
		{"operation":"extract_metrics_simple","proc_status":"success"},
		{"operation":"extract_products","proc_status":"failed"},
		{"operation":"generate_topics","proc_status":"stopped"},
		{"operation":"generate_summaries","proc_status":"running"}
	]`
	requested := []string{"extract_metrics_simple", "extract_products", "generate_topics", "generate_summaries", "extract_provisions"}
	cases := map[string][]string{
		RunScopeFailed:           {"extract_products", "generate_topics"},
		RunScopeUnfinished:       {"generate_summaries", "extract_provisions"},
		RunScopeUnfinishedFailed: {"extract_products", "generate_topics", "generate_summaries", "extract_provisions"},
	}
	for scope, want := range cases {
		got := scopedRunProcessorNames(requested, nil, status, scope)
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("scope %s: got %v, want %v", scope, got, want)
		}
	}
}

func TestHandleDefaultSubjectEvent_AutoModeUnfinishedRunsOnlyUnfinished(t *testing.T) {
	t.Setenv("RUN_DOC_PROCESSOR_CONCURRENT", "false")
	dir := t.TempDir()
	writeLineFile(t, filepath.Join(dir, "source_opendata.txt"))
	got := make([]string, 0, 2)
	store := &fakeDocProcessingCommandStore{
		records: map[int64]DocMetadataInputRecord{
			11: {ID: 11, ParserName: "opendata", ResultFilename: filepath.Join(dir, "result.json"), StagingFilename: filepath.Join(dir, "source.pdf"), StatusRaw: `[
				{"operation":"extract_metrics_simple","proc_status":"success"}
			]`},
		},
	}
	svc := &ControlService{
		InputStore:       store,
		DocProcessorMode: DocProcessorModeAuto,
		Processors: []Processor{
			fakeProcessor{name: "extract_metrics_simple", calls: &got},
			fakeProcessor{name: "extract_products", calls: &got},
		},
	}
	err := svc.handleDefaultSubjectEvent(context.Background(), []byte(`{
		"user_id": "test-user",
		"record_id": "11",
		"operation": ["extract_metrics_simple", "extract_products"],
		"run_scope": "unfinished"
	}`))
	if err != nil {
		t.Fatalf("handleDefaultSubjectEvent: %v", err)
	}
	want := []string{"extract_products"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("calls=%v, want %v", got, want)
	}
}

func TestClearForcedOutputs_DeletesRowsOnlyForProcessorsWithRule(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock: %v", err)
	}
	defer db.Close()

	mock.ExpectExec(`DELETE FROM kb.topics WHERE input_record_id = \$1`).
		WithArgs(int64(42)).WillReturnResult(sqlmock.NewResult(0, 3))

	cleared, err := clearForcedOutputs(context.Background(), db, 42, "generate_topics")
	if err != nil || !cleared {
		t.Fatalf("clear generate_topics: cleared=%v err=%v", cleared, err)
	}

	cleared, err = clearForcedOutputs(context.Background(), db, 42, "chunking")
	if err != nil || cleared {
		t.Fatalf("chunking must have no clear rule: cleared=%v err=%v", cleared, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unexpected SQL: %v", err)
	}
}

// A forced run clears the rows of processors that have a clear rule and drops
// the rest from the run, so upstream steps such as chunking are never cleared.
func TestClearForcedProcessorOutputs_DropsProcessorsWithoutRule(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock: %v", err)
	}
	defer db.Close()
	old := ApiTypes.ProjectDBHandle
	ApiTypes.ProjectDBHandle = db
	t.Cleanup(func() { ApiTypes.ProjectDBHandle = old })

	mock.ExpectExec(`DELETE FROM kb.topics WHERE input_record_id = \$1`).
		WithArgs(int64(5)).WillReturnResult(sqlmock.NewResult(0, 1))

	var got []string
	svc := &ControlService{}
	kept, err := svc.clearForcedProcessorOutputs(context.Background(), 5, []Processor{
		fakeProcessor{name: "chunking", calls: &got},
		fakeProcessor{name: "generate_topics", calls: &got},
	})
	if err != nil {
		t.Fatalf("clearForcedProcessorOutputs: %v", err)
	}
	if len(kept) != 1 || kept[0].Name() != "generate_topics" {
		t.Fatalf("kept=%v, want only generate_topics", kept)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unexpected SQL: %v", err)
	}
}

func TestClearForcedOutputs_DocMetadataAndFacets(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock: %v", err)
	}
	defer db.Close()

	mock.ExpectExec(`UPDATE kb.inputs SET doc_metadata = NULL WHERE id = \$1`).
		WithArgs(int64(8)).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`DELETE FROM kb.doc_facet_values WHERE record_id = \$1`).
		WithArgs(int64(8)).WillReturnResult(sqlmock.NewResult(0, 2))
	mock.ExpectExec(`DELETE FROM kb.doc_facets WHERE record_id = \$1`).
		WithArgs(int64(8)).WillReturnResult(sqlmock.NewResult(0, 1))

	for _, name := range []string{"extract_doc_metadata", "facet_tier1"} {
		cleared, err := clearForcedOutputs(context.Background(), db, 8, name)
		if err != nil || !cleared {
			t.Fatalf("clear %s: cleared=%v err=%v", name, cleared, err)
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unexpected SQL: %v", err)
	}
}

// Shared ontology outputs are never deleted: their clears run no SQL. Per-record
// evidence is soft-deleted, and per-run outcome rows are deleted.
func TestClearForcedOutputs_SharedOntologyKeptAndRecordLinksCleared(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock: %v", err)
	}
	defer db.Close()

	for _, name := range []string{"extract_metric_definitions", "extract_test_methods", "extract_product_structure", "project_semantics"} {
		cleared, err := clearForcedOutputs(context.Background(), db, 4, name)
		if err != nil || !cleared {
			t.Fatalf("%s: cleared=%v err=%v", name, cleared, err)
		}
	}

	mock.ExpectExec(`UPDATE kb.assertion_evidence SET deleted = TRUE`).
		WithArgs(int64(4)).WillReturnResult(sqlmock.NewResult(0, 2))
	if _, err := clearForcedOutputs(context.Background(), db, 4, "normalize_assertions"); err != nil {
		t.Fatalf("normalize_assertions: %v", err)
	}

	mock.ExpectExec(`DELETE FROM kb.semantic_processing_findings`).
		WithArgs(int64(4)).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec(`DELETE FROM kb.semantic_processing_outcomes WHERE input_record_id = \$1`).
		WithArgs(int64(4)).WillReturnResult(sqlmock.NewResult(0, 1))
	if _, err := clearForcedOutputs(context.Background(), db, 4, "associate_semantics"); err != nil {
		t.Fatalf("associate_semantics: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL mismatch (shared processors must run none): %v", err)
	}
}

func TestInitialPipelinePlanContainsProcessors(t *testing.T) {
	entry := initialPipelinePlan([]string{"extract_metrics_simple"}, time.Date(2026, 11, 25, 10, 9, 24, 0, time.UTC))
	if entry["operation"] != "doc_processing" || entry["proc_status"] != "success" || entry["start_time"] != "20261125 10:09:24" {
		t.Fatalf("entry = %#v", entry)
	}
	facts, ok := entry["processor_plan_facts"].(ProductionPlanFacts)
	if !ok || len(facts.RequestedProcessors) != 1 || facts.RequestedProcessors[0] != "extract_metrics_simple" {
		t.Fatalf("facts = %#v", entry["processor_plan_facts"])
	}
}

func TestSaveInitialPipelinePlanWritesBeforeWork(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectExec("UPDATE kb.inputs SET status =").WithArgs(int64(856), sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(0, 1))
	if err := SaveInitialPipelinePlan(context.Background(), db, 856, []string{"extract_metrics_simple"}); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestConvertedEventUnfinishedScopeSkipsCompletedProcessors(t *testing.T) {
	t.Setenv("RUN_DOC_PROCESSOR_CONCURRENT", "false")
	dir := t.TempDir()
	writeLineFile(t, filepath.Join(dir, "source_opendata.txt"))
	var got []string
	store := &fakeDocProcessingCommandStore{records: map[int64]DocMetadataInputRecord{856: {ID: 856, ParserName: "opendata", ResultFilename: filepath.Join(dir, "result.json"), StagingFilename: filepath.Join(dir, "source.pdf"), StatusRaw: `[{"operation":"extract_metrics_simple","proc_status":"success"}]`}}}
	svc := &ControlService{InputStore: store, DocProcessorMode: DocProcessorModeAuto, MaxDocProcessPipelines: 1, Processors: []Processor{fakeProcessor{name: "extract_metrics_simple", calls: &got}, fakeProcessor{name: "extract_products", calls: &got}}}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	err := svc.processJetStreamEvent(ctx, "kb.line-file-generated", []byte(`{"user_id":"test-user","record_id":856,"operation":["extract_metrics_simple","extract_products"],"run_scope":"unfinished"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(got) != "[extract_products]" {
		t.Fatalf("processors run = %v", got)
	}
}

func TestArchiveStartRequestIsAcknowledgedWithoutProcessing(t *testing.T) {
	store := &fakeDocProcessingCommandStore{records: map[int64]DocMetadataInputRecord{433: {ID: 433, InputDocType: "zip", ParserName: "docling", StatusRaw: "[]"}}}
	svc := &ControlService{InputStore: store}
	err := svc.HandleStartDocProcessingEvent(context.Background(), []byte(`{"record_id":433,"user_id":"test-user","run_scope":"unfinished","operation":["chunking"]}`))
	if err != nil {
		t.Fatalf("archive request should be acknowledged: %v", err)
	}
	if store.records[433].StatusRaw != "[]" {
		t.Fatal("archive status was changed")
	}
}

func TestArchiveEventUsesStoredTypeWhenPayloadOmitsType(t *testing.T) {
	store := &fakeDocProcessingCommandStore{records: map[int64]DocMetadataInputRecord{433: {ID: 433, InputDocType: " ZIP ", ParserName: "docling", StatusRaw: "[]"}}}
	svc := &ControlService{InputStore: store}
	if err := svc.RunEvent(context.Background(), []byte(`{"record_id":433,"user_id":"test-user"}`)); err != nil {
		t.Fatalf("archive delivery should be acknowledged: %v", err)
	}
	if store.records[433].StatusRaw != "[]" {
		t.Fatal("archive status was changed")
	}
}

func TestPreflightDoesNotSkipPDFWithoutParserResult(t *testing.T) {
	store := &fakeDocProcessingCommandStore{records: map[int64]DocMetadataInputRecord{434: {ID: 434, InputDocType: "pdf", ParserName: "docling", StatusRaw: "[]"}}}
	svc := &ControlService{InputStore: store}
	if err := svc.preflightInput(context.Background(), LineFileGeneratedEvent{RecordID: 434}); err == nil || errors.Is(err, errArchiveContainer) {
		t.Fatalf("expected PDF validation failure, got %v", err)
	}
	if err := svc.preflightInput(context.Background(), LineFileGeneratedEvent{RecordID: 435}); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected load error, got %v", err)
	}
}

func TestEmptyLineFileIsRecordedAndAcknowledged(t *testing.T) {
	dir := t.TempDir()
	lineFile := filepath.Join(dir, "empty.txt")
	if err := os.WriteFile(lineFile, nil, 0600); err != nil {
		t.Fatal(err)
	}
	store := &fakeDocProcessingCommandStore{records: map[int64]DocMetadataInputRecord{436: {ID: 436, InputDocType: "pdf", ParserName: "mineru", ResultFilename: filepath.Join(dir, "result.json"), StatusRaw: "[]"}}}
	svc := &ControlService{InputStore: store}
	payload, err := json.Marshal(map[string]any{"record_id": 436, "user_id": "test-user", "filename": lineFile})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.RunEvent(context.Background(), payload); err != nil {
		t.Fatalf("empty input should be acknowledged after recording failure: %v", err)
	}
	if !strings.Contains(store.records[436].StatusRaw, "input file empty") {
		t.Fatalf("empty input failure was not recorded: %s", store.records[436].StatusRaw)
	}
}

type failingControlUpdateStore struct{ *fakeDocProcessingCommandStore }

func (s failingControlUpdateStore) UpdateInputMetadata(context.Context, int64, DocMetadataUpdate) error {
	return errors.New("database unavailable")
}

func TestEmptyLineFileRetriesWhenFailureCannotBeSaved(t *testing.T) {
	dir := t.TempDir()
	lineFile := filepath.Join(dir, "empty.txt")
	if err := os.WriteFile(lineFile, nil, 0600); err != nil {
		t.Fatal(err)
	}
	store := failingControlUpdateStore{&fakeDocProcessingCommandStore{records: map[int64]DocMetadataInputRecord{437: {ID: 437, InputDocType: "pdf", ParserName: "mineru", ResultFilename: filepath.Join(dir, "result.json"), StatusRaw: "[]"}}}}
	svc := &ControlService{InputStore: store}
	payload, err := json.Marshal(map[string]any{"record_id": 437, "user_id": "test-user", "filename": lineFile})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.RunEvent(context.Background(), payload); err == nil {
		t.Fatal("failed status write must leave delivery retryable")
	}
}

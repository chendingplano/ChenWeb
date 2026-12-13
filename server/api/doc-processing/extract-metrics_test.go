package docprocessing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/chendingplano/deepdoc/server/api/ontology/names"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	llmclients "github.com/chendingplano/shared/go/api/llm"
	"github.com/chendingplano/shared/go/api/loggerutil"
)

type fakeMetricsStore struct {
	exists            bool
	existsErr         error
	saveErr           error
	deleteErr         error
	deleteCalled      int
	saveCalled        int
	lastSave          SaveMetricsRequest
	metricsExistCalls int
	existingMetrics   []map[string]any
	getExistingErr    error
	dropped           []droppedMetricRow
}

func (f *fakeMetricsStore) SaveDroppedMetrics(_ context.Context, recordID int64, _ string, rows []droppedMetricRow) error {
	for i := range rows {
		rows[i].DropID = fmt.Sprintf("%d_drp_%d", recordID, len(f.dropped)+1)
		f.dropped = append(f.dropped, rows[i])
	}
	return nil
}

func (f *fakeMetricsStore) MetricsExist(_ context.Context, _ int64) (bool, error) {
	f.metricsExistCalls++
	if f.existsErr != nil {
		return false, f.existsErr
	}
	return f.exists, nil
}

func (f *fakeMetricsStore) DeleteMetricsByInputRecordID(_ context.Context, _ int64) (int64, error) {
	f.deleteCalled++
	if f.deleteErr != nil {
		return 0, f.deleteErr
	}
	return 0, nil
}

func (f *fakeMetricsStore) SaveMetrics(_ context.Context, req SaveMetricsRequest) (int64, error) {
	f.saveCalled++
	f.lastSave = req
	if f.saveErr != nil {
		return 0, f.saveErr
	}
	return int64(len(req.Metrics)), nil
}

func (f *fakeMetricsStore) GetMetricsByInputRecordID(_ context.Context, _ int64) ([]map[string]any, error) {
	if f.getExistingErr != nil {
		return nil, f.getExistingErr
	}
	return f.existingMetrics, nil
}

type fakeArtifactObjectsStore struct {
	called       int
	recordID     int64
	artifactType string
	objects      []ArtifactObject
	err          error
}

func (f *fakeArtifactObjectsStore) ReplaceObjectsForRecord(_ context.Context, recordID int64, artifactType string, objects []ArtifactObject) error {
	f.called++
	f.recordID = recordID
	f.artifactType = artifactType
	f.objects = append([]ArtifactObject(nil), objects...)
	return f.err
}

// TestMetricsProcessor_ExtractsFromChunksArtifact verifies that HandleEvent loads
// chunks from the persisted .chunks file and passes their lines, overlap included, to the LLM.
func TestMetricsProcessor_ExtractsFromChunksArtifact(t *testing.T) {
	tmp := t.TempDir()
	stagingFilename := filepath.Join(tmp, "ocr_rslt_2005.pdf")
	resultFilename := filepath.Join(tmp, "ocr_rslt_2005.json")

	writeTestArtifacts(t, tmp, 2005, stagingFilename, "opendata",
		strings.Join([]string{
			"1\t1\theading\tTestFont\t12\t[0,0,1,1]\tIntro",
			"2\t1\tparagraph\tTestFont\t12\t[0,0,1,1]\tLatency must be <= 200ms",
		}, "\n"),
		"overlap: [1]\nlines: [2]\n",
	)
	inputStore := &fakeDocMetadataStore{rec: DocMetadataInputRecord{
		ID:              2005,
		ParserName:      "opendata",
		ResultFilename:  resultFilename,
		StagingFilename: stagingFilename,
		StatusRaw:       "[]",
	}}
	metricsStore := &fakeMetricsStore{}
	objectStore := &fakeArtifactObjectsStore{}
	extractor := &fakeJSONExtractor{outs: []map[string]any{{
		"lang": "en",
		"m": []any{
			map[string]any{"n": "Latency", "s": "service latency", "v": "200", "u": "ms", "r": "upper_bound",
				"k": "requirement", "l": []any{"2"}},
		},
	}}}

	p := NewMetricsProcessor(inputStore, metricsStore, extractor, nil)
	p.ChunkDir = tmp
	p.setSimplePrompt("extract metrics", "prompt-extract-metric-simple-v2.md", "", nil)
	p.setSimpleModel("gpt-test", "", structureModelConfig{ModelName: "gpt-test"}, nil)
	p.ObjectStore = objectStore
	p.ObjectReconciler = ObjectReconciler{Store: &memoryObjectNodeStore{}}

	if err := p.HandleEvent(context.Background(), []byte(`{"record_id":"2005","force":true}`)); err != nil {
		t.Fatalf("HandleEvent: %v", err)
	}
	if metricsStore.saveCalled != 1 {
		t.Fatalf("saveCalled=%d, want 1", metricsStore.saveCalled)
	}
	if extractor.structuredCalledCount != 1 {
		t.Fatalf("structuredCalledCount=%d, want 1 (one call for the chunk)", extractor.structuredCalledCount)
	}
	if extractor.calledCount != 0 {
		t.Fatalf("calledCount=%d, want 0", extractor.calledCount)
	}
	if objectStore.called != 1 {
		t.Fatalf("object store called=%d, want 1", objectStore.called)
	}
	if objectStore.recordID != 2005 || objectStore.artifactType != searchArtifactMetric {
		t.Fatalf("unexpected object store target: record=%d type=%q", objectStore.recordID, objectStore.artifactType)
	}
	if !strings.Contains(extractor.inputTexts[0], "Intro") {
		t.Fatalf("overlap line content missing from LLM input; input=%q", extractor.inputTexts[0])
	}
	if !strings.Contains(extractor.inputTexts[0], "Latency must be") {
		t.Fatalf("normal line content missing from LLM input; input=%q", extractor.inputTexts[0])
	}

	var statusArr []map[string]any
	if err := json.Unmarshal([]byte(inputStore.updateReq.StatusRaw), &statusArr); err != nil {
		t.Fatalf("status json: %v", err)
	}
	if len(statusArr) == 0 {
		t.Fatalf("expected status entries")
	}
	last := statusArr[len(statusArr)-1]
	if strings.TrimSpace(asString(last["operation"])) != "extract_metrics_simple" {
		t.Fatalf("operation=%v", last["operation"])
	}
	if strings.TrimSpace(asString(last["proc_status"])) != "success" {
		t.Fatalf("proc_status=%v", last["proc_status"])
	}
	if strings.TrimSpace(asString(last["record_id"])) != "2005" {
		t.Fatalf("record_id=%v", last["record_id"])
	}
	if strings.TrimSpace(asString(last["file_type"])) != "pdf" {
		t.Fatalf("file_type=%v", last["file_type"])
	}
	if strings.TrimSpace(asString(last["input_filename"])) != resultFilename {
		t.Fatalf("input_filename=%v, want %v", last["input_filename"], resultFilename)
	}
	if _, ok := last["ms_used"]; !ok {
		t.Fatalf("ms_used missing from status entry")
	}
}

// TestMetricsProcessor_HandleEventHarvestsDefinitionCandidates verifies the
// sequential fallback path (RUN_DOC_PROCESSOR_CONCURRENT=false) converts
// metrics carrying a definition into kb.ontology_candidates exactly like the
// chunk-batch path does. Regression for the mode-dependent harvest gap.
func TestMetricsProcessor_HandleEventHarvestsDefinitionCandidates(t *testing.T) {
	tmp := t.TempDir()
	recordID := int64(2006)

	writeTestArtifacts(t, tmp, recordID, filepath.Join(tmp, "ocr_rslt_2006.pdf"), "opendata",
		strings.Join([]string{
			"1\t1\theading\tTestFont\t12\t[0,0,1,1]\tIntro",
			"2\t1\tparagraph\tTestFont\t12\t[0,0,1,1]\tAir flow rate is the volume of air delivered per unit time.",
		}, "\n"),
		"lines: [1, 2]\n",
	)
	inputStore := &fakeDocMetadataStore{rec: DocMetadataInputRecord{
		ID:              recordID,
		ParserName:      "opendata",
		ResultFilename:  filepath.Join(tmp, "ocr_rslt_2006.json"),
		StagingFilename: filepath.Join(tmp, "ocr_rslt_2006.pdf"),
		StatusRaw:       "[]",
	}}
	metricsStore := &fakeMetricsStore{}
	sink := &recordingOntologyCandidateSink{}
	extractor := &fakeJSONExtractor{outs: []map[string]any{{
		"lang": "en",
		"m": []any{
			map[string]any{"n": "Air flow rate", "s": "air flow", "v": "500", "r": "exact", "k": "requirement",
				"l": []any{"2"}, "d": "The volume of air delivered per unit time."},
		},
	}}}

	p := NewMetricsProcessor(inputStore, metricsStore, extractor, nil)
	p.ChunkDir = tmp
	p.setSimplePrompt("extract metrics", "prompt-extract-metric-simple-v2.md", "", nil)
	p.setSimpleModel("gpt-test", "", structureModelConfig{ModelName: "gpt-test"}, nil)
	p.CandidateSink = sink

	if err := p.HandleEvent(context.Background(), []byte(fmt.Sprintf(`{"record_id":"%d","force":true}`, recordID))); err != nil {
		t.Fatalf("HandleEvent: %v", err)
	}
	if metricsStore.saveCalled != 1 {
		t.Fatalf("saveCalled=%d, want 1", metricsStore.saveCalled)
	}
	if len(sink.got) != 1 {
		t.Fatalf("harvested %d candidates, want 1 (sequential HandleEvent must harvest metric definitions)", len(sink.got))
	}
	if sink.got[0].CandidateKind != "term" || sink.got[0].SourceRef != fmt.Sprintf("input_record:%d", recordID) {
		t.Fatalf("candidate = %#v", sink.got[0])
	}
	var payload map[string]any
	if err := json.Unmarshal(sink.got[0].ProposedPayload, &payload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if payload["term_id"] != "measurement:air_flow_rate" || payload["definition"] != "The volume of air delivered per unit time." {
		t.Fatalf("payload = %#v", payload)
	}
}

// TestMetricsProcessor_ExtractsFromLineFileViaChunksArtifact verifies that HandleEvent
// reads the line file and .chunks artifact, then passes the resolved lines to the LLM.
func TestMetricsProcessor_ExtractsFromLineFileViaChunksArtifact(t *testing.T) {
	tmp := t.TempDir()
	recordID := int64(3001)

	writeTestArtifacts(t, tmp, recordID, filepath.Join(tmp, "ocr_rslt_3001.pdf"), "opendata",
		strings.Join([]string{
			"1\t1\theading\tTestFont\t12\t[0,0,1,1]\tIntro",
			"2\t1\tparagraph\tTestFont\t12\t[0,0,1,1]\tLatency must be <= 200ms",
		}, "\n"),
		"lines: [1, 2]\n",
	)

	inputStore := &fakeDocMetadataStore{rec: DocMetadataInputRecord{
		ID:              recordID,
		ParserName:      "opendata",
		ResultFilename:  filepath.Join(tmp, "ocr_rslt_3001.json"),
		StagingFilename: filepath.Join(tmp, "ocr_rslt_3001.pdf"),
		StatusRaw:       "[]",
	}}
	metricsStore := &fakeMetricsStore{}
	extractor := &fakeJSONExtractor{outs: []map[string]any{{
		"lang": "en",
		"m": []any{
			map[string]any{"n": "Latency", "s": "service latency", "v": "200", "u": "ms", "r": "upper_bound",
				"k": "requirement", "l": []any{"2"}},
		},
	}}}

	p := NewMetricsProcessor(inputStore, metricsStore, extractor, nil)
	p.ChunkDir = tmp
	p.setSimplePrompt("extract metrics", "prompt-extract-metric-simple-v2.md", "", nil)
	p.setSimpleModel("gpt-test", "", structureModelConfig{ModelName: "gpt-test"}, nil)

	if err := p.HandleEvent(context.Background(), []byte(`{"record_id":"3001","force":true}`)); err != nil {
		t.Fatalf("HandleEvent: %v", err)
	}
	if metricsStore.saveCalled != 1 {
		t.Fatalf("saveCalled=%d, want 1", metricsStore.saveCalled)
	}
	if extractor.structuredCalledCount != 1 {
		t.Fatalf("structuredCalledCount=%d, want 1 (one call for the chunk)", extractor.structuredCalledCount)
	}
	if extractor.calledCount != 0 {
		t.Fatalf("calledCount=%d, want 0", extractor.calledCount)
	}
	if !strings.Contains(extractor.inputTexts[0], "Intro") {
		t.Fatalf("line 1 content missing from LLM input; input=%q", extractor.inputTexts[0])
	}
	if !strings.Contains(extractor.inputTexts[0], "Latency must be") {
		t.Fatalf("line 2 content missing from LLM input; input=%q", extractor.inputTexts[0])
	}
}

func TestFinalizeChunkBatch_SkipModeIsNoOp(t *testing.T) {
	metricsStore := &fakeMetricsStore{}
	p := NewMetricsProcessor(&fakeDocMetadataStore{}, metricsStore, &fakeJSONExtractor{}, nil)
	p.batchSkip = true
	if err := p.FinalizeChunkBatch(context.Background()); err != nil {
		t.Fatalf("FinalizeChunkBatch: %v", err)
	}
	if metricsStore.saveCalled != 0 || metricsStore.deleteCalled != 0 {
		t.Fatalf("expected zero store calls in skip mode, got save=%d delete=%d",
			metricsStore.saveCalled, metricsStore.deleteCalled)
	}
}

func TestFinalizeChunkBatch_WipeModeDeletesThenSaves(t *testing.T) {
	metricsStore := &fakeMetricsStore{existingMetrics: []map[string]any{{
		"metric_id": "173_mtc_1", "metric_subject": "gateway",
	}}}
	objectStore := &fakeArtifactObjectsStore{}
	extractor := &fakeJSONExtractor{outs: []map[string]any{
		{"metrics": []any{map[string]any{"metric_name": "Latency", "source_line_spans": []any{float64(2)}}}, "uncertain_metrics": []any{}},
	}}
	p := NewMetricsProcessor(&fakeDocMetadataStore{rec: DocMetadataInputRecord{ID: 173}}, metricsStore, extractor, nil)
	p.batchRecordID = 173
	p.ObjectStore = objectStore
	p.batchChunks = metricsBlocksToChunks([]Block{makeMetricsBlock(0, 2)})
	setTestBatchRows(p, extractor.outs[0]["metrics"].([]any))
	if err := p.FinalizeChunkBatch(context.Background()); err != nil {
		t.Fatalf("FinalizeChunkBatch: %v", err)
	}
	if metricsStore.deleteCalled != 1 {
		t.Fatalf("deleteCalled=%d, want 1 (wipe mode)", metricsStore.deleteCalled)
	}
	if metricsStore.saveCalled != 1 {
		t.Fatalf("saveCalled=%d, want 1", metricsStore.saveCalled)
	}
	if objectStore.called != 1 || objectStore.artifactType != searchArtifactMetric || len(objectStore.objects) != 1 {
		t.Fatalf("batch write must rebuild metric object links, got %+v", objectStore)
	}
}

func TestFinalizeChunkBatch_WipeModeDeletesWhenExtractionFindsNoCandidates(t *testing.T) {
	metricsStore := &fakeMetricsStore{}
	p := NewMetricsProcessor(&fakeDocMetadataStore{}, metricsStore, &fakeJSONExtractor{}, nil)
	p.batchRecordID = 173

	if err := p.FinalizeChunkBatch(context.Background()); err != nil {
		t.Fatalf("FinalizeChunkBatch: %v", err)
	}
	if metricsStore.deleteCalled != 1 {
		t.Fatalf("deleteCalled=%d, want 1 even with no metrics", metricsStore.deleteCalled)
	}
	if metricsStore.saveCalled != 0 {
		t.Fatalf("saveCalled=%d, want 0 when extraction finds no candidates", metricsStore.saveCalled)
	}
}

// writeTestArtifacts creates the canonical line file and the .chunks artifact file
// under chunkDir so HandleEvent can load them without a live pipeline context.
// stagingFilename is the full path used as rec.StagingFilename (e.g. "{tmp}/foo.pdf").
// lineFileContent uses 7-field TSV: lineNo\tpageNo\tlineType\tfont\tsize\tcoord\tcontent
// chunksContent uses the .chunks format: "overlap: [...]\nlines: [...]"
func writeTestArtifacts(t *testing.T, chunkDir string, recordID int64, stagingFilename, parserName, lineFileContent, chunksContent string) {
	t.Helper()
	root := strings.TrimSuffix(filepath.Base(stagingFilename), filepath.Ext(stagingFilename))
	lineFilePath := filepath.Join(chunkDir, root+"_"+parserName+".txt")
	if err := os.WriteFile(lineFilePath, []byte(lineFileContent), 0o644); err != nil {
		t.Fatalf("write line file: %v", err)
	}
	artifactDir := filepath.Join(chunkDir, fmt.Sprintf("%d", recordID/1000), fmt.Sprintf("%d", recordID))
	if err := os.MkdirAll(artifactDir, 0o755); err != nil {
		t.Fatalf("mkdir artifact dir: %v", err)
	}
	chunksPath := filepath.Join(artifactDir, root+"_"+parserName+".chunks")
	if err := os.WriteFile(chunksPath, []byte(chunksContent), 0o644); err != nil {
		t.Fatalf("write chunks file: %v", err)
	}
}

// func osMkdirAll(path string) error {
// 	return os.MkdirAll(path, 0o755)
// }

// ── concurrency test helpers ──────────────────────────────────────────────────

// metricsBlockingExtractor implements LLMJSONExtractor.
// All calls block on gate; it tracks the maximum simultaneous in-flight count.
type metricsBlockingExtractor struct {
	mu          sync.Mutex
	inFlight    int
	MaxInFlight int
	ready       chan struct{}
	readyOnce   sync.Once
	readyAt     int // close ready when inFlight reaches this value
	gate        chan struct{}
	out         map[string]any
	err         error
}

func (e *metricsBlockingExtractor) ExtractJSON(ctx context.Context, _ llmclients.JSONExtractionInput) (map[string]any, error) {
	e.mu.Lock()
	e.inFlight++
	if e.inFlight > e.MaxInFlight {
		e.MaxInFlight = e.inFlight
	}
	if e.inFlight >= e.readyAt {
		e.readyOnce.Do(func() { close(e.ready) })
	}
	e.mu.Unlock()

	defer func() {
		e.mu.Lock()
		e.inFlight--
		e.mu.Unlock()
	}()

	select {
	case <-e.gate:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if e.err != nil {
		return nil, e.err
	}
	return e.out, nil
}

// metricsBiPhaseExtractor handles pass1 (non-blocking) and pass2 (blocking).
// The first totalPass1 calls return pass1Out immediately; subsequent calls block.
type metricsBiPhaseExtractor struct {
	mu          sync.Mutex
	calls       int
	totalPass1  int
	pass1Out    map[string]any
	inFlight    int
	MaxInFlight int
	ready       chan struct{}
	readyOnce   sync.Once
	readyAt     int
	gate        chan struct{}
	pass2Out    map[string]any
}

func (e *metricsBiPhaseExtractor) ExtractJSON(ctx context.Context, _ llmclients.JSONExtractionInput) (map[string]any, error) {
	e.mu.Lock()
	n := e.calls
	e.calls++
	if n < e.totalPass1 {
		out := e.pass1Out
		e.mu.Unlock()
		return out, nil
	}
	e.inFlight++
	if e.inFlight > e.MaxInFlight {
		e.MaxInFlight = e.inFlight
	}
	if e.inFlight >= e.readyAt {
		e.readyOnce.Do(func() { close(e.ready) })
	}
	e.mu.Unlock()

	defer func() {
		e.mu.Lock()
		e.inFlight--
		e.mu.Unlock()
	}()

	select {
	case <-e.gate:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return e.pass2Out, nil
}

// metricsSeqErrExtractor returns preset outputs then errors for selected calls.
type metricsSeqErrExtractor struct {
	mu   sync.Mutex
	outs []map[string]any
	errs []error
}

func (e *metricsSeqErrExtractor) ExtractJSON(_ context.Context, _ llmclients.JSONExtractionInput) (map[string]any, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out map[string]any
	var err error
	if len(e.outs) > 0 {
		out = e.outs[0]
		e.outs = e.outs[1:]
	}
	if len(e.errs) > 0 {
		err = e.errs[0]
		e.errs = e.errs[1:]
	}
	return out, err
}

func makeTestMetricsProcessor(ext LLMJSONExtractor, maxTasks int) *MetricsProcessor {
	return &MetricsProcessor{
		Logger:     loggerutil.CreateDefaultLogger("TEST_METRICS"),
		ProcLogger: DocProcLogger{DB: nil},
		Now:        time.Now,
		Extractor:  ext,
		PromptText: "metrics prompt",
		PromptRef:  "test-metrics-prompt",
		ModelName:  "test-metrics-model",
		MaxTasks:   maxTasks,
	}
}

// makeMetricsBlock creates a Block with one normal line at the given line number.
func makeMetricsBlock(idx, lineNum int) Block {
	return Block{
		Index: idx,
		Lines: []BlockLine{
			{Flag: "n", LineNumber: lineNum, Content: fmt.Sprintf("metric text %d", lineNum)},
		},
	}
}

func metricsBlocksToChunks(blocks []Block) []Chunk {
	chunks := make([]Chunk, len(blocks))
	for i, b := range blocks {
		lines := make([]MarkedLine, len(b.Lines))
		for j, bl := range b.Lines {
			lines[j] = MarkedLine{
				Mark: bl.Flag,
				Line: Line{LineNo: bl.LineNumber, PageNo: bl.PageNumber, LineType: bl.LineType, Content: bl.Content},
			}
		}
		chunks[i] = Chunk{SeqNo: b.Index, Lines: lines}
	}
	return chunks
}

// pass1NoCandidates is the extractor output for a Pass 1 chunk with no candidates.
var pass1NoCandidates = map[string]any{
	"language":   "en",
	"candidates": []any{},
}

// pass1WithCandidate returns a Pass 1 output containing one candidate referencing lineNum.
func pass1WithCandidate(lineNum int) map[string]any {
	return map[string]any{
		"language": "en",
		"candidates": []any{
			map[string]any{
				"metric_name_hint":  "Metric",
				"subject_hint":      "system",
				"evidence_quote":    fmt.Sprintf("metric text %d", lineNum),
				"source_line_spans": []any{float64(lineNum)},
				"unit_hint":         "",
				"value_hint":        "",
				"confidence":        0.9,
			},
		},
	}
}

// pass2EnrichOut is a minimal Pass 2 enrichment output.
var pass2EnrichOut = map[string]any{
	"language": "en",
	"metrics": []any{
		map[string]any{
			"metric_name":       "Metric",
			"metric_value":      "1",
			"source_line_spans": []any{float64(1)},
		},
	},
	"uncertain_metrics": []any{},
}

func TestNormalizeMetricListPreservesMetricCategoriesAndCategoryPaths(t *testing.T) {
	categoryPaths := []any{
		map[string]any{
			"category_path": []any{
				map[string]any{"name": "Public Health", "keywords": []any{"health"}, "confidence": 0.9},
				map[string]any{"name": "Vaccination", "keywords": []any{"vaccine"}, "confidence": 0.8},
			},
			"path_keywords":   []any{"vaccination"},
			"path_confidence": 0.8,
		},
	}
	got := normalizeMetricList([]any{
		map[string]any{
			"metric_name":       "Coverage",
			"source_line_spans": []any{"22-45"},
			"metric_categories": " Public Health, Vaccination ",
			"category_paths":    categoryPaths,
		},
	})
	if len(got) != 1 {
		t.Fatalf("normalizeMetricList len=%d", len(got))
	}
	if !reflect.DeepEqual(got[0]["metric_categories"], []string{"public_health", "vaccination"}) {
		t.Fatalf("metric_categories=%#v", got[0]["metric_categories"])
	}
	if !reflect.DeepEqual(got[0]["source_line_spans"], []string{"22:45"}) {
		t.Fatalf("source_line_spans=%#v", got[0]["source_line_spans"])
	}
	if got[0]["category_paths"] == nil {
		t.Fatal("category_paths should be preserved")
	}
}

func TestNormalizeMetricListPreservesObjects(t *testing.T) {
	got := normalizeMetricList([]any{
		map[string]any{
			"metric_name":       "maximum pressure",
			"subject":           "tank",
			"source_line_spans": []any{"10"},
			"objects": []any{map[string]any{
				"object_name":       "液化气储罐",
				"object_name_en":    "LPG storage tank",
				"object_role":       "measured_object",
				"source_line_spans": []any{"10"},
			}},
		},
	})
	if len(got) != 1 {
		t.Fatalf("normalizeMetricList len=%d", len(got))
	}
	objects := objectItemsFromValue(got[0]["objects"])
	if len(objects) != 1 {
		t.Fatalf("objects=%#v, want one object", got[0]["objects"])
	}
	if objects[0]["object_name"] != "液化气储罐" || objects[0]["object_name_en"] != "LPG storage tank" {
		t.Fatalf("unexpected objects: %#v", objects)
	}
}

func TestDedupeFinalMetricRowsMergesMetricCategoriesEn(t *testing.T) {
	got := dedupeFinalMetricRows([]map[string]any{
		{
			"metric_name":          "Latency",
			"subject":              "API",
			"unit":                 "ms",
			"metric_value":         "200",
			"source_line_spans":    []any{"10"},
			"metric_categories":    []any{"performance"},
			"metric_categories_en": []any{"Performance"},
			"confidence":           0.7,
		},
		{
			"metric_name":          "Latency",
			"subject":              "API",
			"unit":                 "ms",
			"metric_value":         "200",
			"source_line_spans":    []any{"10"},
			"metric_categories":    []any{"quality"},
			"metric_categories_en": []any{"Quality"},
			"confidence":           0.9,
		},
	})
	if len(got) != 1 {
		t.Fatalf("deduped rows=%d, want 1", len(got))
	}
	if !reflect.DeepEqual(got[0]["metric_categories"], []string{"performance", "quality"}) {
		t.Fatalf("metric_categories=%#v", got[0]["metric_categories"])
	}
	if !reflect.DeepEqual(got[0]["metric_categories_en"], []string{"performance", "quality"}) {
		t.Fatalf("metric_categories_en=%#v", got[0]["metric_categories_en"])
	}
	if gotConfidence := toFloat(got[0]["confidence"]); gotConfidence != 0.9 {
		t.Fatalf("confidence=%v, want 0.9", gotConfidence)
	}
}

func TestDedupeFinalMetricRowsKeepsCandidateID(t *testing.T) {
	got := dedupeFinalMetricRows([]map[string]any{
		{
			"candidate_id":      "10_1",
			"metric_name":       "Latency",
			"subject":           "API",
			"unit":              "ms",
			"metric_value":      "200",
			"source_line_spans": []any{"10"},
			"confidence":        0.7,
		},
		{
			"candidate_id":      "10_2",
			"metric_name":       "Latency",
			"subject":           "API",
			"unit":              "ms",
			"metric_value":      "200",
			"source_line_spans": []any{"10"},
			"confidence":        0.9,
		},
	})
	if len(got) != 1 {
		t.Fatalf("deduped rows=%d, want 1", len(got))
	}
	if gotID := asString(got[0]["candidate_id"]); gotID != "10_1" {
		t.Fatalf("candidate_id=%q, want first candidate preserved", gotID)
	}
}

func TestMetricsSQLStoreSaveMetricsPersistsMetricCategoriesEn(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New failed: %v", err)
	}
	defer db.Close()

	mock.ExpectExec("CREATE SCHEMA IF NOT EXISTS kb;").
		WillReturnResult(sqlmock.NewResult(0, 0))

	store := MetricsSQLStore{DB: db}
	mock.ExpectQuery(`SELECT\s+COALESCE\(NULLIF\(BTRIM\(doc_metadata->>'title'\), ''\), NULLIF\(BTRIM\(title\), ''\), ''\),\s+COALESCE\(NULLIF\(BTRIM\(doc_metadata->>'doc_no'\), ''\), NULLIF\(BTRIM\(doc_no\), ''\), ''\)\s+FROM kb\.inputs\s+WHERE id = \$1`).
		WithArgs(int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"title", "doc_no"}).AddRow("Dynamic BP Spec", "T/JXAS 010—2021"))
	mock.ExpectExec("INSERT INTO kb.metrics").
		WithArgs(
			nil,
			int64(42),
			"42_1",
			"Latency",
			"Latency",
			`["10"]`,
			"API",
			"API",
			"Maximum latency",
			"Maximum latency",
			"SLA",
			"SLA",
			`["latency"]`,
			`["latency"]`,
			"relation-model",
			"prompt-enrich-metrics-v1.md",
			"sentence",
			"ms",
			"ms",
			"200",
			"number",
			"maximum",
			"performance",
			"performance",
			"",
			"<=200",
			"daily",
			0.91,
			true,
			"SLA",
			`["named_metric"]`,
			`["performance"]`,
			`["performance_en"]`,
			"null",
			"null",
			sqlmock.AnyArg(),
			sqlmock.AnyArg(),
			sqlmock.AnyArg(),
			sqlmock.AnyArg(),
			nil,
			nil, // source_table_rows: no table row references
			"在 1 m 距离处",
			"at a distance of 1 m",
			nil, // value_min: not a range
			nil, // value_max
			`{"uses":[{"role":"apparatus","name":"声级计"}]}`,
			nil, // provision_id: not linked
			nil, // value_structure: scalar
		).
		WillReturnResult(sqlmock.NewResult(1, 1))

	inserted, err := store.SaveMetrics(context.Background(), SaveMetricsRequest{
		InputRecordID: int64(42),
		Language:      "zh",
		ModelName:     "relation-model",
		PromptName:    "prompt-enrich-metrics-v1.md",
		Metrics: []map[string]any{
			{
				"metric_id":             "42_1",
				"metric_name":           "Latency",
				"metric_name_en":        "Latency",
				"source_line_spans":     []string{"10"},
				"subject":               "API",
				"subject_en":            "API",
				"desc":                  "Maximum latency",
				"desc_en":               "Maximum latency",
				"context":               "SLA",
				"context_en":            "SLA",
				"keywords":              []string{"latency"},
				"keywords_en":           []string{"latency"},
				"location_type":         "sentence",
				"unit":                  "ms",
				"unit_en":               "ms",
				"metric_value":          "200",
				"value_data_type":       "number",
				"value_range_type":      "maximum",
				"value_class":           "performance",
				"value_class_en":        "performance",
				"threshold_or_target":   "<=200",
				"measurement_frequency": "daily",
				"confidence":            0.91,
				"is_explicit_metric":    true,
				"table_name_or_section": "SLA",
				"reasoning_tags":        []string{"named_metric"},
				"metric_categories":     []string{"performance"},
				"metric_categories_en":  []string{"performance_en"},
				"condition":             "在 1 m 距离处",
				"condition_en":          "at a distance of 1 m",
				"frame":                 &metricFrame{Uses: []metricFrameResource{{Role: "apparatus", Name: "声级计"}}},
			},
		},
	})
	if err != nil {
		t.Fatalf("SaveMetrics returned error: %v", err)
	}
	if inserted != 1 {
		t.Fatalf("inserted=%d, want 1", inserted)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sql expectations: %v", err)
	}
}

func TestMetricsSQLStore_GetMetricsByInputRecordID(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock: %v", err)
	}
	defer db.Close()

	store := MetricsSQLStore{DB: db}
	mock.ExpectExec(`CREATE SCHEMA IF NOT EXISTS kb`).WillReturnResult(sqlmock.NewResult(0, 0))

	cols := []string{
		"id", "metric_id", "metric_name", "metric_name_en", "source_line_spans", "metric_subject",
		"metric_subject_en", "metric_desc", "metric_desc_en", "metric_context", "metric_context_en",
		"metric_keywords", "metric_keywords_en", "metric_unit", "metric_unit_en", "metric_value",
		"value_data_type", "value_range_type", "value_class", "value_class_en",
		"formula_or_definition", "threshold_or_target", "measurement_frequency",
		"metric_categories", "metric_categories_en", "category_paths", "category_paths_en",
		"keyword_concept_id", "metric_definition_term_id", "subject_concept_id", "ext_info",
		"source_table_rows", "condition", "condition_en", "value_min", "value_max", "frame", "value_structure",
	}
	rows := sqlmock.NewRows(cols).AddRow(
		int64(99), "173_mtc_1", "Latency", "Latency", `[2]`, "API",
		"API", "Max latency", "Max latency", "SLA", "SLA",
		`["latency"]`, `["latency"]`, "ms", "ms", "200",
		"number", "maximum", "performance", "performance",
		"", "<=200", "daily",
		`["performance"]`, `["performance"]`, `[{"category_path":[{"name":"System Safety"},{"name":"Alarm Thresholds"}]}]`, `[{"category_path":[{"name":"System Safety"}]}]`,
		"kwc:latency", "mdt:latency", "kwc:api", `{"language":"zh","schema_version":"2"}`,
		`[{"line":116,"rows":["r1"],"row_hash":{"r1":"3fa1c09b7e22"}}]`,
		"适用人群：幼儿", "Population: preschool children", nil, nil,
		`{"uses":[{"role":"agent","name":"葡萄糖注射液","spec":[{"property":"浓度","value":"50","unit":"%"}]}]}`, nil,
	)
	mock.ExpectQuery(`SELECT .* FROM kb\.metrics WHERE input_record_id = \$1`).
		WithArgs(int64(173)).
		WillReturnRows(rows)

	got, err := store.GetMetricsByInputRecordID(context.Background(), 173)
	if err != nil {
		t.Fatalf("GetMetricsByInputRecordID: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("len(got)=%d, want 1", len(got))
	}
	row := got[0]
	if id, ok := row["id"].(int64); !ok || id != 99 {
		t.Fatalf("id=%#v, want int64(99)", row["id"])
	}
	if row["metric_id"] != "173_mtc_1" {
		t.Fatalf("metric_id=%#v", row["metric_id"])
	}
	if row["metric_name"] != "Latency" {
		t.Fatalf("metric_name=%#v", row["metric_name"])
	}
	if row["condition"] != "适用人群：幼儿" || row["condition_en"] != "Population: preschool children" {
		t.Fatalf("condition=%#v condition_en=%#v", row["condition"], row["condition_en"])
	}
	if row["value_min"] != nil || row["value_max"] != nil {
		t.Fatalf("value_min=%#v value_max=%#v, want nil for NULL columns", row["value_min"], row["value_max"])
	}
	if f := metricRowFrame(row); f == nil || f.Uses[0].Name != "葡萄糖注射液" || f.Uses[0].Spec[0].Value != "50" {
		t.Fatalf("frame=%#v", row["frame"])
	}
	kwEn, ok := row["metric_keywords_en"].([]any)
	if !ok || len(kwEn) != 1 || kwEn[0] != "latency" {
		t.Fatalf("metric_keywords_en=%#v, want [\"latency\"]", row["metric_keywords_en"])
	}
	catsEn, ok := row["metric_categories_en"].([]any)
	if !ok || len(catsEn) != 1 || catsEn[0] != "performance" {
		t.Fatalf("metric_categories_en=%#v, want [\"performance\"]", row["metric_categories_en"])
	}
	catPaths, ok := row["category_paths"].([]any)
	if !ok || len(catPaths) != 1 {
		t.Fatalf("category_paths=%#v, want non-empty []any", row["category_paths"])
	}
	catPath0, ok := catPaths[0].(map[string]any)
	if !ok {
		t.Fatalf("category_paths[0]=%#v, want map[string]any", catPaths[0])
	}
	cpArr, ok := catPath0["category_path"].([]any)
	if !ok || len(cpArr) != 2 || cpArr[0].(map[string]any)["name"] != "System Safety" {
		t.Fatalf("category_paths[0].category_path=%#v", catPath0["category_path"])
	}
	catPathsEn, ok := row["category_paths_en"].([]any)
	if !ok || len(catPathsEn) != 1 {
		t.Fatalf("category_paths_en=%#v, want non-empty []any", row["category_paths_en"])
	}
	refs, ok := row["source_table_rows"].([]TableRowRef)
	if !ok || len(refs) != 1 || refs[0].Line != 116 || refs[0].Rows[0] != "r1" || refs[0].RowHash["r1"] != "3fa1c09b7e22" {
		t.Fatalf("source_table_rows=%#v", row["source_table_rows"])
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet expectations: %v", err)
	}
}

func TestMetricCategoryKeysFromMetricFallsBackToCategoryPaths(t *testing.T) {
	metric := map[string]any{
		"category_paths": []any{
			map[string]any{
				"category_path": []any{
					map[string]any{"name": "System Safety"},
					map[string]any{"name": "Alarm Thresholds"},
				},
			},
		},
	}
	got := metricCategoryKeysFromMetric(metric)
	want := []string{"system_safety", "alarm_thresholds"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("metricCategoryKeysFromMetric=%v, want %v", got, want)
	}
}

// ── concurrency bound tests ───────────────────────────────────────────────────

// A model config error skips the record's batch: no chunk calls and no metric writes.
func TestMetricsProcessor_ProcessChunk_NoOpWhenSkipping(t *testing.T) {
	extractor := &fakeJSONExtractor{}
	store := &fakeMetricsStore{}
	p := NewMetricsProcessor(&fakeDocMetadataStore{}, store, extractor, nil)
	p.ModelErr = errors.New("model not configured")
	ctx := withDocProcessorFlags(context.Background(), false, false)
	if err := p.InitChunkBatch(ctx, 173, []Chunk{{SeqNo: 0}}, ""); err != nil {
		t.Fatalf("InitChunkBatch: %v", err)
	}
	if err := p.ProcessChunk(ctx, 0); err != nil {
		t.Fatalf("ProcessChunk: %v", err)
	}
	if extractor.structuredCalledCount != 0 || extractor.calledCount != 0 {
		t.Fatalf("expected zero LLM calls when skipping, got structured=%d plain=%d",
			extractor.structuredCalledCount, extractor.calledCount)
	}
	if err := p.FinalizeChunkBatch(ctx); err != nil || store.deleteCalled != 0 || store.saveCalled != 0 {
		t.Fatalf("finalize err=%v delete=%d save=%d, want no writes", err, store.deleteCalled, store.saveCalled)
	}
}

// ── DR6: extraction-time value_range_type governance (ADR 2026081401) ────────

// TestMetricsProcessorCheckValueRangeTypeMappingsFlagsUnmappedRow locks in
// DR6: an unmapped value_range_type flags the specific kb.metrics row,
// upserts a governed-table proposal, logs one assertion_mapping_miss entry,
// and returns a non-nil error -- without touching the row's other fields.
func TestMetricsProcessorCheckValueRangeTypeMappingsFlagsUnmappedRow(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New failed: %v", err)
	}
	defer db.Close()

	oldDB := ApiTypes.ProjectDBHandle
	ApiTypes.ProjectDBHandle = db
	defer func() { ApiTypes.ProjectDBHandle = oldDB }()

	// ValueRangeTypeMapper.Lookup: cache miss, auto-inserts a 'proposed' row.
	mock.ExpectQuery(regexp.QuoteMeta("SELECT raw_value, canonical_bucket, status FROM kb.metric_value_range_type_map")).
		WillReturnRows(sqlmock.NewRows([]string{"raw_value", "canonical_bucket", "status"}))
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO kb.metric_value_range_type_map")).
		WillReturnResult(sqlmock.NewResult(1, 1))
	// checkValueRangeTypeMappings flags the specific row.
	mock.ExpectExec(regexp.QuoteMeta("UPDATE kb.metrics SET value_range_type_error = $2 WHERE id = $1")).
		WithArgs(int64(501), `unmapped value_range_type: "some_brand_new_vocabulary"`).
		WillReturnResult(sqlmock.NewResult(0, 1))
	// One assertion_mapping_miss summary log row for the run.
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO kb.doc_proc_logs")).
		WillReturnResult(sqlmock.NewResult(1, 1))

	store := &fakeMetricsStore{existingMetrics: []map[string]any{
		{"id": int64(501), "metric_id": "416_mtc_1", "value_range_type": "some_brand_new_vocabulary"},
	}}
	p := &MetricsProcessor{Store: store, ProcLogger: DocProcLogger{DB: db}}

	err = p.checkValueRangeTypeMappings(context.Background(), 416)
	if err == nil {
		t.Fatal("expected a non-nil error when a metric's value_range_type is unmapped")
	}
	if !strings.Contains(err.Error(), "1 metric(s) blocked") {
		t.Fatalf("error = %q, want it to report exactly 1 blocked metric", err.Error())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

// TestMetricsProcessorCheckValueRangeTypeMappingsNoMissesReturnsNil locks in
// DR6: when every metric's value_range_type is already 'approved', no
// UPDATE, no log row, and no error -- unchanged from before this ADR.
func TestMetricsProcessorCheckValueRangeTypeMappingsNoMissesReturnsNil(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New failed: %v", err)
	}
	defer db.Close()

	oldDB := ApiTypes.ProjectDBHandle
	ApiTypes.ProjectDBHandle = db
	defer func() { ApiTypes.ProjectDBHandle = oldDB }()

	mock.ExpectQuery(regexp.QuoteMeta("SELECT raw_value, canonical_bucket, status FROM kb.metric_value_range_type_map")).
		WillReturnRows(sqlmock.NewRows([]string{"raw_value", "canonical_bucket", "status"}).
			AddRow("min", "lower_bound", "approved"))

	store := &fakeMetricsStore{existingMetrics: []map[string]any{
		{"id": int64(501), "metric_id": "416_mtc_1", "value_range_type": "min"},
	}}
	p := &MetricsProcessor{Store: store, ProcLogger: DocProcLogger{DB: db}}

	if err := p.checkValueRangeTypeMappings(context.Background(), 416); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

// ── ResolvingMetricsStore decorator (spec step 12, REQ-3) ─────────────────────

// scriptedNameResolver is a nameResolver fake returning a fixed resolution per
// name, so the decorator's per-name ResolveAndObserve calls are testable
// without a live keyword DB.
type scriptedNameResolver struct {
	resolutions map[string]names.NameResolution
	requests    []names.ResolveNameRequest
	err         error
}

func (s *scriptedNameResolver) ResolveAndObserve(_ context.Context, req names.ResolveNameRequest, _ names.NameOccurrence) (names.NameResolution, error) {
	s.requests = append(s.requests, req)
	if s.err != nil {
		return names.NameResolution{}, s.err
	}
	return s.resolutions[req.Name], nil
}

func (s *scriptedNameResolver) MatchUnitLabel(_ context.Context, _ string) (string, error) {
	return "", nil
}

func TestResolvingMetricsStoreResolvesNames(t *testing.T) {
	inner := &fakeMetricsStore{}
	resolver := &scriptedNameResolver{
		resolutions: map[string]names.NameResolution{
			"Luminance": {RawName: "Luminance", Status: names.StatusTermResolved, ConceptID: "kwc_l", TermID: "mea:Luminance"},
		},
	}
	s := &ResolvingMetricsStore{Inner: inner, Resolver: resolver}

	if _, err := s.SaveMetrics(context.Background(), SaveMetricsRequest{
		InputRecordID: 42,
		Metrics: []map[string]any{
			{"metric_name": "Luminance", "metric_id": "42_1", "unit": "cd/m²"},
		},
	}); err != nil {
		t.Fatalf("SaveMetrics: %v", err)
	}
	got := inner.lastSave.Metrics
	if len(got) != 1 {
		t.Fatalf("len(got)=%d, want 1", len(got))
	}
	m := got[0]
	if m["keyword_concept_id"] != "kwc_l" {
		t.Fatalf("keyword_concept_id=%#v, want kwc_l", m["keyword_concept_id"])
	}
	if m["metric_definition_term_id"] != "mea:Luminance" {
		t.Fatalf("metric_definition_term_id=%#v, want mea:Luminance", m["metric_definition_term_id"])
	}
	if m["metric_id"] != "42_1" || m["unit"] != "cd/m²" {
		t.Fatalf("other keys were touched: %#v", m)
	}
	if len(resolver.requests) != 1 {
		t.Fatalf("ResolveNames batch calls=%d, want 1", len(resolver.requests))
	}
	if r := resolver.requests[0]; r.Name != "Luminance" || r.Scope != "_" {
		t.Fatalf("request=%+v, want {Name:Luminance Scope:_}", r)
	}
}

func TestResolvingMetricsStoreLexicalSetsConceptOnly(t *testing.T) {
	inner := &fakeMetricsStore{}
	resolver := &scriptedNameResolver{
		resolutions: map[string]names.NameResolution{
			"Brightness": {RawName: "Brightness", Status: names.StatusLexicalResolved, ConceptID: "kwc_b"},
		},
	}
	s := &ResolvingMetricsStore{Inner: inner, Resolver: resolver}

	if _, err := s.SaveMetrics(context.Background(), SaveMetricsRequest{
		Metrics: []map[string]any{{"metric_name": "Brightness"}},
	}); err != nil {
		t.Fatalf("SaveMetrics: %v", err)
	}
	m := inner.lastSave.Metrics[0]
	if m["keyword_concept_id"] != "kwc_b" {
		t.Fatalf("keyword_concept_id=%#v, want kwc_b", m["keyword_concept_id"])
	}
	if _, ok := m["metric_definition_term_id"]; ok {
		t.Fatalf("metric_definition_term_id must be absent on lexical-only resolution, got %#v", m["metric_definition_term_id"])
	}
}

func TestResolvingMetricsStoreNeverOverwrites(t *testing.T) {
	inner := &fakeMetricsStore{}
	resolver := &scriptedNameResolver{
		resolutions: map[string]names.NameResolution{
			"Luminance": {RawName: "Luminance", Status: names.StatusTermResolved, ConceptID: "kwc_other", TermID: "mea:Other"},
		},
	}
	s := &ResolvingMetricsStore{Inner: inner, Resolver: resolver}

	if _, err := s.SaveMetrics(context.Background(), SaveMetricsRequest{
		Metrics: []map[string]any{{
			"metric_name":               "Luminance",
			"keyword_concept_id":        "kwc_prior",
			"metric_definition_term_id": "mea:Existing",
		}},
	}); err != nil {
		t.Fatalf("SaveMetrics: %v", err)
	}
	m := inner.lastSave.Metrics[0]
	if m["keyword_concept_id"] != "kwc_prior" {
		t.Fatalf("keyword_concept_id=%#v, want kwc_prior preserved (never overwrite)", m["keyword_concept_id"])
	}
	if m["metric_definition_term_id"] != "mea:Existing" {
		t.Fatalf("metric_definition_term_id=%#v, want mea:Existing preserved (never overwrite)", m["metric_definition_term_id"])
	}
}

func TestResolvingMetricsStoreDisabledPassThrough(t *testing.T) {
	inner := &fakeMetricsStore{}
	resolver := &scriptedNameResolver{
		resolutions: map[string]names.NameResolution{
			"Luminance": {RawName: "Luminance", Status: names.StatusDisabled},
		},
	}
	s := &ResolvingMetricsStore{Inner: inner, Resolver: resolver}

	if _, err := s.SaveMetrics(context.Background(), SaveMetricsRequest{
		InputRecordID: 42,
		Metrics: []map[string]any{
			{"metric_name": "Luminance", "metric_id": "42_1"},
		},
	}); err != nil {
		t.Fatalf("SaveMetrics: %v", err)
	}
	m := inner.lastSave.Metrics[0]
	if _, ok := m["keyword_concept_id"]; ok {
		t.Fatalf("keyword_concept_id must be absent when resolver disabled, got %#v", m["keyword_concept_id"])
	}
	if _, ok := m["metric_definition_term_id"]; ok {
		t.Fatalf("metric_definition_term_id must be absent when resolver disabled, got %#v", m["metric_definition_term_id"])
	}
	if len(m) != 2 || m["metric_name"] != "Luminance" || m["metric_id"] != "42_1" {
		t.Fatalf("request not passed through byte-for-byte: %#v", m)
	}
}

func TestResolvingMetricsStoreResolvesOnSaveAndDelegates(t *testing.T) {
	inner := &fakeMetricsStore{}
	resolver := &scriptedNameResolver{
		resolutions: map[string]names.NameResolution{
			"Luminance": {RawName: "Luminance", Status: names.StatusTermResolved, ConceptID: "kwc_l", TermID: "mea:Luminance"},
		},
	}
	s := &ResolvingMetricsStore{Inner: inner, Resolver: resolver}

	if _, err := s.SaveMetrics(context.Background(), SaveMetricsRequest{
		Metrics: []map[string]any{{"metric_name": "Luminance"}},
	}); err != nil {
		t.Fatalf("SaveMetrics: %v", err)
	}
	if got := inner.lastSave.Metrics[0]["keyword_concept_id"]; got != "kwc_l" {
		t.Fatalf("SaveMetrics path did not resolve, keyword_concept_id=%#v", got)
	}

	// The interface's other three methods delegate verbatim to Inner.
	ctx := context.Background()
	if _, err := s.MetricsExist(ctx, 1); err != nil {
		t.Fatalf("MetricsExist: %v", err)
	}
	if inner.metricsExistCalls != 1 {
		t.Fatalf("MetricsExist did not delegate, calls=%d", inner.metricsExistCalls)
	}
	if _, err := s.DeleteMetricsByInputRecordID(ctx, 1); err != nil {
		t.Fatalf("DeleteMetricsByInputRecordID: %v", err)
	}
	if inner.deleteCalled != 1 {
		t.Fatalf("DeleteMetricsByInputRecordID did not delegate, calls=%d", inner.deleteCalled)
	}
	if _, err := s.GetMetricsByInputRecordID(ctx, 1); err != nil {
		t.Fatalf("GetMetricsByInputRecordID: %v", err)
	}
}

// TestResolvingMetricsStoreResolvesSubject locks in openspec change
// governed-property-normalization: metric_subject resolves the same way
// metric_name does, under its own dedicated scope, writing
// subject_concept_id (never keyword_concept_id/metric_definition_term_id).
func TestResolvingMetricsStoreResolvesSubject(t *testing.T) {
	inner := &fakeMetricsStore{}
	resolver := &scriptedNameResolver{
		resolutions: map[string]names.NameResolution{
			"ambient temperature": {RawName: "ambient temperature", Status: names.StatusLexicalResolved, ConceptID: "kwc_subj_ambient"},
		},
	}
	s := &ResolvingMetricsStore{Inner: inner, Resolver: resolver}

	if _, err := s.SaveMetrics(context.Background(), SaveMetricsRequest{
		Metrics: []map[string]any{{"metric_subject": "ambient temperature"}},
	}); err != nil {
		t.Fatalf("SaveMetrics: %v", err)
	}
	m := inner.lastSave.Metrics[0]
	if m["subject_concept_id"] != "kwc_subj_ambient" {
		t.Fatalf("subject_concept_id=%#v, want kwc_subj_ambient", m["subject_concept_id"])
	}

	var subjectReq *names.ResolveNameRequest
	for i := range resolver.requests {
		if resolver.requests[i].Scope == "metric_subject" {
			subjectReq = &resolver.requests[i]
		}
	}
	if subjectReq == nil {
		t.Fatal("no ResolveAndObserve call used scope \"metric_subject\"")
	}
	if subjectReq.Name != "ambient temperature" {
		t.Fatalf("subject resolve request name=%q, want ambient temperature", subjectReq.Name)
	}
}

// TestResolvingMetricsStoreResolvesSubjectFromRawAlias locks in that subject
// resolution reads whichever of "metric_subject" (canonical) / "subject"
// (raw extraction shape) is populated -- see metricFieldAliasPairs.
func TestResolvingMetricsStoreResolvesSubjectFromRawAlias(t *testing.T) {
	inner := &fakeMetricsStore{}
	resolver := &scriptedNameResolver{
		resolutions: map[string]names.NameResolution{
			"rural area": {RawName: "rural area", Status: names.StatusLexicalResolved, ConceptID: "kwc_subj_rural"},
		},
	}
	s := &ResolvingMetricsStore{Inner: inner, Resolver: resolver}

	if _, err := s.SaveMetrics(context.Background(), SaveMetricsRequest{
		Metrics: []map[string]any{{"subject": "rural area"}},
	}); err != nil {
		t.Fatalf("SaveMetrics: %v", err)
	}
	if got := inner.lastSave.Metrics[0]["subject_concept_id"]; got != "kwc_subj_rural" {
		t.Fatalf("subject_concept_id=%#v, want kwc_subj_rural", got)
	}
}

// TestResolvingMetricsStoreSubjectNeverOverwrites mirrors
// TestResolvingMetricsStoreNeverOverwrites for subject_concept_id.
func TestResolvingMetricsStoreSubjectNeverOverwrites(t *testing.T) {
	inner := &fakeMetricsStore{}
	resolver := &scriptedNameResolver{
		resolutions: map[string]names.NameResolution{
			"ambient temperature": {RawName: "ambient temperature", Status: names.StatusLexicalResolved, ConceptID: "kwc_other"},
		},
	}
	s := &ResolvingMetricsStore{Inner: inner, Resolver: resolver}

	if _, err := s.SaveMetrics(context.Background(), SaveMetricsRequest{
		Metrics: []map[string]any{{
			"metric_subject":     "ambient temperature",
			"subject_concept_id": "kwc_prior",
		}},
	}); err != nil {
		t.Fatalf("SaveMetrics: %v", err)
	}
	if got := inner.lastSave.Metrics[0]["subject_concept_id"]; got != "kwc_prior" {
		t.Fatalf("subject_concept_id=%#v, want kwc_prior preserved (never overwrite)", got)
	}
}

// TestResolvingMetricsStoreEmptySubjectSkipped confirms an empty
// metric_subject never triggers a resolve call or writes a key.
func TestResolvingMetricsStoreEmptySubjectSkipped(t *testing.T) {
	inner := &fakeMetricsStore{}
	resolver := &scriptedNameResolver{
		resolutions: map[string]names.NameResolution{
			"Luminance": {RawName: "Luminance", Status: names.StatusTermResolved, ConceptID: "kwc_l", TermID: "mea:Luminance"},
		},
	}
	s := &ResolvingMetricsStore{Inner: inner, Resolver: resolver}

	if _, err := s.SaveMetrics(context.Background(), SaveMetricsRequest{
		Metrics: []map[string]any{{"metric_name": "Luminance"}},
	}); err != nil {
		t.Fatalf("SaveMetrics: %v", err)
	}
	if _, ok := inner.lastSave.Metrics[0]["subject_concept_id"]; ok {
		t.Fatalf("subject_concept_id must be absent for an empty metric_subject, got %#v", inner.lastSave.Metrics[0]["subject_concept_id"])
	}
	for _, req := range resolver.requests {
		if req.Scope == "metric_subject" {
			t.Fatalf("ResolveAndObserve must not be called for an empty metric_subject, got request %+v", req)
		}
	}
}

func TestResolvingMetricsStorePropagatesBatchError(t *testing.T) {
	inner := &fakeMetricsStore{}
	resolver := &scriptedNameResolver{err: errors.New("kernel down")}
	s := &ResolvingMetricsStore{Inner: inner, Resolver: resolver}

	_, err := s.SaveMetrics(context.Background(), SaveMetricsRequest{
		Metrics: []map[string]any{{"metric_name": "Luminance"}},
	})
	if err == nil || err.Error() != "kernel down" {
		t.Fatalf("SaveMetrics err=%v, want propagated batch error", err)
	}
	if inner.saveCalled != 0 {
		t.Fatalf("inner store must not be reached on resolver error, saveCalled=%d", inner.saveCalled)
	}
}

func TestMetricsFailedCandidateChunksKeepExistingMetrics(t *testing.T) {
	logger := &fakeLogger{}
	ext := &simpleMetricsExtractor{respond: func(int, llmclients.JSONExtractionInput) (map[string]any, error) {
		return nil, errors.New("timeout")
	}}
	store := &fakeMetricsStore{exists: true, existingMetrics: []map[string]any{{"metric_id": "401_mtc_1"}}}
	p := makeTestMetricsProcessor(ext, 1)
	p.Logger, p.Store, p.InputStore = logger, store, &fakeDocMetadataStore{}
	chunks := metricsBlocksToChunks([]Block{makeMetricsBlock(0, 10), makeMetricsBlock(1, 20)})
	ctx := withDocProcessorFlags(context.Background(), true, true)
	if err := p.InitChunkBatch(ctx, 401, chunks, ""); err != nil {
		t.Fatal(err)
	}
	for i := range chunks {
		if err := p.ProcessChunk(ctx, i); err != nil {
			t.Fatalf("ProcessChunk(%d): %v", i, err)
		}
	}
	if err := p.FinalizeChunkBatch(ctx); err == nil || !strings.Contains(err.Error(), "chunks failed") {
		t.Fatalf("err=%v, want the task to fail naming the failed chunks", err)
	}
	if store.deleteCalled != 0 || store.saveCalled != 0 {
		t.Fatalf("delete=%d save=%d: force_clear must not wipe metrics when extraction failed", store.deleteCalled, store.saveCalled)
	}
	for _, e := range logger.warns {
		if strings.Contains(e.message, "%s") {
			t.Errorf("log message holds an unformatted verb: %q", e.message)
		}
	}
}

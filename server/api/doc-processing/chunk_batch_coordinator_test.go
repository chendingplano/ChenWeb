package docprocessing

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// nonBatchProc implements Processor but NOT ChunkBatchProcessor.
type nonBatchProc struct {
	name string
	ran  int32
}

func (n *nonBatchProc) Name() string { return n.name }
func (n *nonBatchProc) HandleEvent(context.Context, []byte) error {
	atomic.AddInt32(&n.ran, 1)
	return nil
}

type chunkBufferingPhaseAProc struct {
	name   string
	calls  *[]string
	chunks []Chunk
}

func (p *chunkBufferingPhaseAProc) Name() string { return p.name }
func (p *chunkBufferingPhaseAProc) HandleEvent(ctx context.Context, _ []byte) error {
	if p.calls != nil {
		*p.calls = append(*p.calls, p.name)
	}
	if canonicalOperationName(p.name) == "chunking" {
		storeChunksInContext(ctx, p.chunks)
	}
	return nil
}

func TestPartitionBatchProcessors(t *testing.T) {
	batch := &fakeBatchProc{name: "extract_inventory_items"}
	legacy := &nonBatchProc{name: "generate_topics"}
	got := partitionBatchProcessors([]Processor{batch, legacy})
	if len(got.batch) != 1 || got.batch[0].Name() != "extract_inventory_items" {
		t.Fatalf("batch partition wrong: %+v", got.batch)
	}
	if len(got.unsupported) != 1 || got.unsupported[0].Name() != "generate_topics" {
		t.Fatalf("unsupported partition wrong: %+v", got.unsupported)
	}
}

func TestRunPhaseBProcessorsRunsPhaseABeforeChunkBatch(t *testing.T) {
	t.Setenv("LLM_CALL_STAGGER", "0")
	dir := t.TempDir()
	lineFile := filepath.Join(dir, "source_opendata.txt")
	writeLineFile(t, lineFile)

	calls := make([]string, 0, 2)
	chunks := []Chunk{{SeqNo: 1}}
	svc := &ControlService{
		InputStore: &fakeDocMetadataStore{rec: DocMetadataInputRecord{
			ID:              244,
			ParserName:      "opendata",
			ResultFilename:  filepath.Join(dir, "result.json"),
			StagingFilename: filepath.Join(dir, "source.pdf"),
			StatusRaw:       "[]",
		}},
		Processors: []Processor{
			&chunkBufferingPhaseAProc{name: "static_analyzer", calls: &calls},
			&chunkBufferingPhaseAProc{name: "chunking", calls: &calls, chunks: chunks},
			&fakeBatchProc{name: "extract_inventory_items"},
			&fakeBatchProc{name: "extract_provisions"},
		},
	}

	err := svc.handleEvent(context.Background(), []byte(`{"user_id":"test-user","record_id":"244"}`))
	if err != nil {
		t.Fatalf("handleEvent returned error: %v", err)
	}
	if !equalStrings(calls, []string{"static_analyzer", "chunking"}) {
		t.Fatalf("phase A calls=%v, want [static_analyzer chunking]", calls)
	}
}

// recordingProc records the wall-clock start of each ProcessChunk call and how
// many run concurrently, so tests can assert seed concurrency and staggering.
type recordingProc struct {
	name       string
	delay      time.Duration
	mu         sync.Mutex
	starts     []time.Time
	concurrent int32
	maxConc    int32
}

func (r *recordingProc) Name() string { return r.name }
func (r *recordingProc) WarmPromptBeforeRemainingChunks() bool {
	return r.name == "extract_references" || r.name == "extract_products"
}
func (r *recordingProc) InitChunkBatch(context.Context, int64, []Chunk, string) error { return nil }
func (r *recordingProc) FinalizeChunkBatch(context.Context) error                     { return nil }
func (r *recordingProc) ProcessChunk(ctx context.Context, idx int) error {
	n := atomic.AddInt32(&r.concurrent, 1)
	for {
		old := atomic.LoadInt32(&r.maxConc)
		if n <= old || atomic.CompareAndSwapInt32(&r.maxConc, old, n) {
			break
		}
	}
	r.mu.Lock()
	r.starts = append(r.starts, time.Now())
	r.mu.Unlock()
	time.Sleep(r.delay)
	atomic.AddInt32(&r.concurrent, -1)
	return nil
}

func TestSeedPhaseRunsChunksConcurrently(t *testing.T) {
	t.Setenv("LLM_CALL_STAGGER", "0")
	seed := &recordingProc{name: "extract_inventory_items", delay: 50 * time.Millisecond}
	remainder := &recordingProc{name: "extract_provisions", delay: 10 * time.Millisecond}

	s := &ControlService{}
	chunks := make([]Chunk, 4)
	// Exercise only the scheduling core via the extracted helper (Step 3 extracts it).
	s.scheduleChunkBatch(context.Background(),
		[]ChunkBatchProcessor{seed, remainder}, chunks, 1)

	if got := atomic.LoadInt32(&seed.maxConc); got < 2 {
		t.Fatalf("seed chunks should overlap; max concurrency was %d, want >= 2", got)
	}
	if len(seed.starts) != 4 || len(remainder.starts) != 4 {
		t.Fatalf("each processor should run all 4 chunks; seed=%d remainder=%d",
			len(seed.starts), len(remainder.starts))
	}
}

func TestChunkBatchWarmsReferenceAndProductPrompts(t *testing.T) {
	t.Setenv("LLM_CALL_STAGGER", "1")
	seed := &recordingProc{name: "extract_provisions"}
	refs := &recordingProc{name: "extract_references"}
	products := &recordingProc{name: "extract_products"}
	s := &ControlService{}
	if _, err := s.scheduleChunkBatch(context.Background(), []ChunkBatchProcessor{seed, refs, products}, make([]Chunk, 3), 1); err != nil {
		t.Fatal(err)
	}
	for _, p := range []*recordingProc{refs, products} {
		if len(p.starts) != 3 {
			t.Fatalf("%s: got %d calls, want 3", p.name, len(p.starts))
		}
		if elapsed := p.starts[1].Sub(p.starts[0]); elapsed < 900*time.Millisecond {
			t.Errorf("%s: remaining chunks started after %s, before the prompt warm-up", p.name, elapsed)
		}
	}
}

// countingBatchProc counts the chunk-batch lifecycle calls it receives. With
// initErr set, InitChunkBatch fails the way extract_references does when its
// prompt cannot be loaded.
type countingBatchProc struct {
	name      string
	initErr   error
	chunkErr  error
	processed int32
	finalized int32
}

func (c *countingBatchProc) Name() string                              { return c.name }
func (c *countingBatchProc) HandleEvent(context.Context, []byte) error { return nil }
func (c *countingBatchProc) InitChunkBatch(context.Context, int64, []Chunk, string) error {
	return c.initErr
}
func (c *countingBatchProc) ProcessChunk(context.Context, int) error {
	atomic.AddInt32(&c.processed, 1)
	return c.chunkErr
}
func (c *countingBatchProc) FinalizeChunkBatch(context.Context) error {
	atomic.AddInt32(&c.finalized, 1)
	return nil
}

func TestChunkBatchSkipsProcessorWhoseInitFailed(t *testing.T) {
	t.Setenv("LLM_CALL_STAGGER", "0")
	dir := t.TempDir()
	writeLineFile(t, filepath.Join(dir, "source_opendata.txt"))

	chunks := []Chunk{{SeqNo: 1}}
	failing := &countingBatchProc{name: "extract_references", initErr: errors.New("prompt not found")}
	healthy := &countingBatchProc{name: "extract_inventory_items"}
	svc := &ControlService{
		InputStore: &fakeDocMetadataStore{rec: DocMetadataInputRecord{
			ID:              245,
			ParserName:      "opendata",
			ResultFilename:  filepath.Join(dir, "result.json"),
			StagingFilename: filepath.Join(dir, "source.pdf"),
			StatusRaw:       "[]",
		}},
		Processors: []Processor{
			&chunkBufferingPhaseAProc{name: "chunking", chunks: chunks},
			failing,
			healthy,
		},
	}

	// The failed init still fails the request; it must be reported, not hidden.
	err := svc.handleEvent(context.Background(), []byte(`{"user_id":"test-user","record_id":"245"}`))
	if err == nil || !strings.Contains(err.Error(), "extract_references init") {
		t.Fatalf("handleEvent err=%v, want extract_references init failure", err)
	}
	if n := atomic.LoadInt32(&failing.processed); n != 0 {
		t.Fatalf("failed-init processor ran ProcessChunk %d times, want 0", n)
	}
	if n := atomic.LoadInt32(&failing.finalized); n != 0 {
		t.Fatalf("failed-init processor was finalized %d times, want 0", n)
	}
	if n := atomic.LoadInt32(&healthy.finalized); n != 1 {
		t.Fatalf("healthy processor finalized %d times, want 1", n)
	}
	store := svc.InputStore.(*fakeDocMetadataStore)
	for _, entry := range decodeDocMetaStatus(store.currentStatusRaw()) {
		if entry["operation"] != failing.name {
			continue
		}
		step, ok := entry["0_initialize"].(map[string]any)
		if !ok || step["step_status"] != "failed" {
			t.Fatalf("missing initialization failure: %v", entry)
		}
		return
	}
	t.Fatal("missing failed processor status")
}

func TestChunkBatchMarksUnrecoveredChunkFailure(t *testing.T) {
	t.Setenv("LLM_CALL_STAGGER", "0")
	dir := t.TempDir()
	writeLineFile(t, filepath.Join(dir, "source_opendata.txt"))
	store := &fakeDocMetadataStore{rec: DocMetadataInputRecord{
		ID: 441, ParserName: "opendata", StatusRaw: "[]",
		ResultFilename:  filepath.Join(dir, "result.json"),
		StagingFilename: filepath.Join(dir, "source.pdf"),
	}}
	refs := &countingBatchProc{name: "extract_references", chunkErr: context.DeadlineExceeded}
	products := &countingBatchProc{name: "extract_products"}
	svc := &ControlService{InputStore: store, Processors: []Processor{
		&chunkBufferingPhaseAProc{name: "chunking", chunks: []Chunk{{SeqNo: 1}}},
		refs, products,
	}}

	err := svc.handleEvent(context.Background(), []byte(`{"user_id":"test-user","record_id":"441"}`))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("pipeline error = %v, want timeout", err)
	}
	if refs.finalized != 1 || products.finalized != 1 {
		t.Fatal("both processors should still finalize")
	}
	var status []struct {
		Operation  string `json:"operation"`
		ProcStatus string `json:"proc_status"`
	}
	if err := json.Unmarshal([]byte(store.currentStatusRaw()), &status); err != nil {
		t.Fatal(err)
	}
	results := make(map[string]string)
	for _, entry := range status {
		results[entry.Operation] = entry.ProcStatus
	}
	if results[refs.name] != "failed" || results[products.name] != "success" {
		t.Fatalf("processor status = %v, want references failed and products successful", results)
	}
	for _, entry := range decodeDocMetaStatus(store.currentStatusRaw()) {
		if entry["operation"] != refs.name {
			continue
		}
		step, ok := entry["1_process_chunks"].(map[string]any)
		if !ok || step["step_status"] != "failed" || step["num_failed"] != float64(1) {
			t.Fatalf("reference step = %v", entry)
		}
		return
	}
	t.Fatal("missing reference step")
}

func TestChunkBatchReportsMissingArtifact(t *testing.T) {
	t.Setenv("ARTIFACT_DIR", t.TempDir())
	dir := t.TempDir()
	writeLineFile(t, filepath.Join(dir, "source_opendata.txt"))
	svc := &ControlService{
		InputStore: &fakeDocMetadataStore{rec: DocMetadataInputRecord{
			ID: 372, ParserName: "opendata", ResultFilename: filepath.Join(dir, "result.json"),
			StagingFilename: filepath.Join(dir, "source.pdf"), StatusRaw: "[]",
		}},
		Processors: []Processor{&fakeBatchProc{name: "extract_provisions"}},
	}
	err := svc.handleEvent(context.Background(), []byte(`{"user_id":"test-user","record_id":"372","operation":["extract_provisions"]}`))
	if err == nil || !strings.Contains(err.Error(), "chunk artifact not found") {
		t.Fatalf("error=%v, want missing chunk artifact details", err)
	}
}

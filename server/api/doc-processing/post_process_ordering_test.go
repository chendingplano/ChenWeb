package docprocessing

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// orderedIndexer records when its PostProcessIndex ran relative to a shared
// counter, so tests can prove ordering without relying on timing.
type orderedIndexer struct {
	name      string
	dependsOn []string
	delay     time.Duration
	seq       *sequenceCounter
	ranAfter  int // sequence number observed at the moment this processor ran
}

func (p *orderedIndexer) Name() string                              { return p.name }
func (p *orderedIndexer) HandleEvent(context.Context, []byte) error { return nil }
func (p *orderedIndexer) PostProcessDependsOn() []string            { return p.dependsOn }
func (p *orderedIndexer) PostProcessIndex(_ context.Context, _ int64) error {
	if p.delay > 0 {
		time.Sleep(p.delay)
	}
	p.ranAfter = p.seq.next()
	return nil
}

// sequenceCounter is a trivial thread-safe monotonically increasing counter.
type sequenceCounter struct {
	mu sync.Mutex
	n  int
}

func (c *sequenceCounter) next() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.n++
	return c.n
}

func TestRunPostProcessIndexingRunsDependentAfterItsDependency(t *testing.T) {
	seq := &sequenceCounter{}
	// dependency is slow; the dependent must still observe it finished first.
	dependency := &orderedIndexer{name: "extract_entity_relation", delay: 30 * time.Millisecond, seq: seq}
	dependent := &orderedIndexer{name: "extract_product_structure", dependsOn: []string{"extract_entity_relation"}, seq: seq}

	s := &ControlService{}
	s.runPostProcessIndexing(context.Background(), []Processor{dependent, dependency}, 42)

	if dependency.ranAfter == 0 || dependent.ranAfter == 0 {
		t.Fatalf("both processors should have run: dependency=%d dependent=%d", dependency.ranAfter, dependent.ranAfter)
	}
	if dependent.ranAfter < dependency.ranAfter {
		t.Fatalf("dependent ran before its dependency finished: dependency seq=%d, dependent seq=%d", dependency.ranAfter, dependent.ranAfter)
	}
}

func TestRunPostProcessIndexingSkipsAbsentDependencyWithoutHanging(t *testing.T) {
	seq := &sequenceCounter{}
	dependent := &orderedIndexer{name: "extract_product_structure", dependsOn: []string{"extract_entity_relation"}, seq: seq}

	done := make(chan struct{})
	go func() {
		s := &ControlService{}
		s.runPostProcessIndexing(context.Background(), []Processor{dependent}, 42)
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("runPostProcessIndexing hung waiting on a dependency that was never invoked this run")
	}
	if dependent.ranAfter == 0 {
		t.Fatal("dependent never ran")
	}
}

// failingIndexer is a PostProcessIndexer whose PostProcessIndex always
// returns err.
type failingIndexer struct {
	name string
	err  error
}

func (p *failingIndexer) Name() string                              { return p.name }
func (p *failingIndexer) HandleEvent(context.Context, []byte) error { return nil }
func (p *failingIndexer) PostProcessIndex(context.Context, int64) error {
	return p.err
}

// TestRunPostProcessIndexingPersistsFailedStatusOnError locks in ADR
// 2026081401 DR4: before this fix, a PostProcessIndex error was only logged
// and recorded on an OTel span -- kb.inputs.status never reflected it, for
// any processor. Now it must reach kb.inputs.status as "failed", the same
// way a Phase A/B failure already does.
func TestRunPostProcessIndexingPersistsFailedStatusOnError(t *testing.T) {
	store := &fakeDocProcessingCommandStore{
		records: map[int64]DocMetadataInputRecord{42: {ID: 42}},
	}
	s := &ControlService{InputStore: store}
	indexer := &failingIndexer{name: "associate_semantics", err: errors.New("blocked on ungoverned vocabulary")}

	s.runPostProcessIndexing(context.Background(), []Processor{indexer}, 42)

	rec, err := store.GetInputRecord(context.Background(), 42)
	if err != nil {
		t.Fatalf("GetInputRecord: %v", err)
	}
	if !strings.Contains(rec.StatusRaw, `"proc_status":"failed"`) {
		t.Fatalf("StatusRaw = %q, want a failed proc_status entry for associate_semantics", rec.StatusRaw)
	}
	if !strings.Contains(rec.StatusRaw, `"operation":"associate_semantics"`) {
		t.Fatalf("StatusRaw = %q, want an entry naming operation associate_semantics", rec.StatusRaw)
	}
}

// Post-processing records its own outcome even when no earlier entry exists.
func TestRunPostProcessIndexingRecordsStepOnSuccess(t *testing.T) {
	store := &fakeDocProcessingCommandStore{
		records: map[int64]DocMetadataInputRecord{42: {ID: 42}},
	}
	s := &ControlService{InputStore: store}
	indexer := &orderedIndexer{name: "associate_semantics", seq: &sequenceCounter{}}

	s.runPostProcessIndexing(context.Background(), []Processor{indexer}, 42)

	rec, err := store.GetInputRecord(context.Background(), 42)
	if err != nil {
		t.Fatalf("GetInputRecord: %v", err)
	}
	if !strings.Contains(rec.StatusRaw, `"9_post_process"`) || !strings.Contains(rec.StatusRaw, `"step_status":"success"`) {
		t.Fatalf("StatusRaw = %q, want successful post-processing step", rec.StatusRaw)
	}
}

type lifecycleIndexer struct {
	started chan struct{}
	release chan struct{}
}

func (p *lifecycleIndexer) Name() string                              { return "extract_metrics" }
func (p *lifecycleIndexer) HandleEvent(context.Context, []byte) error { return nil }
func (p *lifecycleIndexer) PostProcessIndex(context.Context, int64) error {
	close(p.started)
	<-p.release
	return nil
}

func TestProcessorStatusWaitsForPostProcessing(t *testing.T) {
	store := &fakeDocProcessingCommandStore{records: map[int64]DocMetadataInputRecord{42: {ID: 42}}}
	s := &ControlService{InputStore: store}
	p := &lifecycleIndexer{started: make(chan struct{}), release: make(chan struct{})}
	s.runSingleProcessorCollect(context.Background(), nil, p, 42)
	rec, _ := store.GetInputRecord(context.Background(), 42)
	if !strings.Contains(rec.StatusRaw, `"proc_status":"active"`) {
		t.Fatalf("after extraction status = %s, want active", rec.StatusRaw)
	}
	done := make(chan struct{})
	go func() { s.runPostProcessIndexing(context.Background(), []Processor{p}, 42); close(done) }()
	<-p.started
	rec, _ = store.GetInputRecord(context.Background(), 42)
	if !strings.Contains(rec.StatusRaw, `"proc_status":"active"`) {
		t.Errorf("during indexing status = %s, want active", rec.StatusRaw)
	}
	close(p.release)
	<-done
	rec, _ = store.GetInputRecord(context.Background(), 42)
	if !strings.Contains(rec.StatusRaw, `"proc_status":"success"`) {
		t.Errorf("after indexing status = %s, want success", rec.StatusRaw)
	}
}

func TestPendingPostProcessDefersProcessorStatusWrite(t *testing.T) {
	store := &fakeDocProcessingCommandStore{records: map[int64]DocMetadataInputRecord{42: {ID: 42}}}
	ctx := context.WithValue(context.Background(), pendingPostProcessKey{}, "extract_metrics")
	err := updateInputStatusAtomic(ctx, store, 42, func(string) (DocMetadataUpdate, error) {
		return DocMetadataUpdate{StatusRaw: `[{"operation":"extract_metrics","proc_status":"success","count":5}]`}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	rec, _ := store.GetInputRecord(context.Background(), 42)
	if !strings.Contains(rec.StatusRaw, `"proc_status":"active"`) || !strings.Contains(rec.StatusRaw, `"count":5`) {
		t.Fatalf("status = %s", rec.StatusRaw)
	}
}

func TestPostProcessSuccessDoesNotOverwriteExtractionFailure(t *testing.T) {
	store := &fakeDocProcessingCommandStore{records: map[int64]DocMetadataInputRecord{42: {ID: 42, StatusRaw: `[{"operation":"extract_metrics","proc_status":"failed"}]`}}}
	s := &ControlService{InputStore: store}
	p := &orderedIndexer{name: "extract_metrics", seq: &sequenceCounter{}}
	s.runPostProcessIndexing(context.Background(), []Processor{p}, 42)
	rec, _ := store.GetInputRecord(context.Background(), 42)
	if !strings.Contains(rec.StatusRaw, `"proc_status":"failed"`) {
		t.Fatalf("status = %s", rec.StatusRaw)
	}
}

func TestProcessorRecordsExecutionStep(t *testing.T) {
	store := &fakeDocProcessingCommandStore{records: map[int64]DocMetadataInputRecord{42: {ID: 42}}}
	s := &ControlService{InputStore: store}
	p := &lifecycleIndexer{started: make(chan struct{}), release: make(chan struct{})}
	s.runSingleProcessorCollect(context.Background(), nil, p, 42)
	rec, _ := store.GetInputRecord(context.Background(), 42)
	var entries []map[string]any
	if err := json.Unmarshal([]byte(rec.StatusRaw), &entries); err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry["operation"] == "extract_metrics" {
			step, ok := entry["1_process"].(map[string]any)
			if !ok || step["step_status"] != "success" || step["start_time"] == "" || step["time_ms"] == nil {
				t.Fatalf("missing execution step: %v", entry)
			}
			return
		}
	}
	t.Fatalf("missing processor: %s", rec.StatusRaw)
}

func TestStepStatusPreservedWhenProcessorReplacesEntry(t *testing.T) {
	store := &fakeDocProcessingCommandStore{records: map[int64]DocMetadataInputRecord{42: {ID: 42, StatusRaw: `[{"operation":"extract_metrics","proc_status":"active"}]`}}}
	s := &ControlService{InputStore: store}
	ctx := s.withProcessorSteps(context.Background(), 42, "extract_metrics")
	recordProcessorStep(ctx, "2_deduplicate", time.Now(), nil, map[string]int{"num_candidates": 5})
	err := updateInputStatusAtomic(ctx, store, 42, func(string) (DocMetadataUpdate, error) {
		return DocMetadataUpdate{StatusRaw: `[{"operation":"extract_metrics","proc_status":"success","saved":4}]`}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	rec, _ := store.GetInputRecord(context.Background(), 42)
	entries := decodeDocMetaStatus(rec.StatusRaw)
	step, ok := entries[0]["2_deduplicate"].(map[string]any)
	if !ok || step["num_candidates"] != float64(5) || entries[0]["saved"] != float64(4) {
		t.Fatalf("status=%s", rec.StatusRaw)
	}
}

func TestConcurrentProcessorStepsAreNotLost(t *testing.T) {
	store := &fakeDocProcessingCommandStore{records: map[int64]DocMetadataInputRecord{42: {ID: 42, StatusRaw: `[{"operation":"extract_metrics","proc_status":"active"}]`}}}
	service := &ControlService{InputStore: store}
	ctx := service.withProcessorSteps(context.Background(), 42, "extract_metrics")
	var wg sync.WaitGroup
	for _, key := range []string{"1_process", "3_enrich", "4_deduplicate", "8_embedding"} {
		wg.Add(1)
		go func(k string) {
			defer wg.Done()
			recordProcessorStep(ctx, k, time.Now(), nil, map[string]int{"num_requests": 1, "num_rows": 1, "num_failed": 0})
		}(key)
	}
	wg.Wait()
	rec, _ := store.GetInputRecord(context.Background(), 42)
	entries := decodeDocMetaStatus(rec.StatusRaw)
	for _, key := range []string{"1_process", "3_enrich", "4_deduplicate", "8_embedding"} {
		if _, ok := entries[0][key]; !ok {
			t.Fatalf("missing %s in %s", key, rec.StatusRaw)
		}
	}
}

func TestProductStatusPreservesStepsAndDefersSuccess(t *testing.T) {
	store := &fakeDocProcessingCommandStore{records: map[int64]DocMetadataInputRecord{42: {ID: 42, StatusRaw: `[{"operation":"extract_products","proc_status":"active","4_deduplicate":{"step_status":"success","time_ms":1}}]`}}}
	p := &ProductsProcessor{InputStore: store, Logger: &fakeLogger{}}
	ctx := context.WithValue(context.Background(), pendingPostProcessKey{}, "extract_products")
	p.persistProductsStatus(ctx, DocMetadataInputRecord{ID: 42, StatusRaw: `[]`}, time.Now(), nil)
	rec, _ := store.GetInputRecord(context.Background(), 42)
	if !strings.Contains(rec.StatusRaw, `"4_deduplicate"`) || !strings.Contains(rec.StatusRaw, `"proc_status":"active"`) {
		t.Fatalf("status = %s", rec.StatusRaw)
	}
}

func TestConcurrentChunkObservationsAggregateIntoOneStep(t *testing.T) {
	store := &fakeDocProcessingCommandStore{records: map[int64]DocMetadataInputRecord{42: {ID: 42, StatusRaw: `[{"operation":"extract_semantic_projections","proc_status":"active"}]`}}}
	service := &ControlService{InputStore: store}
	tracker := &processorObservation{}
	ctx := service.withProcessorSteps(context.Background(), 42, "extract_semantic_projections")
	ctx = context.WithValue(ctx, processorObservationKey{}, tracker)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			var err error
			if i == 2 {
				err = context.DeadlineExceeded
			}
			observeProcessorStep(ctx, "3_enrich_projection", time.Now(), err, map[string]int{"num_candidates": 1})
		}(i)
	}
	wg.Wait()
	tracker.flush(ctx)
	rec, _ := store.GetInputRecord(context.Background(), 42)
	step, ok := decodeDocMetaStatus(rec.StatusRaw)[0]["3_enrich_projection"].(map[string]any)
	if !ok || step["step_status"] != "failed" || step["num_candidates"] != float64(8) {
		t.Fatalf("status=%s", rec.StatusRaw)
	}
}

func TestRepeatedStepRetainsFailureAndAddsCounts(t *testing.T) {
	store := &fakeDocProcessingCommandStore{records: map[int64]DocMetadataInputRecord{42: {ID: 42, StatusRaw: `[{"operation":"extract_metrics","proc_status":"active"}]`}}}
	service := &ControlService{InputStore: store}
	ctx := service.withProcessorSteps(context.Background(), 42, "extract_metrics")
	recordProcessorStep(ctx, "5_save_artifacts", time.Now(), context.DeadlineExceeded, map[string]int{"num_artifacts": 2})
	recordProcessorStep(ctx, "5_save_artifacts", time.Now(), nil, map[string]int{"num_artifacts": 3})
	rec, _ := store.GetInputRecord(context.Background(), 42)
	step, ok := decodeDocMetaStatus(rec.StatusRaw)[0]["5_save_artifacts"].(map[string]any)
	if !ok || step["step_status"] != "failed" || step["num_artifacts"] != float64(5) {
		t.Fatalf("status=%s", rec.StatusRaw)
	}
}

type statusFailingProcessor struct{ service *ControlService }

func (*statusFailingProcessor) Name() string { return "extract_metadata" }
func (p *statusFailingProcessor) HandleEvent(ctx context.Context, _ []byte) error {
	p.service.persistProcessorRuntimeStatus(ctx, 42, "extract_metadata", "failed", "")
	return nil
}
func TestProcessorReportedFailureIsNotReplacedWithSuccess(t *testing.T) {
	store := &fakeDocProcessingCommandStore{records: map[int64]DocMetadataInputRecord{42: {ID: 42}}}
	s := &ControlService{InputStore: store}
	result := s.runSingleProcessorCollect(context.Background(), nil, &statusFailingProcessor{service: s}, 42)
	rec, _ := store.GetInputRecord(context.Background(), 42)
	if !result.failed || !strings.Contains(rec.StatusRaw, `"proc_status":"failed"`) {
		t.Fatalf("result=%+v status=%s", result, rec.StatusRaw)
	}
}

func TestInlineProcessorRecordsFailureAndClearsPriorRun(t *testing.T) {
	store := &fakeDocProcessingCommandStore{records: map[int64]DocMetadataInputRecord{42: {ID: 42, StatusRaw: `[{"operation":"classify_document","proc_status":"success","1_old":{"step_status":"success"}}]`}}}
	service := &ControlService{InputStore: store}
	ctx, finish := beginInlineProcessor(service.withProcessorSteps(context.Background(), 42, "parent"), "classify_document")
	recordProcessorStep(ctx, "1_classify", time.Now(), context.DeadlineExceeded, map[string]int{"num_requests": 1})
	finish(context.DeadlineExceeded)
	rec, _ := store.GetInputRecord(context.Background(), 42)
	if strings.Contains(rec.StatusRaw, `"1_old"`) || !strings.Contains(rec.StatusRaw, `"proc_status":"failed"`) || !strings.Contains(rec.StatusRaw, `"1_classify"`) {
		t.Fatalf("status=%s", rec.StatusRaw)
	}
}

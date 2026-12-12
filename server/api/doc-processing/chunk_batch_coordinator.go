package docprocessing

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

type phaseBPartition struct {
	batch       []ChunkBatchProcessor
	unsupported []Processor
}

// partitionBatchProcessors splits Phase B processors (Phase A excluded) into
// those implementing ChunkBatchProcessor and those that don't.
func partitionBatchProcessors(processors []Processor) phaseBPartition {
	var part phaseBPartition
	for _, p := range processors {
		if p == nil || isPhaseAProcessor(p.Name()) {
			continue
		}
		if bp, ok := p.(ChunkBatchProcessor); ok {
			part.batch = append(part.batch, bp)
		} else {
			part.unsupported = append(part.unsupported, p)
		}
	}
	return part
}

// runProcessorsChunkBatched runs Phase B processors using the per-chunk
// batching coordinator. It replaces runProcessorsTwoPhase when all Phase B
// processors implement ChunkBatchProcessor.
//
// Execution:
//  1. Load shared chunks and doc context once.
//  2. InitChunkBatch on each processor.
//  3. For each chunk batch, iterate processors sequentially with LLM_CALL_STAGGER.
//  4. FinalizeChunkBatch on each processor.
//
// Only the first processor error is surfaced; subsequent processors still run
// so their results are available for Phase C post-processing.
func (s *ControlService) runProcessorsChunkBatched(
	ctx context.Context,
	payload []byte,
	processors []Processor,
	recordID int64,
	requestFailed, requestStopped *bool,
	firstErr *error,
	_ *[]procResult,
) {
	part := partitionBatchProcessors(processors)
	batchProcessors := part.batch
	if len(batchProcessors) == 0 {
		return
	}

	batchAsProcs := make([]Processor, len(batchProcessors))
	batchNames := make([]string, len(batchProcessors))
	for i, bp := range batchProcessors {
		batchAsProcs[i] = bp.(Processor)
		batchNames[i] = processorLogName(batchAsProcs[i])
	}
	_, phaseBSpan := startPhaseSpan(ctx, "B", recordID, batchAsProcs)
	defer phaseBSpan.End()

	// --- shared chunk loading ---
	evt, err := ParseLineFileGeneratedEvent(payload)
	if err != nil {
		if s.Logger != nil {
			s.Logger.Error("chunk batch: parse event failed", "record_id", recordID, "error", err)
		}
		*requestFailed = true
		*firstErr = fmt.Errorf("(MID_26062701) chunk batch parse event: %w", err)
		phaseBSpan.SetStatus(codes.Error, (*firstErr).Error())
		recordError(phaseBSpan, err)
		return
	}
	ctx = withDocProcessorFlags(ctx, evt.Force, evt.ForceClear)
	rec, err := s.InputStore.GetInputRecord(ctx, evt.RecordID)
	if err != nil {
		if s.Logger != nil {
			if errors.Is(err, context.Canceled) {
				s.Logger.Info("chunk batch: record load canceled (ChenWeb#13) (MID-20261129-92)", "record_id", recordID)
			} else {
				s.Logger.Error("chunk batch: load record failed (ChenWeb#13) (MID-20261129-94)", "record_id", recordID, "error", err)
			}
		}
		*requestFailed = true
		*firstErr = fmt.Errorf("(MID_26062702) chunk batch load record: %w", err)
		phaseBSpan.SetStatus(codes.Error, (*firstErr).Error())
		recordError(phaseBSpan, err)
		return
	}
	docCtx := buildDocContextLine(rec)

	lineFilePath, lineFileErr := ResolveInputFilePath(evt, rec.ResultFilename, rec.ParserName, rec.StagingFilename)
	if lineFileErr != nil {
		if s.Logger != nil {
			s.Logger.Error("chunk batch: resolve input file path failed", "record_id", recordID, "error", lineFileErr)
		}
		*requestFailed = true
		*firstErr = fmt.Errorf("(MID_26062703) chunk batch resolve input: %w", lineFileErr)
		phaseBSpan.SetStatus(codes.Error, (*firstErr).Error())
		recordError(phaseBSpan, lineFileErr)
		return
	}
	body, readErr := os.ReadFile(lineFilePath)
	if readErr != nil {
		if s.Logger != nil {
			s.Logger.Error("chunk batch: read input file failed", "record_id", recordID, "path", lineFilePath, "error", readErr)
		}
		*requestFailed = true
		*firstErr = fmt.Errorf("(MID_26062704) chunk batch read input: %w", readErr)
		phaseBSpan.SetStatus(codes.Error, (*firstErr).Error())
		recordError(phaseBSpan, readErr)
		return
	}
	lines, parseErr := ParseInputLinesIncludingTOC(body)
	if parseErr != nil {
		if s.Logger != nil {
			s.Logger.Error("chunk batch: parse input lines failed", "record_id", recordID, "error", parseErr)
		}
		*requestFailed = true
		*firstErr = fmt.Errorf("(MID_26062705) chunk batch parse lines: %w", parseErr)
		phaseBSpan.SetStatus(codes.Error, (*firstErr).Error())
		recordError(phaseBSpan, parseErr)
		return
	}

	// Try context buffer first; fall back to artifact file.
	chunks, chunkErr := loadChunksFromBufferOrArtifact(ctx, rec, lines, recordID)
	if chunkErr != nil {
		if s.Logger != nil {
			s.Logger.Error("chunk batch: load chunks failed (ChenWeb#15) (MID-20261201-43)", "record_id", recordID, "error", chunkErr, "loc", "MID-20261201-43")
		}
		*requestFailed = true
		*firstErr = fmt.Errorf("chunk batch could not load chunks: %w (ChenWeb#15) (MID-20261201-46)", chunkErr)
		recordError(phaseBSpan, *firstErr)
		return
	}
	if len(chunks) == 0 {
		if s.Logger != nil {
			s.Logger.Error("chunk batch: no chunks found", "record_id", recordID)
		}
		*requestFailed = true
		*firstErr = fmt.Errorf("(MID_26062706) no chunks for record_id=%d", recordID)
		phaseBSpan.SetStatus(codes.Error, (*firstErr).Error())
		return
	}

	if s.Logger != nil {
		s.Logger.Info("chunk batch: starting per-chunk batching",
			"record_id", recordID,
			"num_processors", len(batchProcessors),
			"num_chunks", len(chunks),
		)
	}

	// --- Init each processor ---
	var batchFirstErr error
	// Only processors whose init succeeded are scheduled or finalized. A failed
	// init leaves the processor's per-record state unset, so running it would
	// call the LLM with no prompt and finalize a record it never loaded.
	initOK := make([]ChunkBatchProcessor, 0, len(batchProcessors))

	for _, bp := range batchProcessors {
		if !s.admitDocumentStage(ctx, recordID) {
			*requestStopped = true
			return
		}
		processorName := processorLogName(bp.(Processor))
		s.persistProcessorRuntimeStatus(ctx, recordID, processorName, "active", "")
		s.persistPipelineStatus(ctx, recordID, "running", processorName, nil)
		if isCtxStopped(ctx) {
			*requestStopped = true
			phaseBSpan.SetStatus(codes.Error, "stopped")
			s.persistProcessorRuntimeStatus(ctx, recordID, processorName, "stopped", "")
			return
		}
		recCtx := s.withProcessorSteps(withLLMRecordID(withProcessorLLMRunID(ctx, processorName), recordID), recordID, processorName)
		if _, ok := bp.(PostProcessIndexer); ok {
			recCtx = context.WithValue(recCtx, pendingPostProcessKey{}, processorName)
		}
		initStart := time.Now()
		initErr := bp.InitChunkBatch(recCtx, recordID, chunks, docCtx)
		recordProcessorStep(recCtx, "0_initialize", initStart, initErr, map[string]int{"num_chunks": len(chunks)})
		if err := initErr; err != nil {
			s.persistProcessorRuntimeStatus(ctx, recordID, processorName, "failed", "")
			if s.Logger != nil {
				s.Logger.Error("chunk batch: init failed",
					"record_id", recordID,
					"processor", bp.Name(),
					"error", err,
				)
			}
			if batchFirstErr == nil {
				batchFirstErr = fmt.Errorf("(MID_26062707) %s init: %w", bp.Name(), err)
			}
			continue
		}
		initOK = append(initOK, bp)
	}

	if len(initOK) == 0 {
		*requestFailed = true
		*firstErr = batchFirstErr
		phaseBSpan.SetStatus(codes.Error, batchFirstErr.Error())
		return
	}

	if s.Logger != nil {
		s.Logger.Info("chunk batch: scheduling three-phase cache-optimized run",
			"record_id", recordID,
			"num_processors", len(initOK),
			"num_chunks", len(chunks),
		)
	}
	chunkFailures, schedErr := s.scheduleChunkBatch(ctx, initOK, chunks, recordID)
	if schedErr != nil {
		if errors.Is(schedErr, ErrPipelineStopped) {
			*requestStopped = true
			phaseBSpan.SetStatus(codes.Error, "stopped")
			return
		}
		if batchFirstErr == nil {
			batchFirstErr = schedErr
		}
	}

	// --- Finalize each processor ---
	for _, bp := range initOK {
		if !s.admitDocumentStage(ctx, recordID) {
			*requestStopped = true
			return
		}
		processorName := processorLogName(bp.(Processor))
		if isCtxStopped(ctx) {
			*requestStopped = true
			phaseBSpan.SetStatus(codes.Error, "stopped")
			s.persistProcessorRuntimeStatus(ctx, recordID, processorName, "stopped", "")
			return
		}
		recCtx := s.withProcessorSteps(withLLMRecordID(withProcessorLLMRunID(ctx, processorName), recordID), recordID, processorName)
		if _, ok := bp.(PostProcessIndexer); ok {
			recCtx = context.WithValue(recCtx, pendingPostProcessKey{}, processorName)
		}
		recCtx, flushEmbeddings := withAuxiliaryEmbeddingStats(recCtx)
		finalizeStart := time.Now()
		finalizeErr := bp.FinalizeChunkBatch(recCtx)
		flushEmbeddings()
		recordProcessorStep(recCtx, "5_finalize", finalizeStart, finalizeErr, nil)
		if err := finalizeErr; err != nil {
			if errors.Is(err, ErrPipelineStopped) {
				*requestStopped = true
				s.persistProcessorRuntimeStatus(ctx, recordID, processorName, "stopped", "")
				return
			}
			s.persistProcessorRuntimeStatus(ctx, recordID, processorName, "failed", "")
			if s.Logger != nil {
				if shutdownInterrupted(ctx, err) {
					s.Logger.Info("chunk batch: finalize interrupted by shutdown (ChenWeb#13)", "record_id", recordID, "processor", bp.Name())
				} else {
					s.Logger.Error("chunk batch: finalize failed (ChenWeb#13)",
						"record_id", recordID,
						"processor", bp.Name(),
						"error", err,
					)
				}
			}
			if batchFirstErr == nil {
				batchFirstErr = fmt.Errorf("(MID_26062709) %s finalize: %w", bp.Name(), err)
			}
			continue
		}
		if chunkErr := chunkFailures[bp.Name()]; chunkErr != nil {
			s.persistProcessorRuntimeStatus(ctx, recordID, processorName, "failed", chunkErr.Error())
			continue
		}
		if _, ok := bp.(PostProcessIndexer); !ok {
			s.persistProcessorRuntimeStatus(ctx, recordID, processorName, "success", "")
		}
	}

	if batchFirstErr != nil {
		*requestFailed = true
		*firstErr = batchFirstErr
		phaseBSpan.SetStatus(codes.Error, batchFirstErr.Error())
	} else {
		phaseBSpan.SetStatus(codes.Ok, "")
	}
}

// scheduleChunkBatch runs the four-phase DeepSeek cache schedule over already
// initialised batch processors: (1a) fire the seed processor's first chunk to
// prime the prompt-level cache, (1b) wait LLM_CALL_STAGGER, (1c) fire the
// seed's remaining chunks concurrently (prompt prefix now cached), (2) wait
// LLM_CALL_STAGGER for chunk+prompt prefixes to persist, (3) fire all remaining
// (processor x chunk) calls concurrently, bounded by MAX_DOC_PROCESSOR_TASKS.
// Mirrors the doc-reviewers' runReviewTasksForPromptCache.
// Returns the first ProcessChunk error, or ErrPipelineStopped on cancel.
func (s *ControlService) scheduleChunkBatch(
	ctx context.Context,
	batchProcessors []ChunkBatchProcessor,
	chunks []Chunk,
	recordID int64,
) (map[string]error, error) {
	if len(batchProcessors) == 0 || len(chunks) == 0 {
		return nil, nil
	}
	ordered := orderBatchProcessorsSeedFirst(batchProcessors)
	seed := ordered[0]

	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		firstErr error
	)
	failures := make(map[string]error)
	type chunkStep struct {
		processor ChunkBatchProcessor
		started   time.Time
		ended     time.Time
		count     int
		failed    int
	}
	chunkSteps := make(map[string]*chunkStep)
	observations := make(map[string]*processorObservation)
	for _, bp := range batchProcessors {
		name := bp.Name()
		if processor, ok := bp.(Processor); ok {
			name = processorLogName(processor)
		}
		observations[name] = &processorObservation{}
	}
	defer func() {
		for name, tracker := range observations {
			tracker.flush(s.withProcessorSteps(ctx, recordID, name))
		}
		for name, step := range chunkSteps {
			counts := map[string]int{"num_chunks": step.count, "num_failed": step.failed}
			switch p := step.processor.(type) {
			case *MetricsProcessor:
				p.batchMu.Lock()
				counts["num_failed"] += p.batchFailedChunks
				if p.simple {
					counts["num_candidates"] = len(p.batchSimple.rows)
				} else {
					counts["num_candidates"] = len(p.batchMentions)
				}
				p.batchMu.Unlock()
			case *ProductsProcessor:
				p.batchMu.Lock()
				counts["num_failed"] += p.batchMergedFailures
				if p.MergedPass {
					counts["num_candidates"] = len(p.batchMergedRows)
				} else {
					counts["num_candidates"] = len(p.batchMentions)
				}
				p.batchMu.Unlock()
			case *SceneBlocksProcessor:
				p.batchMu.Lock()
				counts["num_candidates"] = len(p.batchMentions)
				p.batchMu.Unlock()
			case *GenerateSummariesProcessor:
				p.batchMu.Lock()
				counts["num_summaries"] = len(p.batchLeaves)
				p.batchMu.Unlock()
			case *GenerateTopicsProcessor:
				p.batchMu.Lock()
				n := len(p.batchTopics)
				for _, part := range p.topicsByChunk {
					n += len(part)
				}
				counts["num_topics"] = n
				p.batchMu.Unlock()
			case *ReferencesProcessor:
				p.mu.Lock()
				counts["num_candidates"] = len(p.mentions)
				p.mu.Unlock()
			case *MetricDefinitionsProcessor:
				p.mu.Lock()
				counts["num_candidates"] = len(p.mentions)
				p.mu.Unlock()
			case *TestMethodsProcessor:
				p.mu.Lock()
				counts["num_candidates"] = len(p.batchMentions)
				p.mu.Unlock()
			case *EntityProcessor:
				p.batchMu.Lock()
				numEntities := 0
				for _, result := range p.batchResults {
					if result.Failed {
						counts["num_failed"]++
					}
					numEntities += len(result.Entities)
				}
				counts["num_candidates"] = numEntities
				p.batchMu.Unlock()
			case *RelationProcessor:
				p.batchMu.Lock()
				counts["num_candidates"] = len(p.batchRelations)
				p.batchMu.Unlock()
				tracker := observations[name]
				tracker.mu.Lock()
				if observation := tracker.steps["2_extract_relations"]; observation != nil {
					counts["num_failed"] += observation.counts["num_failed"]
				}
				tracker.mu.Unlock()
			case *InventoryItemsProcessor:
				p.batchMu.Lock()
				count := 0
				for _, result := range p.batchResults {
					if result.failed {
						counts["num_failed"]++
					}
					count += len(result.items)
				}
				counts["num_candidates"] = count
				p.batchMu.Unlock()
			}
			var stepErr error
			if counts["num_failed"] > 0 || ctx.Err() != nil {
				stepErr = context.Canceled
			}
			recordProcessorStepBetween(s.withProcessorSteps(ctx, recordID, name), "1_process_chunks", step.started, step.ended, stepErr, counts)
		}
	}()
	record := func(processor string, err error) {
		mu.Lock()
		if firstErr == nil {
			firstErr = err
		}
		if processor != "" && failures[processor] == nil {
			failures[processor] = err
		}
		mu.Unlock()
	}
	runOne := func(bp ChunkBatchProcessor, chunkIdx int) {
		if isCtxStopped(ctx) {
			record("", ErrPipelineStopped)
			return
		}
		name := bp.Name()
		if p, ok := bp.(Processor); ok {
			name = processorLogName(p) // the key InitChunkBatch's llm_run_id was allocated under
		}
		recCtx := s.withProcessorSteps(withLLMRecordID(withProcessorLLMRunID(ctx, name), recordID), recordID, name)
		recCtx = context.WithValue(recCtx, processorObservationKey{}, observations[name])
		if _, ok := bp.(PostProcessIndexer); ok {
			recCtx = context.WithValue(recCtx, pendingPostProcessKey{}, name)
		}
		mu.Lock()
		step := chunkSteps[name]
		if step == nil {
			step = &chunkStep{processor: bp, started: time.Now()}
			chunkSteps[name] = step
		}
		mu.Unlock()
		recCtx, flushEmbeddings := withAuxiliaryEmbeddingStats(recCtx)
		chunkErr := bp.ProcessChunk(recCtx, chunkIdx)
		flushEmbeddings()
		mu.Lock()
		step.count++
		step.ended = time.Now()
		if chunkErr != nil {
			step.failed++
		}
		mu.Unlock()
		if err := chunkErr; err != nil {
			if errors.Is(err, ErrPipelineStopped) {
				record("", ErrPipelineStopped)
				return
			}
			record(bp.Name(), fmt.Errorf("(MID_26062708) %s chunk %d: %w", bp.Name(), chunkIdx, err))
		}
	}

	// Phase 1a: seed the first chunk only to prime the prompt-level cache.
	seedDone := make(chan struct{})
	wg.Add(1)
	go func() { defer wg.Done(); defer close(seedDone); runOne(seed, 0) }()
	if p, ok := seed.(interface{ WarmPromptBeforeRemainingChunks() bool }); ok && p.WarmPromptBeforeRemainingChunks() && len(chunks) > 1 {
		select {
		case <-seedDone:
		case <-ctx.Done():
			wg.Wait()
			return nil, ErrPipelineStopped
		}
	}

	// Phase 1b: wait for the prompt prefix to be cached. Skipped when there
	// are no subsequent LLM calls (single chunk, single processor).
	if len(chunks) > 1 || len(ordered) > 1 {
		if stagger := llmCallStagger(); stagger > 0 {
			select {
			case <-time.After(stagger):
			case <-ctx.Done():
				wg.Wait()
				return nil, ErrPipelineStopped
			}
		}
	}

	// Phase 1c: seed remaining chunks concurrently; prompt prefix is now cached.
	for chunkIdx := 1; chunkIdx < len(chunks); chunkIdx++ {
		wg.Add(1)
		go func(idx int) { defer wg.Done(); runOne(seed, idx) }(chunkIdx)
	}

	// Phase 2: stagger while the seed keeps running.
	if len(ordered) > 1 {
		if stagger := llmCallStagger(); stagger > 0 {
			select {
			case <-time.After(stagger):
			case <-ctx.Done():
				wg.Wait()
				return nil, ErrPipelineStopped
			}
		}
	}

	// Warm task-first prompts that cannot reuse the seed processor's chunk prefix.
	// Wait for the first calls to finish and their prefixes to persist before fan-out.
	warmed := make(map[int]bool)
	var warmWG sync.WaitGroup
	if len(chunks) > 1 {
		for pi := 1; pi < len(ordered); pi++ {
			p, ok := ordered[pi].(interface{ WarmPromptBeforeRemainingChunks() bool })
			if !ok || !p.WarmPromptBeforeRemainingChunks() {
				continue
			}
			warmed[pi] = true
			warmWG.Add(1)
			go func(bp ChunkBatchProcessor) { defer warmWG.Done(); runOne(bp, 0) }(ordered[pi])
		}
	}
	if len(warmed) > 0 {
		warmWG.Wait()
		if stagger := llmCallStagger(); stagger > 0 {
			select {
			case <-time.After(stagger):
			case <-ctx.Done():
				wg.Wait()
				return nil, ErrPipelineStopped
			}
		}
	}

	// Phase 3: remaining (processor x chunk) concurrently, bounded.
	// Chunk-major spawn order (chunks outer, processors inner) ensures
	// goroutines from different processors interleave. A processor-major
	// order would let the first processor's goroutines consume all
	// semaphore slots, serializing the effective execution per-processor
	// and evicting cached chunk prefixes before later processors use them.
	if len(ordered) > 1 {
		sem := make(chan struct{}, maxDocProcessorTasks(10))
		for chunkIdx := 0; chunkIdx < len(chunks); chunkIdx++ {
			for pi := 1; pi < len(ordered); pi++ {
				if chunkIdx == 0 && warmed[pi] {
					continue
				}
				wg.Add(1)
				go func(bp ChunkBatchProcessor, idx int) {
					defer wg.Done()
					select {
					case sem <- struct{}{}:
					case <-ctx.Done():
						record("", ErrPipelineStopped)
						return
					}
					defer func() { <-sem }()
					runOne(bp, idx)
				}(ordered[pi], chunkIdx)
			}
		}
	}

	wg.Wait()
	return failures, firstErr
}

// runPhaseBProcessors selects the Phase B execution strategy:
// per-chunk batching when all processors support it, legacy concurrent mode otherwise.
func (s *ControlService) runPhaseBProcessors(
	ctx context.Context,
	payload []byte,
	processors []Processor,
	recordID int64,
	requestFailed, requestStopped *bool,
	firstErr *error,
	summaries *[]procResult,
) {
	phaseA, phaseB := splitProcessorsByPhase(processors)
	part := partitionBatchProcessors(phaseB)

	// Only zero batch-capable processors: run everything legacy.
	if len(part.batch) == 0 {
		s.runProcessorsTwoPhase(ctx, payload, processors, recordID,
			requestFailed, requestStopped, firstErr, summaries)
		return
	}

	phaseACtx, phaseASpan := startPhaseSpan(ctx, "A", recordID, phaseA)
	for _, p := range phaseA {
		if p == nil {
			continue
		}
		if isCtxStopped(ctx) {
			*requestStopped = true
			phaseASpan.End()
			return
		}
		s.runSingleProcessor(phaseACtx, payload, p, recordID, requestFailed, firstErr, summaries)
		if !*requestFailed && canonicalOperationName(p.Name()) == "static_analyzer" {
			clearBlockBufferInContext(ctx)
		}
		if *requestFailed && isCtxStopped(ctx) {
			*requestFailed = false
			*firstErr = nil
			*requestStopped = true
			phaseASpan.End()
			return
		}
	}
	phaseASpan.End()
	if isCtxStopped(ctx) {
		*requestStopped = true
		return
	}

	if s.Logger != nil {
		s.Logger.Info("using per-chunk batch coordinator",
			"record_id", recordID,
		)
	}

	var (
		wg              sync.WaitGroup
		legacyFailed    bool
		legacyStopped   bool
		legacyErr       error
		legacySummaries []procResult
	)

	// Unsupported processors run legacy-concurrent alongside the batch path.
	if len(part.unsupported) > 0 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.runProcessorsPhaseBOnly(ctx, payload, part.unsupported, recordID,
				&legacyFailed, &legacyStopped, &legacyErr, &legacySummaries)
		}()
	}

	s.runProcessorsChunkBatched(ctx, payload, phaseB, recordID,
		requestFailed, requestStopped, firstErr, summaries)

	wg.Wait()

	if legacyFailed {
		*requestFailed = true
		if *firstErr == nil {
			*firstErr = legacyErr
		}
	}
	if legacyStopped {
		*requestStopped = true
	}
	if summaries != nil {
		*summaries = append(*summaries, legacySummaries...)
	}
}

// runProcessorsPhaseBOnly fans out the given processors concurrently (no Phase A),
// used to run batch-unsupported processors alongside the chunk-batch coordinator.
func (s *ControlService) runProcessorsPhaseBOnly(
	ctx context.Context, payload []byte, phaseB []Processor,
	recordID int64, requestFailed, requestStopped *bool, firstErr *error,
	summaries *[]procResult,
) {
	if len(phaseB) == 0 {
		return
	}
	results := make([]procResult, len(phaseB))
	var wg sync.WaitGroup
	for i, p := range phaseB {
		wg.Add(1)
		go func(i int, p Processor) {
			defer wg.Done()
			defer func() {
				if r := recover(); r != nil {
					results[i] = procResult{failed: true, err: fmt.Errorf("(MID_26062740) processor %q panicked: %v", p.Name(), r)}
				}
			}()
			results[i] = s.runSingleProcessorCollect(ctx, payload, p, recordID)
		}(i, p)
	}
	wg.Wait()
	if summaries != nil {
		*summaries = append(*summaries, results...)
	}
	for _, r := range results {
		if r.failed {
			*requestFailed = true
			if *firstErr == nil {
				*firstErr = r.err
			}
		}
		if r.stopped {
			*requestStopped = true
		}
	}
}

// loadChunksFromBufferOrArtifact reads chunks from the context buffer if
// available, or loads from the artifact file.
func loadChunksFromBufferOrArtifact(
	ctx context.Context,
	rec DocMetadataInputRecord,
	lines []Line,
	recordID int64,
) ([]Chunk, error) {
	if buf := ChunkBufferFromContext(ctx); buf != nil && len(buf.Chunks) > 0 {
		return buf.Chunks, nil
	}
	artifactBase := buildChunkArtifactBaseName(rec.StagingFilename, rec.ParserName)
	artDir := strings.TrimSpace(os.Getenv("ARTIFACT_DIR"))
	return loadChunksFromArtifactFile(artDir, recordID, artifactBase+".chunks", lines)
}

// recordError records an error on an OpenTelemetry span.
func recordError(span trace.Span, err error) {
	if span != nil && err != nil {
		span.SetAttributes(attribute.String("error.message", err.Error()))
		span.SetStatus(codes.Error, err.Error())
	}
}

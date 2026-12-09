package docprocessing

import (
	"bufio"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/chendingplano/deepdoc/server/api/llmrun"
	"github.com/chendingplano/deepdoc/server/api/ontology/policyaudit"
	"github.com/chendingplano/deepdoc/server/api/ontology/semrules"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	llmclients "github.com/chendingplano/shared/go/api/llm"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

type Processor interface {
	Name() string
	HandleEvent(ctx context.Context, payload []byte) error
}

type logNamedProcessor interface {
	LogName() string
}

type ControlService struct {
	Processors        []Processor
	DefaultProcessors []string  // selected for events without an explicit processor override
	BlockingProcessor Processor // always runs before Processors, regardless of requested operations
	// Production processors hold mutable batch state and LLM clients. Build a
	// separate graph per admitted run; Processors remains the configured catalog.
	newRunProcessors    func() ([]Processor, Processor, error)
	runtimeHealthMu     sync.Mutex
	runtimeFault        error
	runtimeFaultVersion uint64
	Logger              ApiTypes.JimoLogger
	InputStore          DocMetadataStore
	EventStore          EventStore
	StopStore           StopRequestStore
	RunStore            DocProcessRunStore
	PlanStore           DocProcessPlanStore
	FacetStore          DocFacetStore
	// Facets persists tier-1/tier-2 facet observations (spec 2026072901
	// S16.1 "Facet tiers 1-2"). Deliberately independent of Resolver.Facets:
	// Resolver is nil whenever the tier-3 LLM classifier isn't configured
	// (buildProductionResolver, runtime.go -- degrades to nil on missing
	// model config/prompt), and tier 1 must not be accidentally gated
	// behind tier 3's configuration -- that would invert DR4's "cheapest
	// first" economics, coupling the free tier to the LLM tier's
	// availability.
	Facets FacetObservationStore
	// RoutingClearances/RoutingAlarms/PolicyAudit are E3's clearance-aware
	// enforcement seams. All three are optional (nil-safe): a nil
	// RoutingClearances means every suppressive routing decision stays
	// shadow-only (fail closed, never enforced); a nil RoutingAlarms/
	// PolicyAudit simply skips persistence of alarms/events.
	RoutingClearances RoutingClearanceChecker
	RoutingAlarms     RoutingAlarmWriter
	PolicyAudit       policyaudit.Writer
	// Resolver is the optional two-pass applicability resolver (P5 spec
	// section 7). When non-nil, handleEvent calls ResolveExtractionFacts
	// after resolveProductionPlanFacts to enrich the fact set with
	// tier-3 classifier observations before pipeline binding and processor
	// gate evaluation. When nil, behavior is unchanged (base facts only).
	Resolver *ApplicabilityResolver
	// TaskPolicy is the engine's peak-hour control: when tasks may start and
	// what an active task does at a peak boundary (task_engine_policy.go).
	// The zero value disables it.
	TaskPolicy taskEnginePolicy
	Now        func() time.Time
	// NextLLMRunID allocates each processor invocation's llm_run_id; nil uses llmrun.Next.
	NextLLMRunID func(context.Context) int64

	DocProcessorMode       string
	MaxDocProcessPipelines int
	pipelineSlots          chan struct{}
	pipelineSlotsMax       int
	pipelineSlotsMu        sync.Mutex

	// inFlightPipelines tracks the detached goroutines HandleJetStreamEvent
	// dispatches (it returns before the pipeline runs, so message-handler
	// completion alone doesn't reflect pipeline completion). Shutdown code
	// should wait on this via WaitForInFlightPipelines before closing the
	// DB pool the pipelines still write to.
	inFlightPipelines sync.WaitGroup
	activePipelines   atomic.Int64
	// LeaseDB enables cross-process work exclusion in production.
	LeaseDB *sql.DB
}

// WaitForInFlightPipelines blocks until every pipeline dispatched via
// HandleJetStreamEvent has finished, or grace elapses, whichever comes
// first. Returns true if everything drained within the grace period.
func (s *ControlService) WaitForInFlightPipelines(grace time.Duration) bool {
	done := make(chan struct{})
	go func() {
		s.inFlightPipelines.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-time.After(grace):
		return false
	}
}

func (s *ControlService) HandleEvent(ctx context.Context, payload []byte) {
	s.handleEvent(ctx, payload)
}

// RunEvent processes a payload synchronously through the production event path.
// It is the embeddable counterpart to HandleEvent for callers that need the
// resulting error rather than fire-and-forget behavior.
func (s *ControlService) RunEvent(ctx context.Context, payload []byte) error {
	return s.handleEvent(ctx, payload)
}

// InFlightPipelines includes queued slot acquisition and intentional off-peak waits.
func (s *ControlService) InFlightPipelines() int64 { return s.activePipelines.Load() }

// HandleJetStreamEvent preserves the asynchronous API for embedded callers.
// Production subscriptions use HandleJetStreamEventSync so ACK follows completion.
func (s *ControlService) HandleJetStreamEvent(ctx context.Context, subject string, payload []byte) error {
	s.activePipelines.Add(1)
	release, err := s.acquirePipelineSlot(ctx)
	if err != nil {
		s.activePipelines.Add(-1)
		return err
	}
	admitted := newPipelineSlotLease(s.acquirePipelineSlot, release)
	s.inFlightPipelines.Go(func() {
		defer s.activePipelines.Add(-1)
		_ = s.processJetStreamEvent(ctx, subject, payload, admitted)
	})
	return nil
}

func (s *ControlService) HandleJetStreamEventSync(ctx context.Context, subject string, payload []byte) error {
	s.activePipelines.Add(1)
	defer s.activePipelines.Add(-1)
	return s.processJetStreamEvent(ctx, subject, payload, nil)
}

func (s *ControlService) processJetStreamEvent(ctx context.Context, subject string, payload []byte, admitted *pipelineSlotLease) (procErr error) {
	if admitted != nil {
		defer admitted.Release()
	}
	eventID := ""
	if s.EventStore != nil {
		id, err := s.insertReceivedEvent(ctx, subject, payload)
		if err != nil {
			return fmt.Errorf("persist received event: %w", err)
		}
		eventID = id
	}
	lease := admitted
	if lease == nil {
		releaseSlot, err := s.acquirePipelineSlot(ctx)
		if err != nil {
			return err
		}
		lease = newPipelineSlotLease(s.acquirePipelineSlot, releaseSlot)
		defer lease.Release()
	}
	procStart := s.now()
	if s.EventStore != nil && eventID != "" {
		defer func() {
			if err := s.EventStore.UpsertConsumedStatus(context.Background(), eventID, procStart, time.Since(procStart).Milliseconds(), procErr); err != nil && s.Logger != nil {
				s.Logger.Error("failed upserting kb.events consumed status", "event_id", eventID, "error", err)
			}
		}()
	}
	procCtx := withPipelineSlotLease(withEventID(ctx, eventID), lease)
	if scope, err := explicitRunScope(payload); err != nil {
		return err
	} else if scope != "" && scope != RunScopeForce {
		// The start handler acquires a slot for each record itself.
		lease.Release()
		return s.HandleStartDocProcessingEvent(procCtx, payload)
	}
	if strings.TrimSpace(subject) == DefaultEventSubject {
		return s.handleDefaultSubjectEvent(procCtx, payload)
	}
	if evt, err := ParseLineFileGeneratedEvent(payload); err == nil {
		var end func(error)
		procCtx, end = s.startPipelineTrace(procCtx, subject, eventID, evt)
		defer func() { end(procErr) }()
	}
	return s.handleEvent(procCtx, payload)
}

const (
	DocProcessorModeAuto = "auto"
	DocProcessorModeDev  = "dev"
)

func DocProcessorModeFromEnv() (string, error) {
	return normalizeDocProcessorMode(os.Getenv("DOC_PROCESSOR_MODE"))
}

func normalizeDocProcessorMode(raw string) (string, error) {
	mode := strings.ToLower(strings.TrimSpace(raw))
	if mode == "" {
		return DocProcessorModeAuto, nil
	}
	switch mode {
	case DocProcessorModeAuto, DocProcessorModeDev:
		return mode, nil
	default:
		return "", fmt.Errorf("invalid DOC_PROCESSOR_MODE %q; allowed values are %q and %q", raw, DocProcessorModeAuto, DocProcessorModeDev)
	}
}

func (s *ControlService) docProcessorMode() (string, error) {
	if strings.TrimSpace(s.DocProcessorMode) != "" {
		return normalizeDocProcessorMode(s.DocProcessorMode)
	}
	return DocProcessorModeFromEnv()
}

func (s *ControlService) handleDefaultSubjectEvent(ctx context.Context, payload []byte) error {
	mode, err := s.docProcessorMode()
	if err != nil {
		if s.Logger != nil {
			s.Logger.Error("invalid doc processor mode", "error", err)
		}
		return err
	}
	switch mode {
	case DocProcessorModeAuto:
		// The failed, unfinished and unfinished_failed scopes select processors per
		// record, which lives in HandleStartDocProcessingEvent. handleEvent would
		// run every requested processor, including the ones that already succeeded.
		scope, err := explicitRunScope(payload)
		if err != nil {
			return err
		}
		if scope != "" && scope != RunScopeForce {
			return s.HandleStartDocProcessingEvent(ctx, payload)
		}
		return s.handleEvent(ctx, payload)
	case DocProcessorModeDev:
		return s.HandleStartDocProcessingEvent(ctx, payload)
	default:
		return fmt.Errorf("invalid doc processor mode %q", mode)
	}
}

type parsedInputRecordLister interface {
	ListParsedInputRecords(ctx context.Context) ([]DocMetadataInputRecord, error)
}

type failedDocProcessorRecordLister interface {
	ListRecordsWithFailedDocProcessors(ctx context.Context) ([]DocMetadataInputRecord, error)
}

func (s *ControlService) HandleStartDocProcessingEvent(ctx context.Context, payload []byte) error {
	cmd, err := ParseStartDocProcessingEvent(payload)
	if err != nil {
		if s.Logger != nil {
			s.Logger.Error("doc processor failed parsing start command", "error", err)
		}
		return err
	}
	// The start command is the user's run: refuse it up front when it carries no
	// user_id, so nothing (record resolution, routing, LLM calls) runs unattributed.
	// Tag ctx so the calls made here are attributed to the same user.
	userID := strings.TrimSpace(cmd.UserID)
	if userID == "" {
		if s.RoutingAlarms != nil {
			alarmErr := s.RoutingAlarms.WriteAlarm(ctx, RoutingAlarm{
				Kind:     RoutingAlarmKindMissingUserID,
				Severity: RoutingAlarmSeverityError,
				Message:  "start doc-processing event carries no user_id; refusing to run (billing attribution would be lost)",
			})
			if alarmErr != nil && s.Logger != nil {
				s.Logger.Warn("failed writing missing-user-id alarm", "error", alarmErr)
			}
		}
		if s.Logger != nil {
			s.Logger.Error("doc processor refusing start command: event carries no user_id")
		}
		return errors.New("(MID_26111201) start doc-processing event carries no user_id; refusing to run")
	}
	ctx = withLLMUserID(ctx, userID)
	records, err := s.resolveStartDocProcessingRecords(ctx, cmd)
	if err != nil {
		return err
	}
	var (
		firstErr error
		mu       sync.Mutex
		wg       sync.WaitGroup
	)

	// Use a detached context so goroutines waiting for a pipeline slot
	// don't time out when the parent context has a short deadline.
	slotCtx := context.WithoutCancel(ctx)

	for _, rec := range records {
		// Archives contain documents; they have no parser result of their own.
		if strings.EqualFold(strings.TrimSpace(rec.InputDocType), "zip") {
			if s.Logger != nil {
				s.Logger.Info("archive container skipped (ChenWeb#83) (MID-20261201-17)", "record_id", rec.ID)
			}
			continue
		}
		if s.LeaseDB != nil {
			if err := SaveInitialPipelinePlan(ctx, s.LeaseDB, rec.ID, cmd.DocProcessors); err != nil {
				return err
			}
		}
		ops := append([]string(nil), cmd.DocProcessors...)
		scoped := false
		switch cmd.RunScope {
		case RunScopeFailed, RunScopeUnfinished, RunScopeUnfinishedFailed:
			scoped = true
			ops = scopedRunProcessorNames(cmd.DocProcessors, s.configuredProcessorNames(), rec.StatusRaw, cmd.RunScope)
		case RunScopeForce:
			// Force runs the requested processors as selected, after clearing them.
		default:
			if len(ops) == 0 && cmd.FailedProcOnly {
				ops = failedDocProcessorNames(rec.StatusRaw)
			} else if cmd.FailedProcOnly {
				ops = intersectProcessorNames(ops, failedDocProcessorNames(rec.StatusRaw))
			}
			scoped = cmd.FailedProcOnly
		}
		if scoped && len(ops) == 0 {
			if s.Logger != nil {
				s.Logger.Info("doc processor skipped record, no processors match the run scope",
					"record_id", rec.ID,
					"run_scope", cmd.RunScope,
					"requested_processors", cmd.DocProcessors,
				)
			}
			continue
		}
		startReason := strings.TrimSpace(cmd.StartReason)
		if startReason == "" {
			if cmd.RunScope != "" {
				startReason = "manual_run"
			} else {
				startReason = "manual"
			}
		}
		eventPayload, err := buildLineFileGeneratedPayload(rec.ID, cmd.Filename, ops, cmd.UserID, cmd.AllowRemoteDoc, cmd.RunScope, startReason)
		if err == nil {
			eventPayload, err = llmrun.Inherit(payload, eventPayload)
		}
		if err != nil {
			mu.Lock()
			if firstErr == nil {
				firstErr = err
			}
			mu.Unlock()
			continue
		}

		// Launch each document's pipeline in its own goroutine, limited by
		// MaxDocProcessPipelines via the semaphore returned by acquirePipelineSlot.
		wg.Add(1)
		go func() {
			defer wg.Done()

			releaseSlot, slotErr := s.acquirePipelineSlot(slotCtx)
			if slotErr != nil {
				mu.Lock()
				if firstErr == nil {
					firstErr = slotErr
				}
				mu.Unlock()
				return
			}
			lease := newPipelineSlotLease(s.acquirePipelineSlot, releaseSlot)
			defer lease.Release()

			if err := s.handleEvent(withPipelineSlotLease(ctx, lease), eventPayload); err != nil {
				mu.Lock()
				if firstErr == nil {
					firstErr = err
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return firstErr
}

func (s *ControlService) resolveStartDocProcessingRecords(ctx context.Context, cmd StartDocProcessingEvent) ([]DocMetadataInputRecord, error) {
	switch cmd.All {
	case "parsed":
		lister, ok := s.InputStore.(parsedInputRecordLister)
		if !ok {
			return nil, errors.New("input store does not support listing parsed records")
		}
		return lister.ListParsedInputRecords(ctx)
	case "failed-procs", "with-failed-procs":
		lister, ok := s.InputStore.(failedDocProcessorRecordLister)
		if !ok {
			return nil, errors.New("input store does not support listing records with failed doc processors")
		}
		return lister.ListRecordsWithFailedDocProcessors(ctx)
	}
	records := make([]DocMetadataInputRecord, 0, len(cmd.RecordIDs))
	for _, id := range cmd.RecordIDs {
		rec := DocMetadataInputRecord{ID: id}
		if s.InputStore != nil {
			loaded, err := s.InputStore.GetInputRecord(ctx, id)
			if err != nil {
				return nil, fmt.Errorf("load kb.inputs record %d: %w", id, err)
			}
			rec = loaded
		}
		records = append(records, rec)
	}
	return records, nil
}

func buildLineFileGeneratedPayload(recordID int64, filename string, operations []string, userID string, allowRemoteDoc bool, runScope string, startReason string) ([]byte, error) {
	body := map[string]any{"record_id": strconv.FormatInt(recordID, 10)}
	if strings.TrimSpace(filename) != "" {
		body["filename"] = strings.TrimSpace(filename)
	}
	if len(operations) > 0 {
		body["operation"] = operations
	}
	if runScope != "" {
		body["run_scope"] = runScope
	}
	if strings.TrimSpace(startReason) != "" {
		body["start_reason"] = strings.TrimSpace(startReason)
	}
	if strings.TrimSpace(userID) != "" {
		body["user_id"] = strings.TrimSpace(userID)
	}
	if allowRemoteDoc {
		body["allow_remote_doc"] = true
	}
	return json.Marshal(body)
}

func intersectProcessorNames(requested []string, failed []string) []string {
	failedSet := make(map[string]struct{}, len(failed))
	for _, name := range failed {
		if key := canonicalOperationName(name); key != "" {
			failedSet[key] = struct{}{}
		}
	}
	out := make([]string, 0, len(requested))
	seen := map[string]struct{}{}
	for _, name := range requested {
		key := canonicalOperationName(name)
		if key == "" {
			continue
		}
		if _, ok := failedSet[key]; !ok {
			continue
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, key)
	}
	return out
}

func failedDocProcessorNames(statusRaw string) []string {
	entries := decodeDocMetaStatus(statusRaw)
	out := make([]string, 0, len(entries))
	seen := map[string]struct{}{}
	for _, entry := range entries {
		if statusValue(entry) != "failed" {
			continue
		}
		op := canonicalOperationName(asString(entry["operation"]))
		if !isDocProcessorStatusOperation(op) {
			continue
		}
		if _, ok := seen[op]; ok {
			continue
		}
		seen[op] = struct{}{}
		out = append(out, op)
	}
	return out
}

func (s *ControlService) resetProcessorStatuses(ctx context.Context, recordID int64, processors []Processor) {
	if s.InputStore == nil || recordID <= 0 || len(processors) == 0 {
		return
	}
	names := make([]string, 0, len(processors))
	for _, p := range processors {
		if p == nil {
			continue
		}
		if name := canonicalOperationName(p.Name()); isDocProcessorStatusOperation(name) {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return
	}
	if err := updateInputStatusAtomic(ctx, s.InputStore, recordID, func(current string) (DocMetadataUpdate, error) {
		statusRaw, err := resetRequestedProcessorStatuses(current, names)
		if err != nil {
			return DocMetadataUpdate{}, err
		}
		return DocMetadataUpdate{StatusRaw: statusRaw}, nil
	}); err != nil && s.Logger != nil {
		s.Logger.Error("failed resetting selected doc processor statuses", "record_id", recordID, "processors", names, "error", err)
	}
}

func resetRequestedProcessorStatuses(raw string, requested []string) (string, error) {
	targets := make(map[string]struct{}, len(requested))
	for _, name := range requested {
		for _, alias := range processorStatusAliases(name) {
			targets[alias] = struct{}{}
		}
	}
	if len(targets) == 0 {
		if strings.TrimSpace(raw) == "" {
			return "[]", nil
		}
		return raw, nil
	}

	entries := decodeDocMetaStatus(raw)
	out := make([]map[string]any, 0, len(entries))
	for _, entry := range entries {
		op := canonicalOperationName(asString(entry["operation"]))
		if _, ok := targets[op]; ok {
			continue
		}
		out = append(out, entry)
	}

	bs, err := json.Marshal(out)
	if err != nil {
		return "", err
	}
	return string(bs), nil
}

func processorStatusAliases(name string) []string {
	key := canonicalOperationName(name)
	switch key {
	case "chunking":
		return []string{"chunking", "chunked", "topic_chunking", "fix_size_chunking"}
	case "static_analyzer":
		return []string{"static_analyzer", "static_analzyer"}
	case "structure_analyzer":
		return []string{"structure_analyzer"}
	case "extract_doc_metadata":
		return []string{"extract_doc_metadata", "extract_metadata"}
	case "generate_scene_blocks":
		return []string{"generate_scene_blocks", "extract_scene_blocks"}
	case "extract_semantic_projections":
		return []string{"extract_semantic_projections", "extract_semantic_projection"}
	case "extract_entity":
		return []string{"extract_entity", "extract_entity_relation"}
	case "extract_relation":
		return []string{"extract_relation", "extract_entity_relation"}
	case "extract_inventory_items":
		return []string{"extract_inventory_items"}
	case "extract_structured_knowledge":
		return []string{"extract_structured_knowledge", "extract_structured_knowledges"}
	default:
		if key == "" {
			return nil
		}
		return []string{key}
	}
}

func primaryProcessorStatusOperation(name string) string {
	switch canonicalOperationName(name) {
	case "chunking":
		return "chunked"
	case "static_analyzer":
		return "static_analyzer"
	case "extract_doc_metadata":
		return "extract_metadata"
	case "generate_scene_blocks":
		return "extract_scene_blocks"
	default:
		return canonicalOperationName(name)
	}
}

func upsertProcessorRuntimeStatus(raw string, now time.Time, processorName string, procStatus string, progress string) (string, error) {
	status := strings.ToLower(strings.TrimSpace(procStatus))
	if status == "" {
		status = "active"
	}
	operation := primaryProcessorStatusOperation(processorName)
	if operation == "" {
		return raw, nil
	}
	aliases := processorStatusAliases(processorName)
	if len(aliases) == 0 {
		aliases = []string{operation}
	}
	aliasSet := make(map[string]struct{}, len(aliases))
	for _, alias := range aliases {
		if key := canonicalOperationName(alias); key != "" {
			aliasSet[key] = struct{}{}
		}
	}

	entry := map[string]any{
		"operation":   operation,
		"start_time":  now.Format(defaultDocMetaStatusTime),
		"proc_status": status,
	}
	if trimmedProgress := strings.TrimSpace(progress); trimmedProgress != "" {
		entry["progress"] = trimmedProgress
	}

	entries := decodeDocMetaStatus(raw)
	replaced := false
	out := make([]map[string]any, 0, len(entries)+1)
	for _, e := range entries {
		if _, ok := aliasSet[canonicalOperationName(asString(e["operation"]))]; !ok {
			out = append(out, e)
			continue
		}
		if !replaced {
			if originalStart := strings.TrimSpace(asString(e["start_time"])); originalStart != "" {
				entry["start_time"] = originalStart
			}
			// The local extractor writes algorithm/count/provenance details before
			// the controller records its terminal outcome. Keep that information,
			// but clear it when starting a new invocation.
			if (operation == "extract_summaries" || operation == "analyze_images") && status != "active" {
				for key, value := range e {
					if _, exists := entry[key]; !exists {
						entry[key] = value
					}
				}
			}
			out = append(out, entry)
			replaced = true
		}
	}
	if !replaced {
		out = append(out, entry)
	}

	bs, err := json.Marshal(out)
	if err != nil {
		return "", err
	}
	return string(bs), nil
}

func statusValue(entry map[string]any) string {
	return strings.ToLower(strings.TrimSpace(firstNonEmptyTrimmed(
		asString(entry["proc_status"]),
		asString(entry["status"]),
	)))
}

func isDocProcessorStatusOperation(op string) bool {
	switch canonicalOperationName(op) {
	case "", "parsed", "parsing", "converted", "converting", "doc_processing", "doc_processor":
		return false
	default:
		return true
	}
}

func (s *ControlService) startPipelineTrace(ctx context.Context, subject string, eventID string, evt LineFileGeneratedEvent) (context.Context, func(error)) {
	ctx, span := startPipelineSpan(ctx, subject, eventID, evt)
	return ctx, func(err error) {
		status := "success"
		if err != nil {
			status = "failed"
		}
		span.SetAttributes(attribute.String("pipeline.status", status))
		endSpanWithStatus(span, status, err)
		span.End()
	}
}

func (s *ControlService) acquirePipelineSlot(ctx context.Context) (func(), error) {
	limit := s.maxDocProcessPipelines()
	if limit <= 0 {
		return func() {}, nil
	}
	s.pipelineSlotsMu.Lock()
	if s.pipelineSlots == nil || s.pipelineSlotsMax != limit {
		s.pipelineSlots = make(chan struct{}, limit)
		s.pipelineSlotsMax = limit
	}
	slots := s.pipelineSlots
	s.pipelineSlotsMu.Unlock()

	select {
	case slots <- struct{}{}:
		return func() { <-slots }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *ControlService) maxDocProcessPipelines() int {
	if s.MaxDocProcessPipelines > 0 {
		return s.MaxDocProcessPipelines
	}
	return MaxDocProcessPipelinesFromEnv()
}

// RunDocProcessorConcurrentFromEnv reports whether Phase B processors run
// concurrently. Defaults to true; set RUN_DOC_PROCESSOR_CONCURRENT=false to
// fall back to the sequential pipeline.
func RunDocProcessorConcurrentFromEnv() bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv("RUN_DOC_PROCESSOR_CONCURRENT")))
	return v != "false"
}

func MaxDocProcessPipelinesFromEnv() int {
	raw := strings.TrimSpace(os.Getenv("MAX_DOC_PROCESS_PIPELINES"))
	if raw == "" {
		return 10
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return 10
	}
	return n
}

func (s *ControlService) handleEvent(ctx context.Context, payload []byte) error {
	requestStart := s.now()
	processors := s.Processors
	blockingProcessor := s.BlockingProcessor
	evt, err := ParseLineFileGeneratedEvent(payload)
	if err != nil {
		if s.Logger != nil {
			s.Logger.Error("doc processor failed parsing event", "error", err)
			s.Logger.Info("finish processing request",
				"record_id", int64(0),
				"proc_status", "failed",
				"ms_used", time.Since(requestStart).Milliseconds(),
			)
		}
		return err
	}
	if s.LeaseDB != nil {
		leaseCtx, cancelLease := context.WithCancel(ctx)
		defer cancelLease()
		release, acquired, err := AcquireDocumentLease(leaseCtx, s.LeaseDB, evt.RecordID, cancelLease)
		if err != nil {
			return err
		}
		if !acquired {
			return ErrDocumentBusy
		}
		defer release()
		ctx = leaseCtx
		if err := s.checkDocumentAdmission(ctx, evt.RecordID, evt.AllowRemoteDoc); err != nil {
			return s.skipUnconfirmedRemote(err)
		}
		// A recovered event may have waited behind a normal event. Recheck after
		// acquiring the lease, before routing or any destructive processor work.
		var marker struct {
			Recovery bool `json:"doc_recovery"`
		}
		_ = json.Unmarshal(payload, &marker)
		if marker.Recovery {
			var eligible bool
			if err := s.LeaseDB.QueryRowContext(ctx, `SELECT doc_origin IN ('local','web') AND parse_state='parsed_success' AND pipeline_state IN ('pending','running') AND processing_mode IN ('auto','auto_offpeak') FROM kb.inputs WHERE id=$1`, evt.RecordID).Scan(&eligible); err != nil {
				return err
			}
			if !eligible {
				return nil
			}
		}
	}
	// Resolve before routing, which may itself make LLM calls. Queued commands
	// carry a stable identity, including a distinct suffix per batch document.
	executionID, err := llmrun.Resolve(ctx, ApiTypes.ProjectDBHandle, llmrun.Key(payload, evt.RecordID))
	if err != nil {
		return err
	}
	if s.LeaseDB != nil && executionID > 0 {
		// Redelivery of the same execution after an ACK was lost must not rerun
		// completed processors. A new manual request has its own execution key.
		var completed bool
		err := s.LeaseDB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM kb.doc_process_runs WHERE record_id=$1 AND llm_run_id=$2 AND status IN ('success','failed','stopped'))`, evt.RecordID, executionID).Scan(&completed)
		if err != nil {
			return err
		}
		if completed {
			return nil
		}
	}
	ctx = withLLMRunID(ctx, executionID)
	// executionID identifies this pipeline run (kb.doc_process_runs.llm_run_id, redelivery);
	// each processor it invokes gets its own llm_run_id (withProcessorLLMRunID).
	nextLLMRunID := s.NextLLMRunID
	if nextLLMRunID == nil {
		nextLLMRunID = llmrun.Next
	}
	ctx = withProcessorLLMRuns(ctx, nextLLMRunID)
	// Tag ctx with the event's user_id as early as possible so every LLM
	// call made anywhere in this run (routing/facets/resolver, not just the
	// processors below) stamps llm_usage_event.user_id -- mirrors withRunID,
	// which does the same for run_id once the run row exists further down.
	// Event generators (jetstreamhandler.PublishEvent for manual triggers,
	// fileconverters.emitLineFileGeneratedEvent for automatic ones) are
	// responsible for supplying a real user_id -- a manual trigger's from the
	// authenticated caller, an automatic one's derived from
	// kb.inputs.user_id -- and are expected to refuse to publish and alarm
	// instead when they can't. This is the last-resort backstop for anything
	// that reaches processing without one anyway (a raw NATS publish
	// bypassing every API guard, a generator bug, an operator mistake):
	// user_id drives llm_usage_event attribution, which is billing-critical,
	// so an event with none is refused rather than silently processed
	// unattributed.
	userID := strings.TrimSpace(evt.UserID)
	if userID == "" {
		if s.RoutingAlarms != nil {
			alarmErr := s.RoutingAlarms.WriteAlarm(ctx, RoutingAlarm{
				Kind:     RoutingAlarmKindMissingUserID,
				Severity: RoutingAlarmSeverityError,
				Message:  fmt.Sprintf("doc-processing event for record_id=%d carries no user_id; refusing to run (billing attribution would be lost)", evt.RecordID),
				RecordID: evt.RecordID,
			})
			if alarmErr != nil && s.Logger != nil {
				s.Logger.Warn("failed writing missing-user-id alarm", "record_id", evt.RecordID, "error", alarmErr)
			}
		}
		if s.Logger != nil {
			s.Logger.Error("doc processor refusing to run: event carries no user_id", "record_id", evt.RecordID)
			s.Logger.Info("finish processing request",
				"record_id", evt.RecordID,
				"proc_status", "failed",
				"ms_used", time.Since(requestStart).Milliseconds(),
			)
		}
		return fmt.Errorf("(MID_26092302) record_id=%d: event carries no user_id; refusing to run", evt.RecordID)
	}
	ctx = withLLMUserID(ctx, userID)
	if s.Logger != nil {
		s.Logger.Info("start processing request",
			"record_id", evt.RecordID,
			"operations", evt.Operations,
		)
	}

	if skipReason := skipReasonLineFileGeneratedEvent(evt); skipReason != "" {
		if s.Logger != nil {
			s.Logger.Info("doc processor skipped event",
				"record_id", evt.RecordID,
				"reason", skipReason,
				"type", evt.Type,
				"status", evt.Status,
				"filename", evt.Filename,
				"operations", evt.Operations,
			)
			s.Logger.Info("finish processing request",
				"record_id", evt.RecordID,
				"proc_status", "skipped",
				"ms_used", time.Since(requestStart).Milliseconds(),
			)
		}
		return nil
	}
	inputRecord, err := s.preflightInputRecord(ctx, evt)
	if err != nil {
		if errors.Is(err, errEmptyLineFileRecorded) {
			return nil
		}
		if errors.Is(err, errArchiveContainer) {
			if s.Logger != nil {
				s.Logger.Info("archive container skipped (ChenWeb#83) (MID-20261201-80)", "record_id", evt.RecordID)
			}
			return nil
		}
		if s.Logger != nil {
			s.Logger.Info("finish processing request",
				"record_id", evt.RecordID,
				"proc_status", "failed",
				"ms_used", time.Since(requestStart).Milliseconds(),
			)
		}
		return errors.New("(MID_26042404) preflight input failed")
	}

	// Origin comes from the persisted record, never the event payload. Mark
	// before routing so classifier, processor, retry and fallback model calls
	// all inherit the same boundary between task instructions and web content.
	if strings.EqualFold(strings.TrimSpace(inputRecord.InputDocOrigin), "web") {
		ctx = llmclients.WithUntrustedDocument(ctx)
	}

	// One cancellation covers the whole task, routing included: a user stop
	// (pollForStop, cause ErrPipelineStopped) or a cross-peak abort (cause
	// errPipelineAborted) interrupts in-flight LLM calls and ends the work.
	ctx, cancelTask := context.WithCancelCause(ctx)
	defer cancelTask(nil) // ensures the polling goroutines exit when the task ends
	if s.StopStore != nil {
		// Clear any stale stop_requested flag left over from a previous run that was
		// killed before the deferred ClearStopRequested could execute. Without this,
		// pollForStop would cancel the new context within 1 s of startup.
		if err := s.StopStore.ClearStopRequested(ctx, evt.RecordID); err != nil && s.Logger != nil {
			s.Logger.Warn("failed to clear stale stop_requested flag at pipeline start", "record_id", evt.RecordID, "error", err)
		}
		go s.pollForStop(ctx, evt.RecordID, cancelTask)
	}
	// Peak-hour control (spec doc-processor-peak-controls): wait until the
	// task's mode permits work, then arm the engine's cross-peak rule.
	peakMode := s.TaskPolicy.modeFor(s.taskPeakMode(ctx, evt.RecordID))
	if err := s.admitTask(ctx, evt.RecordID, peakMode); err != nil {
		if isCtxStopped(ctx) {
			if s.Logger != nil {
				s.Logger.Info("task stopped while waiting for its peak-hour span", "record_id", evt.RecordID, "peak_mode", peakMode)
			}
			s.finishStoppedEarly(ctx, evt.RecordID, requestStart)
			return nil
		}
		return err
	}
	ctx = s.applyCrossPeakRule(ctx, cancelTask, evt.RecordID, peakMode)
	if err := s.checkDocumentAdmission(ctx, evt.RecordID, evt.AllowRemoteDoc); err != nil {
		return s.skipUnconfirmedRemote(err)
	}
	ctx = context.WithValue(ctx, documentStageGateKey{}, documentStageGate{
		allowRemoteDoc: evt.AllowRemoteDoc,
		stop:           cancelTask,
	})
	if s.newRunProcessors != nil {
		processors, blockingProcessor, err = s.newRunProcessors()
		s.recordRuntimeFault(err)
		if err != nil {
			err = fmt.Errorf("(MID-20261106-01) build processors for record_id=%d: %w", evt.RecordID, err)
			if s.Logger != nil {
				s.Logger.Error("failed building document run processors", "record_id", evt.RecordID, "error", err)
			}
			return err
		}
	}
	availableProcessors := processors
	// ADR 2026081001 DR3: the "active policy pointer that can fail to load"
	// failure mode (spec 2026080102 section 11) no longer exists -- bindings/
	// rules are read from the in-process cache loaded at startup, not a
	// per-event policy-store lookup, so resolveProductionPlanFacts no longer
	// has a distinguishable hard-fail error to check for here.
	planFacts, factsErr := s.resolveProductionPlanFacts(ctx, evt)
	if factsErr != nil && s.Logger != nil {
		s.Logger.Warn("failed resolving production plan facts", "record_id", evt.RecordID, "error", factsErr)
	}
	if factsErr != nil {
		planFacts = ProductionPlanFacts{RequestedProcessors: append([]string(nil), evt.Operations...)}
	} else {
		s.persistDocFacets(ctx, evt.RecordID, planFacts)
		// Tier-1 deterministic facets (spec 2026072901 S16.1 "Facet tiers
		// 1-2"): the line file static_analyzer wrote is guaranteed available
		// at this point (this handler runs on LineFileGeneratedEvent), so
		// this can run unconditionally as far as its own inputs go. Gated on
		// s.Facets, not s.Resolver -- tier 1 has no LLM dependency and must
		// not be coupled to whether the tier-3 classifier happens to be
		// configured (s.Resolver is nil whenever buildProductionResolver
		// couldn't construct one, e.g. no classifier model configured in
		// this environment). Independently, facetTier1GatedOff consults an
		// authored kb.pipeline_rules row (target_processor="facet_tier1")
		// so the processor can be individually disabled for debugging,
		// testing, or bug fixing without touching s.Facets/s.Resolver wiring;
		// a gate-resolution error fails open (runs) rather than silently
		// dropping load-bearing facets over a misconfigured rule.
		if s.Facets != nil {
			skipTier1, gateErr := facetTier1GatedOff(semrules.FactSet{})
			if gateErr != nil && s.Logger != nil {
				s.Logger.Warn("facet_tier1 gate resolution failed, running unconditionally", "record_id", evt.RecordID, "error", gateErr)
			}
			if skipTier1 {
				if s.Logger != nil {
					s.Logger.Info("facet_tier1 skipped by processor gate", "record_id", evt.RecordID)
				}
			} else {
				inlineCtx, finishFacet := beginInlineProcessor(s.withProcessorSteps(ctx, evt.RecordID, "facet_tier1"), "facet_tier1")
				computeStart := time.Now()
				tier1, computeErr := ComputeTier1Facets(inlineCtx, s.InputStore, evt.RecordID)
				recordProcessorStep(inlineCtx, "1_compute_facets", computeStart, computeErr, map[string]int{"num_observations": len(tier1)})
				if computeErr != nil {
					if s.Logger != nil {
						s.Logger.Warn("tier-1 facet computation failed, continuing without it", "record_id", evt.RecordID, "error", computeErr)
					}
					finishFacet(computeErr)
				} else {
					attemptKey := resolverAttemptKey(evt)
					saveStart := time.Now()
					var saveErr error
					saved := 0
					for _, obs := range tier1 {
						obs.DecisionAttemptID = "tier1-" + attemptKey
						obs.InvocationID = fmt.Sprintf("tier1-%d-%s", evt.RecordID, attemptKey)
						if _, err := s.Facets.InsertFacetObservation(inlineCtx, obs); err != nil {
							saveErr = errors.Join(saveErr, err)
							if s.Logger != nil {
								s.Logger.Warn("tier-1 facet persist failed", "record_id", evt.RecordID, "path", obs.Path, "error", err)
							}
						} else {
							saved++
						}
					}
					recordProcessorStep(inlineCtx, "2_save_facets", saveStart, saveErr, map[string]int{"num_observations": len(tier1), "num_saved": saved})
					finishFacet(saveErr)
				}
			}
		}
		if s.Resolver != nil {
			// P5 two-pass resolver: enrich tier-3 facts before binding/gate
			// eval. ResolveExtractionFacts also merges tiers 1-2 internally
			// (enrichWithPersistedFacets) before ever considering tier 3.
			resolverCtx := s.withProcessorSteps(ctx, evt.RecordID, "classify_document")
			enrichedFacts, _, resolverErr := s.Resolver.ResolveExtractionFacts(resolverCtx, planFacts, evt.RecordID, resolverAttemptKey(evt), boundedDocumentSample(evt, planFacts))
			if resolverErr != nil && s.Logger != nil {
				s.Logger.Warn("applicability resolver failed, continuing with base facts", "record_id", evt.RecordID, "error", resolverErr)
			}
			if resolverErr == nil {
				planFacts.EnrichedFacts = enrichedFacts
				planFacts.RoutingFacets.DocKind = documentKindFromEnrichedFacts(enrichedFacts)
			}
		} else if s.Facets != nil {
			// No tier-3 resolver configured, but tiers 1-2 must still reach
			// routing/gate predicates -- mirrors ResolveExtractionFacts'
			// enrichWithPersistedFacets without needing a full
			// ApplicabilityResolver (which also requires a Classifier).
			planFacts.EnrichedFacts = mergeTier12Facts(ctx, s.Facets, evt.RecordID, BuildPipelineBindingFactSet(planFacts))
		}
	}
	plan, planErr := BuildProductionProcessorPlanFromFacts(planFacts)
	if planErr != nil {
		if s.Logger != nil {
			s.Logger.Warn("failed building production processor plan", "record_id", evt.RecordID, "error", planErr)
		}
		alarm := AlarmForPlanError(planErr)
		// RunID is unavailable here -- no kb.doc_process_runs row exists yet
		// at this call site -- so RecordID is the dedup correlator instead
		// (stable across redeliveries/retries of the same record; see
		// RoutingAlarmSQLWriter.WriteAlarm).
		alarm.RecordID = evt.RecordID
		s.raiseRoutingAlarms(ctx, []RoutingAlarm{alarm})
		s.emitAlarmAuditEvent(ctx, evt.RecordID, 0, plan.PipelineSpec().Name, plan.PipelineSpec().Version, alarm)
		if len(evt.Operations) == 0 && IsDecisionRelevantPlanConflict(planErr) {
			// A decision-relevant pipeline-binding/processor-gate conflict
			// (DR7 indeterminacy/conflict, not a structural/configuration
			// error such as an unknown pipeline or processor name) is
			// block-mode today (ResolveProductionPipelineBinding hardcodes
			// PipelineBindingOnConflictBlock), so it must fail before any
			// processor runs, per spec 2026080102 section 11 ("fail before
			// processors run"). An explicit evt.Operations request bypasses
			// policy entirely (existing precedence) and is unaffected; a
			// non-decision-relevant plan-build failure keeps the prior
			// alarm-and-continue behavior below.
			if s.Logger != nil {
				s.Logger.Info("finish processing request",
					"record_id", evt.RecordID,
					"proc_status", "failed",
					"ms_used", time.Since(requestStart).Milliseconds(),
				)
			}
			return fmt.Errorf("(MID_26080201) decision-relevant routing conflict blocked processing: %w", planErr)
		}
	}
	if len(evt.Operations) > 0 {
		requested := make(map[string]bool, len(evt.Operations))
		for _, op := range evt.Operations {
			requested[canonicalOperationName(op)] = true
		}
		if s.needsMissingChunkingDependency(ctx, evt, requested) {
			requested["chunking"] = true
		}
		selectedAvailable := make([]Processor, 0, len(availableProcessors))
		for _, processor := range availableProcessors {
			if processor != nil && requested[canonicalOperationName(processor.Name())] {
				selectedAvailable = append(selectedAvailable, processor)
			}
		}
		processors = s.selectRunProcessors(selectedAvailable, evt.Operations)
		if len(processors) == 0 {
			if s.Logger != nil {
				allowed := make([]string, 0, len(s.Processors))
				for _, p := range s.Processors {
					allowed = append(allowed, p.Name())
				}
				s.Logger.Info("doc processor skipped, no matching operation", "requested", evt.Operations, "allowed", allowed)
				s.Logger.Info("finish processing request",
					"record_id", evt.RecordID,
					"proc_status", "skipped",
					"ms_used", time.Since(requestStart).Milliseconds(),
				)
			}
			return nil
		}
	} else if len(s.DefaultProcessors) > 0 {
		processors = s.selectRunProcessors(availableProcessors, s.defaultProcessorNames())
	}
	if err := metricProcessorConflict(processors); err != nil {
		if s.Logger != nil {
			s.Logger.Warn("doc processor request refused", "record_id", evt.RecordID, "error", err)
		}
		return err
	}
	var routingResult RoutingEnforcementResult
	var routingFinalized bool
	if planErr == nil && len(evt.Operations) == 0 {
		routingResult, err = s.finalizeRoutingPlan(ctx, plan)
		if err != nil {
			if s.Logger != nil {
				s.Logger.Warn("failed finalizing routing enforcement, falling back to legacy policy exclusions", "record_id", evt.RecordID, "error", err)
			}
			processors = s.applyPlanEnforcement(processors, plan.ExcludedByPolicy())
		} else {
			routingFinalized = true
			processors = s.applyPlanEnforcement(processors, routingResult.ExcludedProcessorNames())
			// Alarms/events for routingResult are raised after runID is
			// known (below) so they carry a RunID for per-run dedup
			// (spec 2026080102 section 11) instead of firing unscoped here.
		}
	}
	if isCtxStopped(ctx) {
		if s.Logger != nil {
			s.Logger.Info("task stopped during routing", "record_id", evt.RecordID, "cause", context.Cause(ctx).Error())
		}
		s.finishStoppedEarly(ctx, evt.RecordID, requestStart)
		return nil
	}
	var runID int64
	var runCreated bool
	if s.RunStore != nil {
		mode, modeErr := s.docProcessorMode()
		if modeErr != nil {
			mode = DocProcessorModeAuto
		}
		processorNames := make([]string, 0, len(processors))
		for _, p := range processors {
			if p == nil {
				continue
			}
			processorNames = append(processorNames, p.Name())
		}
		parameters := map[string]any{
			"force":       evt.Force,
			"force_clear": evt.ForceClear,
		}
		if len(evt.Operations) > 0 {
			parameters["operations"] = evt.Operations
			parameters["processor_override_bypasses_policy"] = true
		}
		if strings.TrimSpace(evt.PipelineOverride) != "" {
			parameters["pipeline_override"] = strings.TrimSpace(evt.PipelineOverride)
		}
		if strings.TrimSpace(evt.Filename) != "" {
			parameters["filename"] = evt.Filename
		}
		parameters["processor_plan_facts"] = planFacts
		if planErr == nil {
			parameters["processor_routing_snapshot"] = plan.RoutingSnapshot()
			parameters["processor_plan_steps"] = plan.Steps()
			parameters["processor_pipeline_binding"] = plan.PipelineBinding()
			parameters["processor_pipeline_selection"] = plan.PipelineSelection()
			parameters["processor_pipeline_spec"] = plan.PipelineSpec()
			if excluded := plan.ExcludedByPolicy(); len(excluded) > 0 {
				parameters["processor_excluded_by_policy"] = excluded
			}
		}
		id, createErr := s.RunStore.CreateDocProcessRun(ctx, DocProcessRunRecord{
			LLMRunID:   llmRunIDFromContext(ctx),
			RecordID:   evt.RecordID,
			EventID:    eventIDFromContext(ctx),
			Mode:       mode,
			Processors: processorNames,
			Parameters: parameters,
		})
		if createErr != nil {
			if s.Logger != nil {
				s.Logger.Warn("failed to create kb.doc_process_runs row", "record_id", evt.RecordID, "error", createErr)
			}
			if s.LeaseDB != nil {
				return createErr
			}
		} else {
			runID = id
			runCreated = true
			ctx = withRunID(ctx, runID)
			if err := s.checkDocumentAdmission(ctx, evt.RecordID, evt.AllowRemoteDoc); err != nil {
				if closeErr := s.RunStore.CloseDocProcessRun(context.Background(), runID, "stopped", nil); closeErr != nil {
					return errors.Join(err, closeErr)
				}
				return s.skipUnconfirmedRemote(err)
			}
			if s.PlanStore != nil && planErr == nil {
				if _, persistErr := s.PlanStore.CreateDocProcessPlan(ctx, DocProcessPlanRecord{
					RunID:             runID,
					RecordID:          evt.RecordID,
					PlanFacts:         plan.Facts(),
					PlanSteps:         plan.Steps(),
					PipelineBinding:   plan.PipelineBinding(),
					PipelineSelection: plan.PipelineSelection(),
					PipelineSpec:      plan.PipelineSpec(),
					ExcludedByPolicy:  plan.ExcludedByPolicy(),
					RoutingSnapshot:   plan.RoutingSnapshot(),
				}); persistErr != nil {
					if s.Logger != nil {
						s.Logger.Warn("failed to create kb.doc_process_plans row", "run_id", runID, "record_id", evt.RecordID, "error", persistErr)
					}
				}
			}
		}
	}
	if routingFinalized {
		scopedAlarms := make([]RoutingAlarm, len(routingResult.Alarms))
		copy(scopedAlarms, routingResult.Alarms)
		for i := range scopedAlarms {
			scopedAlarms[i].RunID = llmRunIDFromContext(ctx)
			scopedAlarms[i].RecordID = evt.RecordID
		}
		s.raiseRoutingAlarms(ctx, scopedAlarms)
		for _, alarm := range DedupeRoutingAlarms(scopedAlarms) {
			s.emitAlarmAuditEvent(ctx, evt.RecordID, runID, plan.PipelineSpec().Name, plan.PipelineSpec().Version, alarm)
		}
		s.recordRoutingDecisionEvents(ctx, evt.RecordID, runID, plan.PipelineSpec().Name, plan.PipelineSpec().Version, routingResult)
	}
	if evt.RunScope == RunScopeForce && len(processors) > 0 {
		// A forced run clears each selected processor's rows before it runs.
		cleared, err := s.clearForcedProcessorOutputs(ctx, evt.RecordID, processors, strings.EqualFold(strings.TrimSpace(inputRecord.InputDocOrigin), "web"))
		if err != nil {
			return err
		}
		processors = cleared
	}
	if len(processors) > 0 {
		s.resetProcessorStatuses(ctx, evt.RecordID, processors)
	}
	// Inject buffer holders so blocking and chunking processors can share
	// their output with downstream processors via context.
	ctx, _ = withBlockBufferHolder(ctx)
	ctx, _ = withChunkBufferHolder(ctx)

	requestFailed := false
	requestStopped := false
	var firstErr error
	s.logPipelineStart(ctx, evt)
	s.persistPipelineStatusWithPlan(ctx, evt.RecordID, "running", "", nil, planFacts, plan.Steps(), plan.PipelineSelection(), plan.PipelineBinding(), plan.PipelineSpec(), plan.ExcludedByPolicy())
	defer func() {
		status := "success"
		if requestStopped {
			status = "stopped"
			// A cross-peak abort keeps its reason on the status entry and run row.
			if cause := context.Cause(ctx); errors.Is(cause, errPipelineAborted) {
				firstErr = cause
			}
		} else if requestFailed {
			status = "failed"
		}
		if status == "failed" && ctx.Err() != nil {
			// The service is stopping and cancelled this in-flight work. That is not a
			// document failure: keep the running status so doc-recovery resumes the
			// record (ChenWeb#13).
			if s.Logger != nil {
				s.Logger.Info("doc pipeline status not persisted: interrupted by shutdown (ChenWeb#13) (MID-20261128-86)", "record_id", evt.RecordID)
			}
		} else {
			s.persistPipelineStatusWithPlan(context.Background(), evt.RecordID, status, "", firstErr, ProductionPlanFacts{}, nil, ProductionPipelineSelection{}, ProductionPipelineBindingResolution{}, ProductionPipelineSpec{}, nil)
		}
		if requestStopped && s.StopStore != nil {
			_ = s.StopStore.ClearStopRequested(context.Background(), evt.RecordID)
		}
		if runCreated && s.RunStore != nil {
			var errMsg *string
			if firstErr != nil {
				msg := firstErr.Error()
				errMsg = &msg
			}
			if closeErr := s.RunStore.CloseDocProcessRun(context.Background(), runID, status, errMsg); closeErr != nil && s.Logger != nil {
				s.Logger.Warn("failed to close kb.doc_process_runs row", "run_id", runID, "error", closeErr)
			}
		}
	}()

	var allProcResults []procResult

	// Always run the blocking processor first, regardless of requested operations.
	if blockingProcessor != nil {
		s.resetProcessorStatuses(ctx, evt.RecordID, []Processor{blockingProcessor})
		s.runSingleProcessor(ctx, payload, blockingProcessor, evt.RecordID, &requestFailed, &firstErr, &allProcResults)
	}

	if RunDocProcessorConcurrentFromEnv() {
		s.runPhaseBProcessors(ctx, payload, processors, evt.RecordID, &requestFailed, &requestStopped, &firstErr, &allProcResults)
	} else {
		s.runProcessorsSequential(ctx, payload, processors, evt.RecordID, &requestFailed, &requestStopped, &firstErr, &allProcResults)
	}
	if requestStopped || isCtxStopped(ctx) {
		requestStopped = true
		return nil
	}

	// Phase C can legitimately run after every direct processor status is final.
	// Clear the per-processor marker before post-processing so the list API's
	// stuck-pipeline auto-heal path does not mistake a live Phase C run for a
	// crashed coordinator.
	s.persistPipelineStatusWithPlan(ctx, evt.RecordID, "running", "", nil, ProductionPlanFacts{}, nil, ProductionPipelineSelection{}, ProductionPipelineBindingResolution{}, ProductionPipelineSpec{}, nil)

	// Phase C (post-process): now that every doc processor has finished, index the
	// artifacts of the invoked processors that defer indexing to this phase. This is the
	// only place cross-artifact indexing (e.g. metrics) may run, so it sees all outputs.
	// DR8's Phase D stages (normalize_assertions, associate_semantics,
	// project_semantics) run here too, as PostProcessIndexer processors
	// ordered after the rest via PostProcessDependsOn -- see phase_d.go.
	// Inert unless SEMANTIC_ASSOCIATION_ENABLED (default: true), and only invoked at all if
	// present in this run's processors (routed, per ADR §8.2).
	// The event's force/force_clear ride along on the context the same way the
	// chunk-batch coordinator threads them, so phase_d.go can honor "Force Run"
	// (a Phase A/B processor instead re-parses the payload it is handed).
	s.runPostProcessIndexing(withDocProcessorFlags(ctx, evt.Force, evt.ForceClear), processors, evt.RecordID)
	if isCtxStopped(ctx) {
		// Stopped or aborted during Phase C: its indexing did not complete.
		requestStopped = true
		return nil
	}

	pipelineMSUsed := time.Since(requestStart).Milliseconds()
	status := "success"
	if requestFailed {
		status = "failed"
	}
	if s.Logger != nil {
		s.Logger.Info("finish processing request",
			"record_id", evt.RecordID,
			"proc_status", status,
			"ms_used", pipelineMSUsed,
		)
	}
	s.logPipelineFinish(context.Background(), evt.RecordID, pipelineMSUsed, allProcResults)
	return firstErr
}

/*
func (s *ControlService) skipSatisfiedAutoDependencies(ctx context.Context, evt LineFileGeneratedEvent, processors []Processor) []Processor {
	if len(processors) == 0 || !requestedOperationsNeedAutoChunking(evt.Operations) || s.InputStore == nil {
		return processors
	}
	rec, err := s.InputStore.GetInputRecord(ctx, evt.RecordID)
	if err != nil || !docProcessorSucceeded(rec.StatusRaw, "chunking") {
		return processors
	}
	explicit := make(map[string]struct{}, len(evt.Operations))
	for _, op := range evt.Operations {
		if key := canonicalOperationName(op); key != "" {
			explicit[key] = struct{}{}
		}
	}
	pruned := make([]Processor, 0, len(processors))
	for _, p := range processors {
		name := canonicalOperationName(p.Name())
		if _, ok := explicit[name]; ok {
			pruned = append(pruned, p)
			continue
		}
		if name == "static_analyzer" || name == "chunking" {
			continue
		}
		pruned = append(pruned, p)
	}
	return pruned
}
*/

// PostProcessIndexer is implemented by processors that index their artifacts in
// Phase C (post-process) rather than inside HandleEvent. Phase C runs once, after every
// doc processor in the pipeline has finished, so cross-artifact indexing (for example
// metrics, which links to semantic_projections, topics, scenes, provisions, entities and
// inventory items) can see every processor's output regardless of Phase B ordering.
// Implementations must be idempotent.
type PostProcessIndexer interface {
	PostProcessIndex(ctx context.Context, recordID int64) error
}

// PostProcessDependent is implemented by a Phase C processor whose indexing
// must not start until other named Phase C processors have finished for the
// same record (for example, structural relation harvesting needs entity
// reconciliation's kb.artifact_objects rows to already exist). A name absent
// from this run's invoked processors is not waited on.
type PostProcessDependent interface {
	PostProcessDependsOn() []string
}

// runPostProcessIndexing executes Phase C: for each invoked processor that implements
// PostProcessIndexer, run its indexing step concurrently (one goroutine per processor).
// A processor that also implements PostProcessDependent waits for its named
// dependencies (if invoked this run) to finish before it starts. Errors are logged and
// do not abort sibling processors' indexing. The caller skips this when the pipeline was
// stopped.
func (s *ControlService) runPostProcessIndexing(ctx context.Context, processors []Processor, recordID int64) {
	if isCtxStopped(ctx) {
		return
	}
	ctx, phaseSpan := startPhaseSpan(ctx, "C", recordID, processors)
	defer phaseSpan.End()

	done := make(map[string]chan struct{}, len(processors))
	for _, p := range processors {
		if _, ok := p.(PostProcessIndexer); ok {
			done[processorLogName(p)] = make(chan struct{})
		}
	}

	var wg sync.WaitGroup
	for _, p := range processors {
		indexer, ok := p.(PostProcessIndexer)
		if !ok {
			continue
		}
		wg.Add(1)
		go func(p Processor, indexer PostProcessIndexer) {
			name := processorLogName(p)
			var postStart time.Time
			defer wg.Done()
			defer func() {
				if r := recover(); r != nil {
					if !postStart.IsZero() {
						recordProcessorStep(s.withProcessorSteps(ctx, recordID, name), "9_post_process", postStart, context.Canceled, nil)
					}
					if s.Logger != nil {
						s.Logger.Error("post-process indexing panicked", "record_id", recordID, "processor", name, "panic", r)
					}
				}
				if ch, ok := done[name]; ok {
					close(ch)
				}
			}()

			if dependent, ok := indexer.(PostProcessDependent); ok {
				for _, depName := range dependent.PostProcessDependsOn() {
					depDone, invoked := done[depName]
					if !invoked {
						continue
					}
					select {
					case <-depDone:
					case <-ctx.Done():
						return
					}
				}
			}

			if !s.admitDocumentStage(ctx, recordID) {
				return
			}
			startTime := time.Now()
			postStart = startTime
			procCtx := s.withProcessorSteps(withProcessorLLMRunID(ctx, name), recordID, name)
			if s.Logger != nil {
				s.Logger.Info("post-process indexing start", "record_id", recordID, "processor", name, "llm_run_id", llmRunIDFromContext(procCtx))
			}
			indexCtx, indexSpan := otel.Tracer(docProcessorTracerName).Start(procCtx, "doc_processor.post_process_index",
				trace.WithAttributes(
					attribute.Int64("doc.record_id", recordID),
					attribute.String("processor.name", name),
					attribute.String("processor.phase", "C"),
				),
			)
			indexCtx, flushEmbeddings := withAuxiliaryEmbeddingStats(indexCtx)
			postErr := indexer.PostProcessIndex(indexCtx, recordID)
			flushEmbeddings()
			recordProcessorStep(procCtx, "9_post_process", startTime, postErr, nil)
			if err := postErr; err != nil {
				indexSpan.RecordError(err)
				indexSpan.SetStatus(codes.Error, err.Error())
				indexSpan.SetAttributes(attribute.String("index.status", "failed"))
				indexSpan.End()
				if s.Logger != nil {
					if shutdownInterrupted(ctx, err) {
						s.Logger.Info("post-process indexing interrupted by shutdown (ChenWeb#13)", "record_id", recordID, "processor", name)
					} else {
						s.Logger.Error("post-process indexing failed (ChenWeb#13)", "record_id", recordID, "processor", name, "error", err)
					}
				}
				// ADR 2026081401 DR4: mirrors runSingleProcessorCollect's Phase
				// A/B pattern -- without this, no PostProcessIndexer's failure
				// ever reached kb.inputs.status/pipeline_state/has_failed_proc,
				// for any processor, making the retry mechanism and the admin
				// dashboard's status column structurally blind to Phase C.
				s.persistProcessorRuntimeStatus(ctx, recordID, name, "failed", err.Error())
				return
			}
			if s.InputStore != nil && ctx.Err() == nil {
				err := updateInputStatusAtomic(ctx, s.InputStore, recordID, func(raw string) (DocMetadataUpdate, error) {
					entries := decodeDocMetaStatus(raw)
					changed := false
					for _, entry := range entries {
						for _, alias := range processorStatusAliases(name) {
							if canonicalOperationName(asString(entry["operation"])) == canonicalOperationName(alias) && (statusValue(entry) == "active" || statusValue(entry) == "in_progress" || statusValue(entry) == "running") {
								entry["proc_status"] = "success"
								changed = true
							}
						}
					}
					if !changed {
						return DocMetadataUpdate{StatusRaw: raw}, nil
					}
					b, err := json.Marshal(entries)
					return DocMetadataUpdate{StatusRaw: string(b)}, err
				})
				if err != nil && s.Logger != nil {
					s.Logger.Error("failed persisting post-processing completion (ChenWeb#82) (MID-20261130-89)", "record_id", recordID, "processor", name, "error", err)
				}
			}
			indexSpan.SetAttributes(attribute.String("index.status", "success"))
			indexSpan.SetStatus(codes.Ok, "success")
			indexSpan.End()
			if s.Logger != nil {
				s.Logger.Info("post-process indexing finished",
					"record_id", recordID,
					"processor", name,
					"ms_used", time.Since(startTime).Milliseconds(),
				)
			}
		}(p, indexer)
	}
	wg.Wait()
}

// isPhaseAProcessor reports whether the named processor is a mandatory,
// sequential Phase A processor. Must stay in sync with the mandatory set in
// cmd/doc-processor/main.go filterConfiguredProcessors.
func isPhaseAProcessor(name string) bool {
	return productionProcessorPhase(canonicalOperationName(name)) == "A"
}

type procResult struct {
	failed    bool
	stopped   bool
	err       error
	operation string
	msUsed    int64
}

// runSingleProcessorCollect runs one processor and returns its outcome without
// mutating shared controller state, so it is safe to call from concurrent
// goroutines. All status writes inside go through the per-record status lock.
func (s *ControlService) runSingleProcessorCollect(ctx context.Context, payload []byte, p Processor, recordID int64) procResult {
	procStart := s.now()
	processorName := processorLogName(p)
	if !s.admitDocumentStage(ctx, recordID) {
		return procResult{stopped: true, operation: processorName}
	}
	ctx = withProcessorLLMRunID(ctx, processorName)
	ctx, span := startProcessorSpan(ctx, p, processorPhase(p), recordID)
	defer span.End()
	if s.Logger != nil {
		runID, _ := runIDFromContext(ctx)
		s.Logger.Info("start running processor",
			"record_id", recordID,
			"run_id", runID,
			"llm_run_id", llmRunIDFromContext(ctx),
			"processor", processorName,
		)
	}
	s.persistProcessorRuntimeStatus(ctx, recordID, processorName, "active", "")
	s.persistPipelineStatus(ctx, recordID, "running", processorName, nil)
	if _, ok := p.(PostProcessIndexer); ok {
		ctx = context.WithValue(ctx, pendingPostProcessKey{}, processorName)
	}
	ctx = s.withProcessorSteps(ctx, recordID, processorName)
	ctx, flushEmbeddings := withAuxiliaryEmbeddingStats(ctx)
	observations := &processorObservation{}
	ctx = context.WithValue(ctx, processorObservationKey{}, observations)
	stepStart := time.Now()
	err := p.HandleEvent(ctx, payload)
	if err == nil && s.InputStore != nil {
		if rec, readErr := s.InputStore.GetInputRecord(context.WithoutCancel(ctx), recordID); readErr == nil {
			aliases := processorStatusAliases(processorName)
			for _, entry := range decodeDocMetaStatus(rec.StatusRaw) {
				for _, alias := range aliases {
					if canonicalOperationName(asString(entry["operation"])) == canonicalOperationName(alias) && statusValue(entry) == "failed" {
						err = fmt.Errorf("processor %s reported failure: %s (MID-20261130-60)", processorName, asString(entry["error"]))
					}
				}
			}
		}
	}
	observations.flush(ctx)
	flushEmbeddings()
	recordProcessorStep(ctx, "1_process", stepStart, err, nil)
	if err != nil {
		res := procResult{failed: true, err: err, operation: processorName, msUsed: time.Since(procStart).Milliseconds()}
		procStatus := "failed"
		if errors.Is(err, ErrPipelineStopped) || isCtxStopped(ctx) {
			res.stopped = true
			procStatus = "stopped"
			if s.Logger != nil {
				s.Logger.Info("processor stopped by user request", "processor", processorName, "record_id", recordID)
			}
		} else if s.Logger != nil {
			if errors.Is(err, context.Canceled) && ctx.Err() != nil {
				s.Logger.Info("doc processor interrupted by cancellation (ChenWeb#13) (MID-20261129-00)", "processor", processorName)
			} else {
				s.Logger.Error("doc processor failed (ChenWeb#13) (MID-20261129-02)", "processor", processorName, "error", err)
			}
		}
		if s.Logger != nil {
			runID, _ := runIDFromContext(ctx)
			s.Logger.Info("finish running processor",
				"record_id", recordID,
				"run_id", runID,
				"processor", processorName,
				"proc_status", procStatus,
				"ms_used", res.msUsed,
			)
		}
		s.persistProcessorRuntimeStatus(ctx, recordID, processorName, procStatus, "")
		setProcessorSpanResult(span, procStatus, err, res.msUsed)
		return res
	}
	res := procResult{operation: processorName, msUsed: time.Since(procStart).Milliseconds()}
	if s.Logger != nil {
		runID, _ := runIDFromContext(ctx)
		s.Logger.Info("finish running processor",
			"record_id", recordID,
			"run_id", runID,
			"processor", processorName,
			"proc_status", "success",
			"ms_used", res.msUsed,
		)
	}
	if _, ok := p.(PostProcessIndexer); !ok {
		s.persistProcessorRuntimeStatus(ctx, recordID, processorName, "success", "")
	}
	setProcessorSpanResult(span, "success", nil, res.msUsed)
	return res
}

func (s *ControlService) runSingleProcessor(ctx context.Context, payload []byte, p Processor, recordID int64, requestFailed *bool, firstErr *error, summaries *[]procResult) {
	res := s.runSingleProcessorCollect(ctx, payload, p, recordID)
	if summaries != nil {
		*summaries = append(*summaries, res)
	}
	if res.failed {
		*requestFailed = true
		if *firstErr == nil {
			*firstErr = res.err
		}
	}
}

// runProcessorsSequential runs all processors in order exactly as the original
// sequential loop did. Used as the fallback when RUN_DOC_PROCESSOR_CONCURRENT=false.
func (s *ControlService) runProcessorsSequential(
	ctx context.Context, payload []byte, processors []Processor,
	recordID int64, requestFailed, requestStopped *bool, firstErr *error,
	summaries *[]procResult,
) {
	phaseA, phaseB := splitProcessorsByPhase(processors)
	phaseACtx, phaseASpan := startPhaseSpan(ctx, "A", recordID, phaseA)
	phaseAEnded := false
	endPhaseA := func() {
		if !phaseAEnded {
			phaseASpan.End()
			phaseAEnded = true
		}
	}
	defer endPhaseA()
	var phaseBSpan trace.Span
	phaseBCtx := ctx
	phaseBStarted := false
	for _, p := range processors {
		if p == nil {
			continue
		}
		if isCtxStopped(ctx) {
			*requestStopped = true
			if s.Logger != nil {
				s.Logger.Info("doc processor stop requested, halting pipeline", "record_id", recordID)
			}
			return
		}
		runCtx := phaseACtx
		if !isPhaseAProcessor(p.Name()) {
			if !phaseBStarted {
				endPhaseA()
				phaseBCtx, phaseBSpan = startPhaseSpan(ctx, "B", recordID, phaseB)
				phaseBStarted = true
				defer phaseBSpan.End()
			}
			runCtx = phaseBCtx
		}
		s.runSingleProcessor(runCtx, payload, p, recordID, requestFailed, firstErr, summaries)
		if !*requestFailed && canonicalOperationName(p.Name()) == "static_analyzer" {
			clearBlockBufferInContext(ctx)
		}
		if *requestFailed && isCtxStopped(ctx) {
			*requestFailed = false
			*firstErr = nil
			*requestStopped = true
			if s.Logger != nil {
				s.Logger.Info("doc processor stop detected after processor", "record_id", recordID, "processor", p.Name())
			}
			return
		}
	}
}

// runProcessorsTwoPhase runs Phase A processors (mandatory, sequential) and then
// fans out Phase B (configurable, concurrent) under a WaitGroup. Each goroutine
// runs independently via runSingleProcessorCollect so shared controller state is
// not mutated. A panic in a Phase B processor is recovered and recorded as a
// failure without crashing the parent.
func (s *ControlService) runProcessorsTwoPhase(
	ctx context.Context, payload []byte, processors []Processor,
	recordID int64, requestFailed, requestStopped *bool, firstErr *error,
	summaries *[]procResult,
) {
	phaseA, phaseB := splitProcessorsByPhase(processors)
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
	if len(phaseB) == 0 {
		return
	}

	phaseBCtx, phaseBSpan := startPhaseSpan(ctx, "B", recordID, phaseB)
	defer phaseBSpan.End()
	results := make([]procResult, len(phaseB))
	var wg sync.WaitGroup
	for i, p := range phaseB {
		wg.Add(1)
		go func(i int, p Processor) {
			defer wg.Done()
			defer func() {
				if r := recover(); r != nil {
					results[i] = procResult{failed: true, err: fmt.Errorf("(MID_26060101) processor %q panicked: %v", p.Name(), r)}
					if s.Logger != nil {
						s.Logger.Error("doc processor panicked", "processor", p.Name(), "record_id", recordID, "panic", r)
					}
				}
			}()
			results[i] = s.runSingleProcessorCollect(phaseBCtx, payload, p, recordID)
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
	}
	if isCtxStopped(ctx) {
		*requestFailed = false
		*firstErr = nil
		*requestStopped = true
	}
}

type pipelineProcSummaryJSON struct {
	Operation  string `json:"operation"`
	ProcStatus string `json:"proc_status"`
	MSUsed     int64  `json:"ms_used"`
}

type pipelineStartInfoJSON struct {
	StartReason string   `json:"start_reason"`
	RunScope    string   `json:"run_scope,omitempty"`
	Operations  []string `json:"operations,omitempty"`
}

func (s *ControlService) resolveStartReason(evt LineFileGeneratedEvent) string {
	if reason := strings.TrimSpace(evt.StartReason); reason != "" {
		return reason
	}
	if evt.RunScope != "" {
		return "manual_run"
	}
	if mode, err := s.docProcessorMode(); err == nil && mode == DocProcessorModeDev {
		return "manual"
	}
	return "automatic"
}

func (s *ControlService) logPipelineStart(ctx context.Context, evt LineFileGeneratedEvent) {
	info := pipelineStartInfoJSON{
		StartReason: s.resolveStartReason(evt),
		RunScope:    evt.RunScope,
		Operations:  evt.Operations,
	}
	extraInfoBytes, err := json.Marshal(info)
	if err != nil {
		if s.Logger != nil {
			s.Logger.Warn("logPipelineStart: failed marshalling extra_info (MID-20261202-31)", "record_id", evt.RecordID, "error", err)
		}
		return
	}
	extraInfoStr := string(extraInfoBytes)
	activityName := "pipeline start"
	logger := DocProcLogger{}
	if err := logger.LogPipelineStart(ctx, DocProcLogRecord{
		CallReason:    "pipeline start",
		DocProcName:   "pipeline",
		RecordID:      int64Ptr(evt.RecordID),
		ActivityName:  &activityName,
		ExtraInfoJSON: &extraInfoStr,
	}, "MID-20261202-44"); err != nil && s.Logger != nil {
		s.Logger.Warn("failed to write pipeline start log (MID-20261202-45)", "record_id", evt.RecordID, "error", err)
	}
}

func (s *ControlService) logPipelineFinish(ctx context.Context, recordID int64, msUsed int64, results []procResult) {
	summaries := make([]pipelineProcSummaryJSON, len(results))
	for i, r := range results {
		procStatus := "success"
		if r.stopped {
			procStatus = "stopped"
		} else if r.failed {
			procStatus = "failed"
		}
		summaries[i] = pipelineProcSummaryJSON{
			Operation:  r.operation,
			ProcStatus: procStatus,
			MSUsed:     r.msUsed,
		}
	}
	extraInfoBytes, err := json.Marshal(summaries)
	if err != nil {
		if s.Logger != nil {
			s.Logger.Warn("logPipelineFinish: failed marshalling extra_info", "record_id", recordID, "error", err)
		}
		return
	}
	extraInfoStr := string(extraInfoBytes)
	activityName := "pipeline finish"
	logger := DocProcLogger{}
	if err := logger.LogPipelineFinish(ctx, DocProcLogRecord{
		CallReason:    "pipeline finish",
		DocProcName:   "pipeline",
		RecordID:      int64Ptr(recordID),
		ActivityName:  &activityName,
		MSUsed:        int64Ptr(msUsed),
		ExtraInfoJSON: &extraInfoStr,
	}, "MID-26060801"); err != nil && s.Logger != nil {
		s.Logger.Warn("failed to write pipeline finish log", "record_id", recordID, "error", err)
	}
}

// persistDocFacets upserts the deterministic routing facets for a record
// into kb.doc_facets. Best-effort: a failure here does not affect the
// document-processing run itself, matching how plan-fact/plan-store
// failures elsewhere in this file are logged and treated as non-blocking.
func (s *ControlService) persistDocFacets(ctx context.Context, recordID int64, facts ProductionPlanFacts) {
	if s.FacetStore == nil || recordID <= 0 {
		return
	}
	err := s.FacetStore.UpsertDocFacets(ctx, DocFacetRecord{
		RecordID:              recordID,
		KnowledgeStoreID:      facts.KnowledgeStoreID,
		KnowledgeStoreBinding: facts.RoutingFacets.KnowledgeStoreBinding,
		InputDocType:          facts.RoutingFacets.InputDocType,
		SourceLanguage:        facts.RoutingFacets.SourceLanguage,
		HasDocumentNumber:     facts.RoutingFacets.HasDocumentNumber,
	})
	if err != nil && s.Logger != nil {
		s.Logger.Warn("failed persisting doc facets", "record_id", recordID, "error", err)
	}
}

func (s *ControlService) persistPipelineStatus(ctx context.Context, recordID int64, procStatus string, processorName string, procErr error) {
	s.persistPipelineStatusWithPlan(ctx, recordID, procStatus, processorName, procErr, ProductionPlanFacts{}, nil, ProductionPipelineSelection{}, ProductionPipelineBindingResolution{}, ProductionPipelineSpec{}, nil)
}

func (s *ControlService) persistPipelineStatusWithPlan(ctx context.Context, recordID int64, procStatus string, processorName string, procErr error, planFacts ProductionPlanFacts, planSteps []ProcessorPlanStep, pipelineSelection ProductionPipelineSelection, pipelineBinding ProductionPipelineBindingResolution, pipelineSpec ProductionPipelineSpec, excludedByPolicy []string) {
	if s.InputStore == nil || recordID <= 0 {
		return
	}
	err := updateInputStatusAtomic(ctx, s.InputStore, recordID, func(current string) (DocMetadataUpdate, error) {
		statusRaw, err := appendPipelineStatusWithPlan(current, s.now(), procStatus, processorName, procErr, planFacts, planSteps, pipelineSelection, pipelineBinding, pipelineSpec, excludedByPolicy)
		if err != nil {
			return DocMetadataUpdate{}, err
		}
		var errMsg *string
		if procErr != nil {
			msg := strings.TrimSpace(procErr.Error())
			errMsg = &msg
		}
		return DocMetadataUpdate{StatusRaw: statusRaw, ErrorMsg: errMsg}, nil
	})
	if err != nil && s.Logger != nil {
		if shutdownInterrupted(ctx, err) {
			s.Logger.Info("doc pipeline status not persisted: interrupted by shutdown (ChenWeb#13)", "record_id", recordID)
		} else {
			s.Logger.Error("failed persisting doc pipeline status (ChenWeb#13)", "record_id", recordID, "error", err)
		}
	}
}

// shutdownInterrupted reports whether err (or ctx) is a context cancellation, which is how an
// in-flight step sees a service restart. Such steps log INFO instead of ERROR so real failures
// stay visible (ChenWeb#13).
func shutdownInterrupted(ctx context.Context, err error) bool {
	return errors.Is(err, context.Canceled) || (ctx != nil && ctx.Err() != nil)
}

func (s *ControlService) persistProcessorRuntimeStatus(ctx context.Context, recordID int64, processorName string, procStatus string, progress string) {
	if s.InputStore == nil || recordID <= 0 || strings.TrimSpace(processorName) == "" {
		return
	}
	err := updateInputStatusAtomic(ctx, s.InputStore, recordID, func(current string) (DocMetadataUpdate, error) {
		statusRaw, err := upsertProcessorRuntimeStatus(current, s.now(), processorName, procStatus, progress)
		if err != nil {
			return DocMetadataUpdate{}, err
		}
		return DocMetadataUpdate{StatusRaw: statusRaw}, nil
	})
	if err != nil && s.Logger != nil {
		if shutdownInterrupted(ctx, err) {
			s.Logger.Info("processor runtime status not persisted: interrupted by shutdown (ChenWeb#13)", "record_id", recordID, "processor", processorName)
		} else {
			s.Logger.Error("failed persisting processor runtime status (ChenWeb#13)", "record_id", recordID, "processor", processorName, "error", err)
		}
	}
}

func processorLogName(p Processor) string {
	if p == nil {
		return ""
	}
	if named, ok := p.(logNamedProcessor); ok {
		if logName := canonicalOperationName(named.LogName()); logName != "" {
			return logName
		}
	}
	return p.Name()
}

func splitProcessorsByPhase(processors []Processor) ([]Processor, []Processor) {
	phaseA := make([]Processor, 0, len(processors))
	phaseB := make([]Processor, 0, len(processors))
	for _, p := range processors {
		if p == nil {
			continue
		}
		if isPhaseAProcessor(p.Name()) {
			phaseA = append(phaseA, p)
			continue
		}
		phaseB = append(phaseB, p)
	}
	return phaseA, phaseB
}

var errArchiveContainer = errors.New("archive container (ChenWeb#83) (MID-20261201-29)")
var errEmptyLineFileRecorded = errors.New("empty line file failure recorded (ChenWeb#115) (MID-20261209-04)")

func (s *ControlService) preflightInput(ctx context.Context, evt LineFileGeneratedEvent) error {
	_, err := s.preflightInputRecord(ctx, evt)
	return err
}

func (s *ControlService) preflightInputRecord(ctx context.Context, evt LineFileGeneratedEvent) (DocMetadataInputRecord, error) {
	if s.InputStore == nil {
		return DocMetadataInputRecord{}, nil
	}
	_, recordSpan := otel.Tracer(docProcessorTracerName).Start(ctx, "doc_processor.record.load",
		trace.WithAttributes(attribute.Int64("doc.record_id", evt.RecordID)),
	)
	rec, err := s.InputStore.GetInputRecord(ctx, evt.RecordID)
	if err != nil {
		recordSpan.RecordError(err)
		recordSpan.SetStatus(codes.Error, err.Error())
		recordSpan.End()
		if errors.Is(err, sql.ErrNoRows) {
			if s.Logger != nil {
				s.Logger.Error("kb.inputs record not found", "record_id", evt.RecordID)
			}
			return rec, err
		}
		if s.Logger != nil {
			s.Logger.Error("load kb.inputs record failed", "record_id", evt.RecordID, "error", err)
		}
		return rec, err
	}
	recordSpan.SetAttributes(
		attribute.String("doc.parser_name", strings.TrimSpace(rec.ParserName)),
		attribute.String("doc.result_filename", strings.TrimSpace(rec.ResultFilename)),
	)
	recordSpan.SetStatus(codes.Ok, "success")
	recordSpan.End()

	if strings.EqualFold(strings.TrimSpace(rec.InputDocType), "zip") {
		return rec, errArchiveContainer
	}
	if strings.TrimSpace(rec.ParserName) == "" {
		s.persistControlFailure(ctx, rec, errors.New("(MID_26042401) missing parser name"))
		return rec, errors.New("(MID_26042404) preflight input failed")
	}
	if strings.TrimSpace(rec.ResultFilename) == "" {
		s.persistControlFailure(ctx, rec, errors.New("(MID_26042402) missing result filename"))
		return rec, errors.New("(MID_26042404) preflight input failed")
	}

	_, resolveSpan := otel.Tracer(docProcessorTracerName).Start(ctx, "doc_processor.input_file.resolve",
		trace.WithAttributes(
			attribute.Int64("doc.record_id", evt.RecordID),
			attribute.String("doc.parser_name", strings.TrimSpace(rec.ParserName)),
		),
	)
	inputPath, err := ResolveInputFilePath(evt, rec.ResultFilename, rec.ParserName, rec.StagingFilename)
	if err != nil {
		resolveSpan.RecordError(err)
		resolveSpan.SetStatus(codes.Error, err.Error())
		resolveSpan.End()
		s.persistControlFailure(ctx, rec, err)
		return rec, errors.New("(MID_26042404) preflight input failed")
	}
	resolveSpan.SetAttributes(attribute.String("doc.input_path", inputPath))
	resolveSpan.SetStatus(codes.Ok, "success")
	resolveSpan.End()

	_, validateSpan := otel.Tracer(docProcessorTracerName).Start(ctx, "doc_processor.input_file.validate",
		trace.WithAttributes(
			attribute.Int64("doc.record_id", evt.RecordID),
			attribute.String("doc.input_path", inputPath),
		),
	)
	fi, err := os.Stat(inputPath)
	if err != nil {
		if os.IsNotExist(err) {
			procErr := fmt.Errorf("(MID_26042405) input file not exist: %s", inputPath)
			validateSpan.RecordError(procErr)
			validateSpan.SetStatus(codes.Error, procErr.Error())
			validateSpan.End()
			s.persistControlFailure(ctx, rec, procErr)
			return rec, errors.New("(MID_26042404) preflight input failed")
		}
		procErr := fmt.Errorf("(MID_26042406) stat input file: %w", err)
		validateSpan.RecordError(procErr)
		validateSpan.SetStatus(codes.Error, procErr.Error())
		validateSpan.End()
		s.persistControlFailure(ctx, rec, procErr)
		return rec, errors.New("(MID_26042404) preflight input failed")
	}
	if fi.Size() == 0 {
		procErr := errors.New("input file empty (ChenWeb#115) (MID-20261209-95)")
		validateSpan.RecordError(procErr)
		validateSpan.SetStatus(codes.Error, procErr.Error())
		validateSpan.End()
		if err := s.persistControlFailure(ctx, rec, procErr); err != nil {
			return rec, err
		}
		return rec, errEmptyLineFileRecorded
	}
	validateSpan.SetAttributes(attribute.Int64("doc.input_size_bytes", fi.Size()))
	validateSpan.SetStatus(codes.Ok, "success")
	validateSpan.End()
	return rec, nil
}

func (s *ControlService) resolveProductionPlanFacts(ctx context.Context, evt LineFileGeneratedEvent) (ProductionPlanFacts, error) {
	mode, modeErr := DocPipelineModeFromEnv()
	if modeErr != nil {
		mode = DocPipelineModePlanOnly
	}
	// evt.Operations is only set for an explicit per-event processor
	// request. The common ingestion path (no operations in the payload)
	// runs the server's registered s.Processors instead, so that must be
	// the RequestedProcessors baseline here too -- otherwise plan.
	// ExcludedByPolicy() is computed against an empty list and enforcement
	// (which trusts that field) becomes a no-op for the common case.
	requested := append([]string(nil), evt.Operations...)
	if len(requested) == 0 && s != nil {
		requested = s.defaultProcessorNames()
	}
	if len(requested) == 0 && s != nil {
		for _, p := range s.Processors {
			if p != nil {
				requested = append(requested, p.Name())
			}
		}
	}
	if s == nil || s.InputStore == nil {
		if len(evt.Operations) > 0 {
			mode = DocPipelineModePlanOnly
		}
		return ProductionPlanFacts{RequestedProcessors: requested, Mode: mode}, nil
	}
	rec, err := s.InputStore.GetInputRecord(ctx, evt.RecordID)
	if err != nil {
		return ProductionPlanFacts{}, err
	}
	facts := BuildProductionPlanFactsFromInputRecord(requested, rec)
	if override := strings.TrimSpace(evt.PipelineOverride); override != "" {
		facts.RequestedPipeline = override
	}
	if len(evt.ProcessorGateOverrides) > 0 {
		facts.ProcessorGateOverrides = evt.ProcessorGateOverrides
	}
	if len(evt.Operations) > 0 {
		facts.Mode = DocPipelineModePlanOnly
	} else {
		facts.Mode = mode
	}
	return facts, nil
}

func (s *ControlService) defaultProcessorNames() []string {
	if s == nil || len(s.DefaultProcessors) == 0 {
		return nil
	}
	requested := append([]string(nil), s.DefaultProcessors...)
	// Metadata is mandatory for every normal line-file processing event, even
	// when the configured default list contains only optional processors.
	for _, name := range requested {
		if canonicalOperationName(name) == "extract_doc_metadata" {
			return requested
		}
	}
	return append(requested, "extract_doc_metadata")
}

func (s *ControlService) persistControlFailure(ctx context.Context, rec DocMetadataInputRecord, procErr error) error {
	if s.InputStore == nil {
		return errors.New("input store unavailable (MID-20261209-74)")
	}
	errMsg := strings.TrimSpace(procErr.Error())
	statusRaw, err := appendControlStatus(rec.StatusRaw, s.now(), procErr)
	if err != nil {
		if s.Logger != nil {
			s.Logger.Error("failed building doc processor failure status", "record_id", rec.ID, "error", err)
		}
		return err
	}
	if err := s.InputStore.UpdateInputMetadata(ctx, rec.ID, DocMetadataUpdate{
		StatusRaw: statusRaw,
		ErrorMsg:  &errMsg,
	}); err != nil {
		if s.Logger != nil {
			s.Logger.Error("failed persisting doc processor failure status", "record_id", rec.ID, "error", err)
		}
		return err
	}
	if s.Logger != nil {
		s.Logger.Error("doc processor input validation failed", "record_id", rec.ID, "error", procErr)
	}
	return nil
}

// pollForStop polls the database every second and cancels the pipeline context
// (with cause ErrPipelineStopped) if a stop request is detected. It exits when
// ctx is cancelled (either by the stop itself or by the pipeline completing).
func (s *ControlService) pollForStop(ctx context.Context, recordID int64, cancelCause context.CancelCauseFunc) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if ok, _ := s.StopStore.IsStopRequested(context.Background(), recordID); ok {
				if s.Logger != nil {
					s.Logger.Info("stop request detected, cancelling pipeline context", "record_id", recordID)
				}
				cancelCause(ErrPipelineStopped)
				return
			}
		}
	}
}

func (s *ControlService) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *ControlService) insertReceivedEvent(ctx context.Context, subject string, payload []byte) (string, error) {
	eventID := newEventID()
	if s.EventStore == nil {
		return eventID, nil
	}
	start := s.now()
	status := []map[string]any{
		{
			"operation":   "received",
			"proc_status": "success",
			"start_time":  start.Format(defaultDocMetaStatusTime),
			"ms_used":     int64(0),
		},
	}
	statusJSON, err := json.Marshal(status)
	if err != nil {
		return "", err
	}
	eventPayload := normalizeStoredEventPayload(payload)
	req := EventRecord{
		EventName:    DefaultEventSubject,
		EventID:      eventID,
		EventSubject: strings.TrimSpace(subject),
		EventPayload: eventPayload,
		EventStatus:  string(statusJSON),
		EventSource:  "JetStream",
		EventNotes:   "",
	}
	if err := s.EventStore.InsertEvent(ctx, req); err != nil {
		return "", err
	}
	return eventID, nil
}

func normalizeStoredEventPayload(payload []byte) string {
	trimmed := strings.TrimSpace(string(payload))
	if trimmed == "" {
		return "{}"
	}
	if json.Valid([]byte(trimmed)) {
		return trimmed
	}
	out, err := json.Marshal(map[string]any{
		"_raw_payload":   trimmed,
		"_payload_error": "invalid_json",
	})
	if err != nil {
		return `{"_payload_error":"invalid_json"}`
	}
	return string(out)
}

type eventIDCtxKey struct{}

func withEventID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, eventIDCtxKey{}, id)
}

func eventIDFromContext(ctx context.Context) string {
	id, _ := ctx.Value(eventIDCtxKey{}).(string)
	return id
}

type runIDCtxKey struct{}

// withRunID attaches the kb.doc_process_runs.id of the current pipeline
// invocation to ctx, mirroring withEventID above. Set once in handleEvent;
// insertDocProcLog (doc_proc_log_store.go) reads it at its single choke
// point so every Log* call site stamps run_id without a signature change.
// See ADR 2026071201.
//
// LLM usage uses its separately allocated execution ID.
func withRunID(ctx context.Context, id int64) context.Context {
	return context.WithValue(ctx, runIDCtxKey{}, id)
}

func runIDFromContext(ctx context.Context) (int64, bool) {
	id, ok := ctx.Value(runIDCtxKey{}).(int64)
	return id, ok
}

func newEventID() string {
	var bs [12]byte
	if _, err := rand.Read(bs[:]); err != nil {
		return fmt.Sprintf("evt-%d", time.Now().UnixNano())
	}
	return "evt-" + hex.EncodeToString(bs[:])
}

func initialPipelinePlan(processors []string, now time.Time) map[string]any {
	return map[string]any{
		"operation": "doc_processing", "proc_status": "success",
		"start_time":           now.Format(defaultDocMetaStatusTime),
		"processor_plan_facts": ProductionPlanFacts{RequestedProcessors: append([]string(nil), processors...)},
	}
}

// SaveInitialPipelinePlan records the processor selection before a first stage.
// An existing pipeline entry is retained so a retry cannot overwrite its plan.
func SaveInitialPipelinePlan(ctx context.Context, db *sql.DB, recordID int64, processors []string) error {
	if db == nil {
		return errors.New("pipeline plan database unavailable (ChenWeb#81) (MID-20261129-55)")
	}
	if len(processors) == 0 {
		processors = configuredDefaultNames()
	}
	if len(processors) == 0 {
		processors = configuredNames()
	}
	for _, mandatory := range []string{"static_analyzer", "chunking", "extract_doc_metadata"} {
		found := false
		for _, name := range processors {
			if name == mandatory {
				found = true
				break
			}
		}
		if !found {
			processors = append(processors, mandatory)
		}
	}
	entry, err := json.Marshal([]any{initialPipelinePlan(processors, time.Now())})
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `UPDATE kb.inputs SET status = (
 SELECT CASE WHEN bool_or(e->>'operation' = 'doc_processing') THEN
   jsonb_agg(CASE WHEN e->>'operation' = 'doc_processing' THEN e || jsonb_build_object('processor_plan_facts', $2::jsonb->0->'processor_plan_facts') ELSE e END)
 ELSE COALESCE(jsonb_agg(e), '[]'::jsonb) || $2::jsonb END
 FROM jsonb_array_elements(CASE WHEN jsonb_typeof(status) = 'array' THEN status ELSE '[]'::jsonb END) e
 ), modify_time = NOW() WHERE id = $1 AND NOT EXISTS (
 SELECT 1 FROM jsonb_array_elements(CASE WHEN jsonb_typeof(status) = 'array' THEN status ELSE '[]'::jsonb END) e
 WHERE e->>'operation' = 'doc_processing' AND e ? 'processor_plan_facts')`, recordID, string(entry))
	return err
}

func appendPipelineStatus(raw string, now time.Time, procStatus string, processorName string, procErr error) (string, error) {
	return appendPipelineStatusWithPlan(raw, now, procStatus, processorName, procErr, ProductionPlanFacts{}, nil, ProductionPipelineSelection{}, ProductionPipelineBindingResolution{}, ProductionPipelineSpec{}, nil)
}

func appendPipelineStatusWithPlan(raw string, now time.Time, procStatus string, processorName string, procErr error, planFacts ProductionPlanFacts, planSteps []ProcessorPlanStep, pipelineSelection ProductionPipelineSelection, pipelineBinding ProductionPipelineBindingResolution, pipelineSpec ProductionPipelineSpec, excludedByPolicy []string) (string, error) {
	status := strings.ToLower(strings.TrimSpace(procStatus))
	if status == "" {
		status = "running"
	}
	entry := map[string]any{
		"operation":   "doc_processing",
		"start_time":  now.Format(defaultDocMetaStatusTime),
		"proc_status": status,
	}
	if processorName != "" {
		entry["doc_processor_name"] = processorName
	}
	if procErr != nil {
		entry["error"] = strings.TrimSpace(procErr.Error())
	}
	if len(planFacts.RequestedProcessors) > 0 || planFacts.KnowledgeStoreID != 0 || strings.TrimSpace(planFacts.KnowledgeStoreType) != "" || strings.TrimSpace(planFacts.ParserName) != "" || strings.TrimSpace(planFacts.DocumentTitle) != "" {
		entry["processor_plan_facts"] = planFacts
	}
	if len(planSteps) > 0 {
		entry["processor_plan_steps"] = planSteps
	}
	if strings.TrimSpace(pipelineSelection.PipelineName) != "" || strings.TrimSpace(pipelineSelection.Reason) != "" {
		entry["processor_pipeline_selection"] = pipelineSelection
	}
	if strings.TrimSpace(pipelineBinding.Source) != "" || strings.TrimSpace(pipelineBinding.SelectedPipeline) != "" || strings.TrimSpace(pipelineBinding.RequestedPipeline) != "" || strings.TrimSpace(pipelineBinding.StoreBoundPipeline) != "" {
		entry["processor_pipeline_binding"] = pipelineBinding
	}
	if strings.TrimSpace(pipelineSpec.Name) != "" {
		entry["processor_pipeline_spec"] = pipelineSpec
	}
	if len(excludedByPolicy) > 0 {
		entry["processor_excluded_by_policy"] = excludedByPolicy
	}

	entries := decodeDocMetaStatus(raw)
	replaced := false
	out := make([]map[string]any, 0, len(entries)+1)
	for _, e := range entries {
		op := strings.ToLower(strings.TrimSpace(asString(e["operation"])))
		if op != "doc_processing" {
			out = append(out, e)
			continue
		}
		if !replaced {
			if originalStart := strings.TrimSpace(asString(e["start_time"])); originalStart != "" {
				entry["start_time"] = originalStart
			}
			if _, ok := entry["processor_plan_facts"]; !ok {
				if existingFacts, ok := e["processor_plan_facts"]; ok {
					entry["processor_plan_facts"] = existingFacts
				}
			}
			if _, ok := entry["processor_plan_steps"]; !ok {
				if existingSteps, ok := e["processor_plan_steps"]; ok {
					entry["processor_plan_steps"] = existingSteps
				}
			}
			if _, ok := entry["processor_pipeline_selection"]; !ok {
				if existingSelection, ok := e["processor_pipeline_selection"]; ok {
					entry["processor_pipeline_selection"] = existingSelection
				}
			}
			if _, ok := entry["processor_pipeline_binding"]; !ok {
				if existingBinding, ok := e["processor_pipeline_binding"]; ok {
					entry["processor_pipeline_binding"] = existingBinding
				}
			}
			if _, ok := entry["processor_pipeline_spec"]; !ok {
				if existingSpec, ok := e["processor_pipeline_spec"]; ok {
					entry["processor_pipeline_spec"] = existingSpec
				}
			}
			if _, ok := entry["processor_excluded_by_policy"]; !ok {
				if existingExcluded, ok := e["processor_excluded_by_policy"]; ok {
					entry["processor_excluded_by_policy"] = existingExcluded
				}
			}
			out = append(out, entry)
			replaced = true
		}
	}
	if !replaced {
		out = append(out, entry)
	}

	bs, err := json.Marshal(out)
	if err != nil {
		return "", err
	}
	return string(bs), nil
}

func appendControlStatus(raw string, now time.Time, procErr error) (string, error) {
	entries := decodeDocMetaStatus(raw)
	entry := map[string]any{
		"operation":   "doc_processor",
		"start_time":  now.Format(defaultDocMetaStatusTime),
		"ms-used":     int64(0),
		"proc-status": "failed",
		"error":       strings.TrimSpace(procErr.Error()),
	}

	replaced := false
	out := make([]map[string]any, 0, len(entries)+1)
	for _, e := range entries {
		op := strings.ToLower(strings.TrimSpace(asString(e["operation"])))
		if op != "doc_processor" {
			out = append(out, e)
			continue
		}
		if !replaced {
			out = append(out, entry)
			replaced = true
		}
	}
	if !replaced {
		out = append(out, entry)
	}

	bs, err := json.Marshal(out)
	if err != nil {
		return "", err
	}
	return string(bs), nil
}

func (s *ControlService) selectProcessors(ops []string) []Processor {
	return s.selectRunProcessors(s.Processors, ops)
}

func (s *ControlService) selectRunProcessors(processors []Processor, ops []string) []Processor {
	if len(ops) == 0 {
		return processors
	}

	available := make(map[string]Processor, len(processors))
	for _, p := range processors {
		if p == nil {
			continue
		}
		available[canonicalOperationName(p.Name())] = p
	}

	expanded := expandProcessorDependencies(ops)
	selected := make([]Processor, 0, len(expanded))
	seen := make(map[string]struct{}, len(expanded))
	for _, op := range expanded {
		key := canonicalOperationName(op)
		if key == "" {
			continue
		}
		if _, ok := seen[key]; ok {
			continue
		}
		p, ok := available[key]
		if !ok {
			if s.Logger != nil {
				s.Logger.Info("doc processor operation ignored", "operation", op)
			}
			continue
		}
		seen[key] = struct{}{}
		selected = append(selected, p)
	}
	return selected
}

func (s *ControlService) needsMissingChunkingDependency(ctx context.Context, evt LineFileGeneratedEvent, requested map[string]bool) bool {
	if requested["chunking"] || s.InputStore == nil || evt.RecordID <= 0 {
		return false
	}
	needsChunking := false
	for op := range requested {
		if requiresChunkingDependency(op) {
			needsChunking = true
			break
		}
	}
	if !needsChunking {
		return false
	}
	artDir := strings.TrimSpace(os.Getenv("ARTIFACT_DIR"))
	if artDir == "" {
		return false
	}
	rec, err := s.InputStore.GetInputRecord(ctx, evt.RecordID)
	if err != nil {
		return false
	}
	stagingName := strings.TrimSpace(rec.StagingFilename)
	if stagingName == "" {
		stagingName = strings.TrimSpace(evt.Filename)
	}
	artifactBase := buildChunkArtifactBaseName(stagingName, rec.ParserName)
	chunkPath := filepath.Join(artDir, strconv.FormatInt(evt.RecordID/1000, 10), strconv.FormatInt(evt.RecordID, 10), artifactBase+".chunks")
	info, err := os.Stat(chunkPath)
	if err != nil {
		if os.IsNotExist(err) {
			if s.Logger != nil {
				s.Logger.Info("chunk artifact missing; auto-including chunking dependency (ChenWeb#85) (MID-20261201-86)",
					"loc", "MID-20261201-86",
					"record_id", evt.RecordID,
					"chunk_path", chunkPath,
					"requested", evt.Operations,
				)
			}
			return true
		}
		return false
	}
	if info.IsDir() || info.Size() == 0 {
		if s.Logger != nil {
			s.Logger.Info("chunk artifact empty; auto-including chunking dependency (ChenWeb#85) (MID-20261201-99)",
				"loc", "MID-20261201-99",
				"record_id", evt.RecordID,
				"chunk_path", chunkPath,
				"requested", evt.Operations,
			)
		}
		return true
	}
	return false
}

// applyPlanEnforcement drops any already-selected processor named in
// excluded. excluded is empty in plan-only mode, when the resolved pipeline
// declares no explicit Processors, and whenever FinalizeRoutingPlan left a
// suppressive decision shadow-only for lack of an effective D2 clearance --
// i.e. every case that existed before E1-E3 was a no-op here, so this
// changes nothing about that legacy behavior. It only ever removes
// something for a decision FinalizeRoutingPlan actually enforced.
func (s *ControlService) applyPlanEnforcement(processors []Processor, excluded []string) []Processor {
	if len(excluded) == 0 {
		return processors
	}
	excludedSet := make(map[string]bool, len(excluded))
	for _, name := range excluded {
		excludedSet[normalizeRuntimeName(name)] = true
	}
	filtered := make([]Processor, 0, len(processors))
	for _, p := range processors {
		if p == nil || excludedSet[normalizeRuntimeName(p.Name())] {
			continue
		}
		filtered = append(filtered, p)
	}
	return filtered
}

// documentKindFromEnrichedFacts extracts the governed document.doc_kind
// tier-3 facet from resolver-enriched facts, if known. Spec 2026080102
// section 9 requires clearance coverage to key on this governed document
// kind, not the file-format input_doc_type -- a clearance approved for one
// document kind must never be treated as covering a record merely because
// it shares a file format. When the facet is unresolved (nil facts, missing,
// non-known state, or an unexpected value type), the empty string is
// returned, which correctly leaves the subject shadow-only rather than
// falling back to a different key (P5 review 2026080302 finding P5-6).
// resolverAttemptKey derives the P5 two-pass resolver's attempt identity
// from the event that triggered this dispatch. It must be stable across a
// retry/redelivery of the same event (so the classifier's stable-retry-via-
// invocation-id correctly avoids a duplicate LLM call) and distinct across a
// genuinely new processing attempt (so a stale observation is never
// silently reused). A run id cannot serve this purpose: routing must be
// decided before any kb.doc_process_runs row exists (before dispatch).
// evt.Filename -- the just-generated line file's own name -- is
// attempt-unique by construction, since a fresh parse produces a fresh
// file (P5 review 2026080302 finding P5-2).
func resolverAttemptKey(evt LineFileGeneratedEvent) string {
	if filename := strings.TrimSpace(evt.Filename); filename != "" {
		return filename
	}
	// Should not happen for a real LineFileGeneratedEvent, but avoid an
	// empty attempt key: the record id at least gives retries of the same
	// record a stable (if coarser) key.
	return fmt.Sprintf("record-%d", evt.RecordID)
}

// boundedDocumentSample reads a bounded prefix of the already-parsed line
// file's extracted text content (never the raw upload) for classify_document.
// A read failure degrades to an empty sample rather than aborting the
// request -- the classifier already treats an empty/unusable sample the
// same as any other unresolved tier-3 facet (P5 review 2026080302 finding
// P5-2: the call site previously hardcoded an empty string).
func boundedDocumentSample(evt LineFileGeneratedEvent, facts ProductionPlanFacts) string {
	path, err := ResolveInputFilePath(evt, facts.ResultFilename, facts.ParserName, facts.StagingFilename)
	if err != nil || strings.TrimSpace(path) == "" {
		return ""
	}
	return readBoundedDocumentSample(path)
}

// readBoundedDocumentSample reads a bounded prefix of an already-parsed line
// file's extracted text content (never the raw upload). A missing/unreadable
// file degrades to an empty sample.
func readBoundedDocumentSample(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()

	var sb strings.Builder
	sc := bufio.NewScanner(f)
	for sc.Scan() && sb.Len() < DefaultClassifyDocumentMaxSample {
		line, err := parseLine(sc.Text())
		if err != nil || line.Content == "" {
			continue
		}
		if sb.Len() > 0 {
			sb.WriteByte('\n')
		}
		sb.WriteString(line.Content)
	}
	sample := sb.String()
	if len(sample) > DefaultClassifyDocumentMaxSample {
		sample = sample[:DefaultClassifyDocumentMaxSample]
	}
	return sample
}

func documentKindFromEnrichedFacts(enriched semrules.FactSet) string {
	fact, ok := enriched["document.doc_kind"]
	if !ok || fact.State != semrules.FactKnown {
		return ""
	}
	value, ok := fact.Value.(string)
	if !ok {
		return ""
	}
	return value
}

// finalizeRoutingPlan builds a RoutingEnforcementRequest from the already
// resolved plan (E1's pure gate shadow and C1's pure binding selection) and
// asks FinalizeRoutingPlan to turn it into a real effective processor set,
// consulting s.RoutingClearances for every suppressive decision. It is the
// control.go call site for E3's single FinalizeRoutingPlan boundary.
func (s *ControlService) finalizeRoutingPlan(ctx context.Context, plan ProductionProcessorPlan) (RoutingEnforcementResult, error) {
	facts := plan.Facts()
	binding := plan.PipelineBinding()
	snapshot := plan.RoutingSnapshot()
	gateShadow := ProcessorGateShadowPlan{}
	if snapshot != nil {
		gateShadow = snapshot.GateShadow
	}
	baselineSpec, _ := LookupProductionPipeline(DefaultProductionPipelineName)
	req := RoutingEnforcementRequest{
		Mode:                     facts.Mode,
		Explicit:                 facts.ExplicitProcessorOverride,
		PipelineName:             plan.PipelineSpec().Name,
		PipelineVersion:          plan.PipelineSpec().Version,
		DocumentKind:             facts.RoutingFacets.DocKind,
		RequestedProcessors:      facts.RequestedProcessors,
		BindingSource:            binding.Source,
		BindingID:                binding.BindingID,
		BindingName:              binding.RuleName,
		BindingPredicateChecksum: binding.PredicateChecksum,
		SelectedSpec:             plan.PipelineSpec(),
		BaselineSpec:             baselineSpec,
		GateShadow:               gateShadow,
	}
	return FinalizeRoutingPlan(ctx, req, s.RoutingClearances)
}

// raiseRoutingAlarms dedupes and persists operator alarms via
// s.RoutingAlarms. It is a no-op (never blocks/fails the pipeline) when no
// writer is configured or a write fails -- an alarms_errors outage must not
// stop document processing.
func (s *ControlService) raiseRoutingAlarms(ctx context.Context, alarms []RoutingAlarm) {
	if len(alarms) == 0 {
		return
	}
	for _, err := range WriteRoutingAlarms(ctx, s.RoutingAlarms, alarms) {
		if s.Logger != nil {
			s.Logger.Warn("failed writing routing alarm", "error", err)
		}
	}
}

// policyAuditEventKindForAlarm maps a RoutingAlarm's Kind to the
// policyaudit event kind the P5 plan's "conflicts, fallback" checklist item
// asks for. Alarm kinds with no defined event (operator_failure,
// policy_integrity_failure) return ok=false and stay alarm-only, matching
// the plan's event-kind list.
func policyAuditEventKindForAlarm(kind string) (string, bool) {
	switch kind {
	case RoutingAlarmKindBindingConflict:
		return policyaudit.EventBindingConflict, true
	case RoutingAlarmKindGateConflict:
		return policyaudit.EventGateConflict, true
	case RoutingAlarmKindFallbackWarning:
		return policyaudit.EventFallbackApplied, true
	default:
		return "", false
	}
}

// emitAlarmAuditEvent writes the policyaudit event matching a conflict or
// fallback RoutingAlarm (the "conflicts, fallback" P5 plan checklist item),
// at the same decision point that already raised the alarm. Best-effort: a
// write failure is logged, never propagated. A no-op when no PolicyAudit
// writer is configured or the alarm kind has no matching event kind.
func (s *ControlService) emitAlarmAuditEvent(ctx context.Context, recordID, runID int64, pipelineName string, pipelineVersion int, alarm RoutingAlarm) {
	kind, ok := policyAuditEventKindForAlarm(alarm.Kind)
	if !ok || s.PolicyAudit == nil {
		return
	}
	if err := s.PolicyAudit.WriteEvent(ctx, policyaudit.Event{
		Kind: kind, PipelineName: pipelineName, PipelineVersion: pipelineVersion, RunID: runID, RecordID: recordID,
		Detail: map[string]any{"alarm_kind": alarm.Kind, "message": alarm.Message},
	}); err != nil && s.Logger != nil {
		s.Logger.Warn("failed writing policy audit event", "kind", kind, "record_id", recordID, "error", err)
	}
}

// recordRoutingDecisionEvents writes one content-safe policyaudit event per
// suppressive routing decision FinalizeRoutingPlan evaluated -- enforced or
// shadowed -- so operators can reconstruct why a processor did or did not
// run without ever logging document content. Best-effort: a write failure is
// logged, never propagated.
func (s *ControlService) recordRoutingDecisionEvents(ctx context.Context, recordID, runID int64, pipelineName string, pipelineVersion int, result RoutingEnforcementResult) {
	if s.PolicyAudit == nil {
		return
	}
	emit := func(kind string, detail map[string]any) {
		if err := s.PolicyAudit.WriteEvent(ctx, policyaudit.Event{
			Kind: kind, PipelineName: pipelineName, PipelineVersion: pipelineVersion,
			RunID: runID, RecordID: recordID, Detail: detail,
		}); err != nil && s.Logger != nil {
			s.Logger.Warn("failed writing policy audit event", "kind", kind, "record_id", recordID, "error", err)
		}
	}
	for _, processor := range result.ExcludedByGate {
		emit(policyaudit.EventDecisionEnforced, map[string]any{"subject_kind": "processor_rule", "processor": processor})
	}
	for _, processor := range result.ShadowGateExclusions {
		emit(policyaudit.EventDecisionShadowed, map[string]any{"subject_kind": "processor_rule", "processor": processor})
	}
	if result.UsedFallbackPipeline {
		emit(policyaudit.EventDecisionShadowed, map[string]any{"subject_kind": "conditional_binding", "removed_processors": result.ShadowPipelineExclusions, "fallback_pipeline": result.Pipeline.Name})
	} else if len(result.ExcludedByPipeline) > 0 {
		emit(policyaudit.EventDecisionEnforced, map[string]any{"subject_kind": "conditional_binding", "excluded_processors": result.ExcludedByPipeline, "pipeline": result.Pipeline.Name})
	}
}

/*
func requestedOperationsNeedAutoChunking(ops []string) bool {
	if len(ops) == 0 {
		return false
	}
	for _, raw := range ops {
		if canonicalOperationName(raw) == "chunking" {
			return false
		}
	}
	for _, raw := range ops {
		if requiresChunkingDependency(raw) {
			return true
		}
	}
	return false
}

func docProcessorSucceeded(statusRaw string, op string) bool {
	want := canonicalOperationName(op)
	if want == "" {
		return false
	}
	for _, entry := range decodeDocMetaStatus(statusRaw) {
		if canonicalOperationName(asString(entry["operation"])) != want {
			continue
		}
		if statusValue(entry) == "success" {
			return true
		}
	}
	return false
}
*/

func expandProcessorDependencies(ops []string) []string {
	if len(ops) == 0 {
		return nil
	}
	expanded := make([]string, 0, len(ops)+2)
	appendOnce := func(op string) {
		key := canonicalOperationName(op)
		if key == "" {
			return
		}
		for _, existing := range expanded {
			if canonicalOperationName(existing) == key {
				return
			}
		}
		expanded = append(expanded, key)
	}

	hasRequestedChunking := false
	for _, raw := range ops {
		if canonicalOperationName(raw) == "chunking" {
			hasRequestedChunking = true
			break
		}
	}
	for _, raw := range ops {
		op := canonicalOperationName(raw)
		switch op {
		case "chunking", "analyze_images":
			appendOnce("static_analyzer")
		default:
			if !hasRequestedChunking && requiresChunkingDependency(op) {
				appendOnce("static_analyzer")
				appendOnce("chunking")
			}
		}
		appendOnce(op)
	}
	return expanded
}

func requiresChunkingDependency(op string) bool {
	switch canonicalOperationName(op) {
	case "generate_summaries",
		"generate_topics",
		"extract_summaries",
		"generate_scene_blocks",
		"extract_entity",
		"extract_relation",
		"extract_entity_relation",
		"extract_inventory_items",
		"extract_metrics",
		"extract_metrics_simple",
		"extract_provisions",
		"extract_references",
		"extract_products",
		"extract_metric_definitions",
		"extract_product_structure",
		"extract_test_methods",
		"extract_semantic_projections",
		"extract_structured_knowledge":
		return true
	default:
		return false
	}
}

func (s *ControlService) recordRuntimeFault(err error) {
	s.runtimeHealthMu.Lock()
	defer s.runtimeHealthMu.Unlock()
	s.runtimeFaultVersion++
	s.runtimeFault = err
}

// CheckRuntimeHealth revalidates a failed per-run graph without pretending that
// database/broker connectivity proves the worker can construct its processors.
// Healthy processes do not rebuild graphs on every health check.
func (s *ControlService) CheckRuntimeHealth() error {
	s.runtimeHealthMu.Lock()
	fault, version := s.runtimeFault, s.runtimeFaultVersion
	s.runtimeHealthMu.Unlock()
	if fault == nil || s.newRunProcessors == nil {
		return fault
	}
	_, _, err := s.newRunProcessors()
	s.runtimeHealthMu.Lock()
	defer s.runtimeHealthMu.Unlock()
	if s.runtimeFaultVersion == version {
		s.runtimeFault = err
		s.runtimeFaultVersion++
	}
	return s.runtimeFault
}

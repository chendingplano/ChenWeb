package docprocessing

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chendingplano/deepdoc/server/api/attention"
	"github.com/chendingplano/deepdoc/server/api/metricvalue"
	"github.com/chendingplano/deepdoc/server/api/ontology/assertions"
	ontologycandidates "github.com/chendingplano/deepdoc/server/api/ontology/candidates"
	"github.com/chendingplano/deepdoc/server/api/ontology/keywords"
	"github.com/chendingplano/deepdoc/server/api/ontology/names"
	"github.com/chendingplano/deepdoc/server/api/ontology/semid"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/loggerutil"
)

type MetricsProcessor struct {
	InputStore       DocMetadataStore
	Store            MetricsStore
	CandidateSink    OntologyCandidateSink
	ObjectStore      ArtifactObjectsStore
	ObjectReconciler ObjectReconciler
	// Attention records rows whose value semantics stay unresolved for human review; nil skips it.
	Attention                     attention.Recorder
	AmbiguousObjectLLMResolver    AmbiguousObjectLLMResolver
	ResolveAmbiguousMinConfidence float64
	Extractor                     LLMJSONExtractor
	Logger                        ApiTypes.JimoLogger
	ProcLogger                    DocProcLogger
	Now                           func() time.Time
	PromptText                    string
	PromptRef                     string
	PromptPath                    string
	PromptErr                     error
	ModelRef                      string
	ModelCfgPath                  string
	ModelErr                      error
	ModelName                     string
	ModelCfg                      structureModelConfig
	ChunkDir                      string
	MaxTasks                      int
	// Open-value decision (spec metric-open-value-decision). Nil judge: rows are kept.
	OpenValueJudge    openValueJudge
	OpenValueJudgeErr error
	OpenValueDropMinP float64
	// OpenValueProvisionMinP: below it, provision_only vetoes a no_named_quantity drop.
	OpenValueProvisionMinP float64

	// batch state (set by ChunkBatchProcessor.InitChunkBatch)
	batchRecordID  int64
	batchChunks    []Chunk
	batchDocCtx    string
	batchStart     time.Time
	batchMu        sync.Mutex // protects batchLang/batchModelName under concurrent Phase 3
	batchLang      string
	batchModelName string

	batchSkip bool
	// batchFailedChunks counts chunks whose calls failed (under batchMu). An empty result
	// with failed chunks is not "no metrics", so Finalize must not wipe on it.
	batchFailedChunks int

	// extract_metrics_simple batch state: rows, drop-tagged rows and set-aside items of the
	// chunks processed so far (under batchMu), and the run's warm-up gate.
	batchSimple      metricSimpleResult
	simpleWarmup     *metricWarmupGate
	simpleWarmupWait time.Duration
	// simpleAccountErr is the first provider rejection of the account in this batch (under
	// batchMu); later chunks skip their calls, which would be rejected the same way.
	simpleAccountErr error
}

type MetricsStore interface {
	MetricsExist(ctx context.Context, inputRecordID int64) (bool, error)
	DeleteMetricsByInputRecordID(ctx context.Context, inputRecordID int64) (int64, error)
	SaveMetrics(ctx context.Context, req SaveMetricsRequest) (int64, error)
	GetMetricsByInputRecordID(ctx context.Context, inputRecordID int64) ([]map[string]any, error)
}

// nameResolver is the subset of names.Resolver the decorator needs — declared
// here so the decorator is unit-testable without a live DB. The concrete
// *names.Resolver satisfies it. ResolveAndObserve (not the read-only
// ResolveNames) is required: D11 concept auto-creation is exclusively a
// write-path effect (ADR 2026081201 design.md Context) — a resolver that
// never writes can never assign a concept to a metric name seen for the
// first time, which in practice is almost every metric name.
type nameResolver interface {
	ResolveAndObserve(ctx context.Context, req names.ResolveNameRequest, occ names.NameOccurrence) (names.NameResolution, error)
	MatchUnitLabel(ctx context.Context, unit string) (string, error)
}

// ResolvingMetricsStore wraps a MetricsStore so every metric row is resolved
// through names.Resolver before it is persisted (spec §16.3, REQ-3): the one
// seam where the resolver is called, whatever write path reached the store.
// keyword_concept_id is populated from resolution.ConceptID (fast, ungoverned).
// metric_definition_term_id is no longer set here (bug 2026082101 finding 5):
// class/term creation now happens only in associate_semantics, once a metric
// occurrence actually becomes a represented/accepted assertion, not
// speculatively during extraction. Values already written by the extraction
// are never overwritten. extract_metrics itself is untouched — no prompt
// change.
type ResolvingMetricsStore struct {
	Inner    MetricsStore
	Resolver nameResolver
}

// SaveMetrics resolves every metric's name, then persists via Inner (spec
// step 12, REQ-3). A batch resolver error aborts the write.
func (s *ResolvingMetricsStore) SaveMetrics(ctx context.Context, req SaveMetricsRequest) (int64, error) {
	resolved, err := s.resolveAll(ctx, req.Metrics)
	if err != nil {
		return 0, err
	}
	req.Metrics = resolved
	return s.Inner.SaveMetrics(ctx, req)
}

// MetricsExist delegates verbatim to Inner.
func (s *ResolvingMetricsStore) MetricsExist(ctx context.Context, inputRecordID int64) (bool, error) {
	return s.Inner.MetricsExist(ctx, inputRecordID)
}

// DeleteMetricsByInputRecordID delegates verbatim to Inner.
func (s *ResolvingMetricsStore) DeleteMetricsByInputRecordID(ctx context.Context, inputRecordID int64) (int64, error) {
	return s.Inner.DeleteMetricsByInputRecordID(ctx, inputRecordID)
}

// GetMetricsByInputRecordID delegates verbatim to Inner.
func (s *ResolvingMetricsStore) GetMetricsByInputRecordID(ctx context.Context, inputRecordID int64) ([]map[string]any, error) {
	return s.Inner.GetMetricsByInputRecordID(ctx, inputRecordID)
}

// resolveAll resolves each distinct trimmed metric_name (scope "_", the
// metrics pipeline's keyword scope) via ResolveAndObserve — the write-path
// call, required so D11 concept auto-creation actually fires for a name
// seen for the first time (see the nameResolver doc comment) — and
// annotates the metric maps in place. Empty or non-string metric names are
// skipped (not resolved). It no longer auto-creates a governed term for an
// unresolved concept (bug 2026082101 finding 5): term/class creation is
// associate_semantics' job now, triggered once a metric occurrence actually
// becomes a represented/accepted assertion, not speculatively here. A
// resolution error propagates and aborts the batch, which is acceptable for
// a persistence seam (spec §16.3, REQ-3).
func (s *ResolvingMetricsStore) resolveAll(ctx context.Context, metrics []map[string]any) ([]map[string]any, error) {
	if len(metrics) == 0 {
		return metrics, nil
	}
	if err := s.resolveMetricNames(ctx, metrics); err != nil {
		return nil, err
	}
	if err := s.resolveMetricSubjects(ctx, metrics); err != nil {
		return nil, err
	}
	return metrics, nil
}

// resolveMetricNames is resolveAll's metric_name pass, unchanged from before
// this file also resolved metric_subject -- split out so a batch with no
// metric_name values (but real metric_subject values) doesn't short-circuit
// before the subject pass ever runs.
func (s *ResolvingMetricsStore) resolveMetricNames(ctx context.Context, metrics []map[string]any) error {
	seen := make(map[string]bool, len(metrics))
	var order []string
	for _, m := range metrics {
		name := strings.TrimSpace(asString(m["metric_name"]))
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		order = append(order, name)
	}
	if len(order) == 0 {
		return nil
	}
	byName := make(map[string]names.NameResolution, len(order))
	for _, name := range order {
		res, err := s.Resolver.ResolveAndObserve(ctx,
			names.ResolveNameRequest{Name: name, Scope: "_"},
			names.NameOccurrence{ArtifactType: "metric", ArtifactID: name, FieldPath: "metric_name", RawName: name, Scope: "_"},
		)
		if err != nil {
			return err
		}
		byName[name] = res
	}
	for _, m := range metrics {
		name := strings.TrimSpace(asString(m["metric_name"]))
		res, ok := byName[name]
		if !ok {
			continue
		}
		if res.ConceptID != "" {
			if _, exists := m["keyword_concept_id"]; !exists {
				m["keyword_concept_id"] = res.ConceptID
			}
		}
		if res.Status == names.StatusTermResolved {
			if _, exists := m["metric_definition_term_id"]; !exists {
				m["metric_definition_term_id"] = res.TermID
			}
		}
	}
	return nil
}

// resolveMetricSubjects gives metric_subject's class-identity signature
// (openspec change governed-property-normalization) the same real
// keyword-concept resolution metric_name already gets above, just under its
// own dedicated scope ("metric_subject") so a subject string and a
// metric_name string sharing the same characters never collide (concept ids
// are content-hashed as sha256(norm_key|scope) -- different scope, different
// concept space). subject can arrive under either the raw extraction key
// ("subject") or the canonical DB-column key ("metric_subject") depending on
// which stage of the pipeline this metric map came from (see
// metricFieldAliasPairs) -- read whichever is populated.
func (s *ResolvingMetricsStore) resolveMetricSubjects(ctx context.Context, metrics []map[string]any) error {
	seen := make(map[string]bool, len(metrics))
	var order []string
	for _, m := range metrics {
		subject := firstNonEmptyTrimmed(asString(m["metric_subject"]), asString(m["subject"]))
		if subject == "" || seen[subject] {
			continue
		}
		seen[subject] = true
		order = append(order, subject)
	}
	if len(order) == 0 {
		return nil
	}
	bySubject := make(map[string]names.NameResolution, len(order))
	for _, subject := range order {
		res, err := s.Resolver.ResolveAndObserve(ctx,
			names.ResolveNameRequest{Name: subject, Scope: "metric_subject"},
			names.NameOccurrence{ArtifactType: "metric", ArtifactID: subject, FieldPath: "metric_subject", RawName: subject, Scope: "metric_subject"},
		)
		if err != nil {
			return err
		}
		bySubject[subject] = res
	}
	for _, m := range metrics {
		subject := firstNonEmptyTrimmed(asString(m["metric_subject"]), asString(m["subject"]))
		res, ok := bySubject[subject]
		if !ok || res.ConceptID == "" {
			continue
		}
		if _, exists := m["subject_concept_id"]; !exists {
			m["subject_concept_id"] = res.ConceptID
		}
	}
	return nil
}

// newResolvingMetricsStore builds the §16.3 consumer: the concrete store
// wrapped by the resolver-backed decorator. The one place the resolver is
// constructed for the metrics pipeline (spec step 12, REQ-3).
func newResolvingMetricsStore(db *sql.DB) MetricsStore {
	alignments := &keywords.AlignmentsStore{
		Assertions:  assertions.AssertionStore{DB: db},
		DecisionLog: semid.DecisionLogStore{DB: db},
		Scope:       "_",
	}
	return &ResolvingMetricsStore{
		Inner: MetricsSQLStore{DB: db},
		Resolver: names.NewResolverWithAlignments(
			&keywords.KeywordFamily{DB: db, ResolverMode: keywords.ResolverMode()},
			alignments,
		),
	}
}

type metricExtInfoSeed struct {
	Title string
	DocNo string
}

func loadMetricExtInfoSeed(ctx context.Context, db *sql.DB, inputRecordID int64) (metricExtInfoSeed, error) {
	if db == nil || inputRecordID <= 0 {
		return metricExtInfoSeed{}, nil
	}
	const q = `
SELECT
	COALESCE(NULLIF(BTRIM(doc_metadata->>'title'), ''), NULLIF(BTRIM(title), ''), ''),
	COALESCE(NULLIF(BTRIM(doc_metadata->>'doc_no'), ''), NULLIF(BTRIM(doc_no), ''), '')
FROM kb.inputs
WHERE id = $1`
	var seed metricExtInfoSeed
	err := db.QueryRowContext(ctx, q, inputRecordID).Scan(&seed.Title, &seed.DocNo)
	if err == sql.ErrNoRows {
		return metricExtInfoSeed{}, nil
	}
	if err != nil {
		return metricExtInfoSeed{}, err
	}
	return seed, nil
}

func buildMetricExtInfo(language string, existing map[string]any, seed metricExtInfoSeed) map[string]any {
	ext := map[string]any{}
	for k, v := range existing {
		ext[k] = v
	}
	ext["language"] = language
	ext["schema_version"] = "2"
	if strings.TrimSpace(seed.Title) != "" {
		ext["title"] = strings.TrimSpace(seed.Title)
	}
	if strings.TrimSpace(seed.DocNo) != "" {
		ext["doc_no"] = strings.TrimSpace(seed.DocNo)
	}
	return ext
}

type ArtifactObjectsStore interface {
	ReplaceObjectsForRecord(ctx context.Context, recordID int64, artifactType string, objects []ArtifactObject) error
}

type MetricsSQLStore struct {
	DB *sql.DB
}

type SaveMetricsRequest struct {
	InputRecordID int64
	EventID       string
	Language      string
	ModelName     string
	PromptName    string
	Metrics       []map[string]any
}

type metricExtractionResult struct {
	Language         string
	Candidates       int
	Metrics          []map[string]any
	Dropped          []droppedMetricRow
	UncertainMetrics []map[string]any
	ModelName        string
	FallbackCount    int
	LLMCallCount     int
}

// NewMetricsProcessor builds the parts of extract_metrics_simple's processor that do not depend on
// its prompt and model; NewMetricsSimpleProcessor sets those.
func NewMetricsProcessor(inputStore DocMetadataStore, store MetricsStore, extractor LLMJSONExtractor, _ ApiTypes.JimoLogger) *MetricsProcessor {
	logger := loggerutil.CreateDefaultLogger("MID_26042470")
	p := &MetricsProcessor{
		InputStore: inputStore,
		Store:      store,
		Extractor:  extractor,
		Logger:     logger,
		ProcLogger: DocProcLogger{DB: ApiTypes.ProjectDBHandle},
		Now:        time.Now,
		ChunkDir:   strings.TrimSpace(os.Getenv("ARTIFACT_DIR")),
		MaxTasks:   1,
	}
	if ApiTypes.ProjectDBHandle != nil {
		p.CandidateSink = ontologycandidates.CandidateStore{DB: ApiTypes.ProjectDBHandle}
	}
	if resolver, minConfidence, err := NewAmbiguousObjectLLMResolverFromEnv(); err == nil {
		p.AmbiguousObjectLLMResolver = resolver
		p.ResolveAmbiguousMinConfidence = minConfidence
	} else if logger != nil {
		logger.Warn("configure ambiguous object LLM resolver failed", "err", err)
	}
	if ApiTypes.ProjectDBHandle != nil {
		p.Attention = attention.SQLStore{DB: ApiTypes.ProjectDBHandle}
		p.ObjectStore = ArtifactObjectSQLStore{DB: ApiTypes.ProjectDBHandle}
		p.ObjectReconciler = ObjectReconciler{
			Store:     ObjectNodeSQLStore{DB: ApiTypes.ProjectDBHandle},
			Options:   ObjectReconcileOptionsFromEnv(),
			Attention: attention.SQLStore{DB: ApiTypes.ProjectDBHandle},
		}
	}
	p.OpenValueJudge, p.OpenValueJudgeErr = newOpenValueJudgeFromEnv(logger)
	if p.OpenValueJudgeErr != nil {
		logger.Warn("configure open-value decision model failed; open-value rows will be kept", "err", p.OpenValueJudgeErr)
	}
	p.OpenValueDropMinP = openValueDropMinPFromEnv()
	p.OpenValueProvisionMinP = openValueProvisionMinPFromEnv()
	return p
}

func (p *MetricsProcessor) Name() string {
	return metricsSimpleProcessorName
}

func (p *MetricsProcessor) HandleEvent(ctx context.Context, payload []byte) error {
	start := p.Now()
	evt, err := ParseLineFileGeneratedEvent(payload)
	if err != nil {
		p.Logger.Error("parse input file failed", "error", err)
		return fmt.Errorf("(MID_26042457) parse event payload: %w", err)
	}
	ctx = withLLMRecordID(ctx, evt.RecordID)
	if ShouldSkipLineFileGeneratedEvent(evt) {
		p.Logger.Warn("processor skipped")
		return nil
	}
	if p.PromptErr != nil {
		p.Logger.Error("prompt error", "error", p.PromptErr)
		return fmt.Errorf("(MID_26042458) load metric candidates prompt %q: %w", p.PromptRef, p.PromptErr)
	}
	if p.PromptErr != nil {
		p.Logger.Error("prompt error", "error", p.PromptErr)
		return fmt.Errorf("(MID_26042458) load metrics prompt %q: %w", p.PromptRef, p.PromptErr)
	}

	rec, err := p.InputStore.GetInputRecord(ctx, evt.RecordID)
	if err != nil {
		if err == sql.ErrNoRows {
			p.Logger.Error("kb.inputs record not found", "record_id", evt.RecordID)
			return nil
		}
		p.Logger.Error("retrieve record failed", "record_id", evt.RecordID, "error", err)
		return fmt.Errorf("(MID_26042459) load kb.inputs record %d: %w", evt.RecordID, err)
	}
	if p.ModelErr != nil {
		p.Logger.Warn("metrics extraction skipped: mention model config error",
			"record_id", evt.RecordID, "model_ref", p.ModelRef, "error", p.ModelErr)
		p.persistMetricsStatus(ctx, rec, start, p.ModelErr)
		return nil
	}
	if p.ModelErr != nil {
		p.Logger.Warn("metrics extraction skipped: relation model config error",
			"record_id", evt.RecordID, "model_ref", p.ModelRef, "error", p.ModelErr)
		p.persistMetricsStatus(ctx, rec, start, p.ModelErr)
		return nil
	}

	lineFilePath, lineFileErr := ResolveInputFilePath(evt, rec.ResultFilename, rec.ParserName, rec.StagingFilename)
	if lineFileErr != nil {
		p.Logger.Error("resolve input file path failed", "record_id", evt.RecordID, "error", lineFileErr)
		p.persistMetricsStatus(ctx, rec, start, fmt.Errorf("(MID_26042466) resolve line file for record_id=%d: %w", evt.RecordID, lineFileErr))
		return nil
	}

	// Load the source line file so chunk line numbers can be resolved.
	lineBody, readErr := os.ReadFile(lineFilePath)
	if readErr != nil {
		p.Logger.Error("read line file failed", "record_id", evt.RecordID, "path", lineFilePath, "error", readErr)
		procErr := fmt.Errorf("(MID_26042466) read line file for record_id=%d: %w", evt.RecordID, readErr)
		p.persistMetricsStatus(ctx, rec, start, procErr)
		return procErr
	}
	lines, parseErr := ParseInputLines(lineBody)
	if parseErr != nil {
		p.Logger.Error("parse line file failed", "record_id", evt.RecordID, "error", parseErr)
		procErr := fmt.Errorf("(MID_26042467) parse line file for record_id=%d: %w", evt.RecordID, parseErr)
		p.persistMetricsStatus(ctx, rec, start, procErr)
		return procErr
	}

	// Load chunks from the persisted .chunks artifact; chunking must have run first.
	artifactBase := buildChunkArtifactBaseName(rec.StagingFilename, rec.ParserName)
	chunks, chunksErr := loadChunksFromArtifactFile(p.ChunkDir, evt.RecordID, artifactBase+".chunks", lines)
	if chunksErr != nil {
		p.Logger.Error("load chunks file failed", "record_id", evt.RecordID, "error", chunksErr)
		procErr := fmt.Errorf("(MID_26042468) load chunks for record_id=%d: %w", evt.RecordID, chunksErr)
		p.persistMetricsStatus(ctx, rec, start, procErr)
		return procErr
	}
	inputChunks := chunksToBlocks(chunks)
	if len(inputChunks) == 0 {
		procErr := fmt.Errorf("(MID_26042460) no chunks found for record_id=%d", evt.RecordID)
		p.Logger.Error("no chunks", "record_id", evt.RecordID, "chunks_file", artifactBase+".chunks")
		p.persistMetricsStatus(ctx, rec, start, procErr)
		return procErr
	}

	p.persistMetricsInProgressStatus(ctx, rec, start, fmt.Sprintf("0%% (0/%d)", len(inputChunks)))
	result, err := p.extractMetricsSimple(ctx, evt.RecordID, chunks, buildDocContextLine(rec))
	if err != nil {
		if errors.Is(err, ErrPipelineStopped) || isCtxStopped(ctx) {
			p.stopAndPersistMetrics(context.Background(), rec, start)
			return ErrPipelineStopped
		}
		p.persistMetricsStatus(ctx, rec, start, err)
		return fmt.Errorf("(MID_26050701) extractMetrics failed, error:%w", err)
	}
	allMetrics := result.Metrics
	detectedLanguage := result.Language
	if detectedLanguage == "" {
		detectedLanguage = "unknown"
	}
	for i, m := range allMetrics {
		m["metric_id"] = fmt.Sprintf("%d_mtc_%d", evt.RecordID, i+1)
		allMetrics[i] = m
	}
	canonicalizeMetricValueRangeTypes(allMetrics)
	normalizeMetricValueNotation(allMetrics)
	p.applyTableMetricContextsForRecord(rec, evt.RecordID, allMetrics)

	// Preserve the previous extraction until the replacement has passed coverage checks.
	if _, err := p.Store.DeleteMetricsByInputRecordID(ctx, evt.RecordID); err != nil {
		p.persistMetricsStatus(ctx, rec, start, err)
		return fmt.Errorf("(MID_26101602) delete previous metrics: %w", err)
	}
	saveStepStart := time.Now()
	inserted, err := p.Store.SaveMetrics(ctx, SaveMetricsRequest{
		InputRecordID: evt.RecordID,
		EventID:       eventIDFromContext(ctx),
		Language:      detectedLanguage,
		ModelName:     firstNonEmptyTrimmed(result.ModelName, p.ModelName),
		PromptName:    p.PromptRef,
		Metrics:       allMetrics,
	})
	recordProcessorStep(ctx, "5_save_artifacts", saveStepStart, err, nil)
	if err != nil {
		p.persistMetricsStatus(ctx, rec, start, err)
		return fmt.Errorf("(MID_26050703) insert records failed, error:%w", err)
	}
	p.logFinalMetricsSaved(ctx, evt.RecordID, detectedLanguage,
		[]string{firstNonEmptyTrimmed(result.ModelName, p.ModelName)}, p.PromptRef,
		allMetrics, start, p.Now())
	p.linkMetricProvisions(ctx, evt.RecordID)
	p.saveDroppedMetricRows(ctx, evt.RecordID, result.Dropped)

	if err := p.persistMetricObjects(ctx, evt.RecordID, allMetrics); err != nil {
		p.persistMetricsStatus(ctx, rec, start, err)
		return fmt.Errorf("(MID_26050704) persist metric objects failed, error:%w", err)
	}

	if fileErr := p.saveMetricsToFile(evt.RecordID, rec, allMetrics); fileErr != nil {
		p.Logger.Warn("save metrics to file failed", "record_id", evt.RecordID, "error", fileErr)
	}

	// Metric-definition harvesting is mode-independent: it must run whether this
	// processor was invoked via HandleEvent (sequential fallback) or via the
	// chunk-batch path (FinalizeChunkBatch), so kb.ontology_candidates is fed the
	// same way regardless of RUN_DOC_PROCESSOR_CONCURRENT.
	if err := p.harvestMetricDefinitionCandidates(ctx, evt.RecordID, allMetrics); err != nil {
		p.persistMetricsStatus(ctx, rec, start, err)
		return fmt.Errorf("(MID_26081101) %s harvest metric definitions: %w", p.Name(), err)
	}

	// Artifact indexing (search registry, line-overlap connections, connected_artifacts,
	// category_name links, category-path metrics.txt, and hybrid_search links) is
	// intentionally NOT done here. It runs in Phase C (post-process) via
	// PostProcessIndex, after every doc processor finishes, because metric indexing reads
	// other processors' artifacts (semantic_projections, topics, scenes, provisions,
	// entities, inventory_items) that may not exist yet during Phase B.

	p.Logger.Info("metrics extracted",
		"record_id", evt.RecordID,
		"inserted_rows", inserted,
		"metrics_count", len(allMetrics),
		"uncertain_metrics_count", len(result.UncertainMetrics),
		"num_chunks", len(inputChunks),
	)
	p.persistMetricsStatus(ctx, rec, start, nil)
	p.logMetricsSummary(ctx, evt.RecordID, start, p.Now(), result,
		int64(result.Candidates), inserted, len(inputChunks))
	return nil
}

// PostProcessIndex runs the metrics indexing workflow in Phase C, after all doc
// processors have finished. It is invoked by the pipeline controller for every record
// whose pipeline included extract_metrics. Running here (rather than inside HandleEvent)
// guarantees that the artifacts metric indexing depends on — semantic_projections,
// topics, scenes, provisions, entities, inventory_items, and their kb.search_artifacts
// rows — are already present, regardless of Phase B ordering. It is idempotent and safe
// to run for both freshly-extracted and pre-existing (skipped) metrics.
func (p *MetricsProcessor) PostProcessIndex(ctx context.Context, recordID int64) error {
	rec, err := p.InputStore.GetInputRecord(ctx, recordID)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil
		}
		return fmt.Errorf("(MID_26060501) load kb.inputs record %d: %w", recordID, err)
	}

	exists, err := p.Store.MetricsExist(ctx, recordID)
	if err != nil {
		return fmt.Errorf("(MID_26060502) check metrics exist for record %d: %w", recordID, err)
	}
	if !exists {
		return nil
	}

	// Chunks back connected_artifacts.chunks and the has-metrics line-overlap edges. If
	// they cannot be loaded, indexing still proceeds for the remaining outputs.
	chunks, chunkErr := p.loadRecordChunks(rec, recordID)
	if chunkErr != nil {
		p.Logger.Warn("post-process metrics: load chunks failed; indexing without chunk overlap",
			"record_id", recordID, "error", chunkErr)
	}

	if reindexErr := ReindexMetricSearchForRecord(ctx, recordID, p.Logger); reindexErr != nil {
		p.Logger.Warn("reindex metric search registry failed", "record_id", recordID, "error", reindexErr)
	}
	if connErr := WriteLineOverlapConnectionsFromRegistry(ctx, recordID, searchArtifactMetric, RelationHasMetrics, chunks); connErr != nil {
		p.Logger.Warn("write has-metrics connections failed", "record_id", recordID, "error", connErr)
	}
	IndexMetricsForRecord(ctx, recordID, p.ModelName, p.PromptRef, chunks, p.Logger)
	if refreshErr := refreshMetricArtifactFile(ctx, ApiTypes.ProjectDBHandle, p.ChunkDir, recordID, rec); refreshErr != nil {
		p.Logger.Warn("refresh metric artifact failed", "record_id", recordID, "error", refreshErr)
	}

	// ADR 2026081401 DR6: detect an ungoverned value_range_type at the
	// earliest point the information exists, instead of waiting up to three
	// stages later for associate_semantics (which is independently gated by
	// SEMANTIC_ASSOCIATION_ENABLED and may not even run). Runs strictly after
	// the writes above -- extraction/persistence of kb.metrics rows is
	// unchanged regardless of mapping outcome; this only flags what was
	// already written.
	if mappingErr := p.checkValueRangeTypeMappings(ctx, recordID); mappingErr != nil {
		return mappingErr
	}
	return nil
}

// checkValueRangeTypeMappings runs every kb.metrics row just indexed for
// this record through the governed ValueRangeTypeMapper (ADR 2026081401 DR6).
// A miss flags that specific row's value_range_type_error column (the row
// itself is left exactly as extracted -- never dropped) and is accumulated;
// if any misses occurred, one kb.doc_proc_logs assertion_mapping_miss entry
// is written and a non-nil aggregate error is returned, which the Phase C
// harness (control.go runPostProcessIndexing, DR4) turns into a "failed"
// extract_metrics status for this record.
func (p *MetricsProcessor) checkValueRangeTypeMappings(ctx context.Context, recordID int64) error {
	if ApiTypes.ProjectDBHandle == nil {
		return nil
	}
	metrics, err := p.Store.GetMetricsByInputRecordID(ctx, recordID)
	if err != nil {
		return fmt.Errorf("(MID_26081401) load kb.metrics rows for record %d: %w", recordID, err)
	}
	mapper := assertions.NewValueRangeTypeMapper(ApiTypes.ProjectDBHandle)
	var misses []string
	for _, m := range metrics {
		rowID, ok := m["id"].(int64)
		if !ok {
			continue
		}
		rawValueRangeType := strings.TrimSpace(asString(m["value_range_type"]))
		_, status, err := mapper.Lookup(ctx, rawValueRangeType, recordID)
		if err != nil {
			return fmt.Errorf("(MID_26081402) value_range_type lookup for kb.metrics row %d: %w", rowID, err)
		}
		if status != "proposed" {
			continue
		}
		msg := fmt.Sprintf("unmapped value_range_type: %q", rawValueRangeType)
		if _, err := ApiTypes.ProjectDBHandle.ExecContext(ctx,
			`UPDATE kb.metrics SET value_range_type_error = $2 WHERE id = $1`, rowID, msg); err != nil {
			return fmt.Errorf("(MID_26081403) set value_range_type_error for kb.metrics row %d: %w", rowID, err)
		}
		misses = append(misses, rawValueRangeType)
	}
	if len(misses) == 0 {
		return nil
	}
	errMsg := fmt.Sprintf("extract_metrics: %d metric(s) blocked on ungoverned value_range_type vocabulary awaiting review", len(misses))
	extraInfo, _ := json.Marshal(map[string]any{
		"family":     "metric.value_range_type",
		"raw_values": misses,
		"count":      len(misses),
	})
	extraInfoStr := string(extraInfo)
	if logErr := p.ProcLogger.LogAssertionMappingMiss(ctx, DocProcLogRecord{
		DocProcName:   p.Name(),
		RecordID:      &recordID,
		Errors:        &errMsg,
		ExtraInfoJSON: &extraInfoStr,
	}, "extract-metrics.go_MetricsProcessor.checkValueRangeTypeMappings"); logErr != nil && p.Logger != nil {
		p.Logger.Error("failed to write assertion_mapping_miss log", "record_id", recordID, "error", logErr)
	}
	return errors.New(errMsg)
}

func (p *MetricsProcessor) persistMetricObjects(ctx context.Context, recordID int64, metrics []map[string]any) error {
	if p.ObjectStore == nil {
		return nil
	}
	objects := make([]ArtifactObject, 0)
	for _, metric := range metrics {
		metricID := strings.TrimSpace(asString(metric["metric_id"]))
		if metricID == "" {
			continue
		}
		objects = append(objects, normalizeArtifactObjectsForArtifact(recordID, searchArtifactMetric, metricID, metric)...)
	}
	if p.ObjectReconciler.Store != nil && len(objects) > 0 {
		reconciled, err := reconcileArtifactObjectsWithLLM(ctx, objects, p.ObjectReconciler, p.Logger, p.AmbiguousObjectLLMResolver, p.ResolveAmbiguousMinConfidence, objectReconcileLogSink{ProcLogger: p.ProcLogger, DocProcName: p.Name(), CallReason: p.Name()})
		if err != nil {
			return err
		}
		objects = reconciled
	}
	return p.ObjectStore.ReplaceObjectsForRecord(ctx, recordID, searchArtifactMetric, objects)
}

// loadRecordChunks resolves and loads the record's persisted chunk blocks from the
// .chunks artifact, mirroring HandleEvent's loader but without status side effects so it
// is safe to call from the Phase C post-process step.
func (p *MetricsProcessor) loadRecordChunks(rec DocMetadataInputRecord, recordID int64) ([]Block, error) {
	lineFilePath, err := ResolveInputFilePath(LineFileGeneratedEvent{RecordID: recordID}, rec.ResultFilename, rec.ParserName, rec.StagingFilename)
	if err != nil {
		return nil, fmt.Errorf("resolve line file: %w", err)
	}
	lineBody, err := os.ReadFile(lineFilePath)
	if err != nil {
		return nil, fmt.Errorf("read line file: %w", err)
	}
	lines, err := ParseInputLines(lineBody)
	if err != nil {
		return nil, fmt.Errorf("parse line file: %w", err)
	}
	artifactBase := buildChunkArtifactBaseName(rec.StagingFilename, rec.ParserName)
	chunks, err := loadChunksFromArtifactFile(p.ChunkDir, recordID, artifactBase+".chunks", lines)
	if err != nil {
		return nil, fmt.Errorf("load chunks: %w", err)
	}
	return chunksToBlocks(chunks), nil
}

func forceDisableThinking(cfg structureModelConfig) structureModelConfig {
	cfg.ThinkingType = "disabled"
	return cfg
}

func (p *MetricsProcessor) saveMetricsToFile(recordID int64, rec DocMetadataInputRecord, metrics []map[string]any) error {
	if len(metrics) == 0 {
		return nil
	}
	if strings.TrimSpace(p.ChunkDir) == "" {
		return fmt.Errorf("(MID_26042480) missing ARTIFACT_DIR")
	}

	stagingBase := filepath.Base(strings.TrimSpace(rec.StagingFilename))
	filenameRoot := strings.TrimSuffix(stagingBase, filepath.Ext(stagingBase))
	if filenameRoot == "" {
		return fmt.Errorf("(MID_26042481) cannot determine filename root from staging_filename %q", rec.StagingFilename)
	}

	parserName := strings.TrimSpace(rec.ParserName)
	if parserName == "" {
		return fmt.Errorf("(MID_26042482) parser_name is empty for record_id=%d", recordID)
	}

	groupID := recordID / 1000
	dir := filepath.Join(p.ChunkDir, strconv.FormatInt(groupID, 10), strconv.FormatInt(recordID, 10))
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("(MID_26042483) create directory %s: %w", dir, err)
	}

	path := filepath.Join(dir, filenameRoot+"_"+parserName+".metrics")
	bs, err := json.MarshalIndent(metrics, "", "  ")
	if err != nil {
		return fmt.Errorf("(MID_26042484) marshal metrics: %w", err)
	}
	if err := os.WriteFile(path, bs, 0644); err != nil {
		return fmt.Errorf("(MID_26042485) write metrics file %s: %w", path, err)
	}
	return nil
}

type metricsStatusParams struct {
	Operation     string // processor name; empty means extract_metrics
	RecordID      int64
	FileType      string
	InputFilename string
	Start         time.Time
	DurationMs    int64
	ProcStatus    string
	Progress      string
	ProcErr       error
}

func detectMetricsFileType(rec DocMetadataInputRecord) string {
	for _, candidate := range []string{rec.FileName, rec.StagingFilename, rec.ResultFilename} {
		ext := strings.ToLower(strings.TrimSpace(filepath.Ext(strings.TrimSpace(candidate))))
		if ext != "" {
			return strings.TrimPrefix(ext, ".")
		}
	}
	return ""
}

func (p *MetricsProcessor) persistMetricsInProgressStatus(ctx context.Context, rec DocMetadataInputRecord, start time.Time, progress string) {
	if err := updateInputStatusAtomic(ctx, p.InputStore, rec.ID, func(current string) (DocMetadataUpdate, error) {
		statusRaw, err := appendMetricsStatus(current, metricsStatusParams{
			Operation:     p.Name(),
			RecordID:      rec.ID,
			FileType:      detectMetricsFileType(rec),
			InputFilename: strings.TrimSpace(rec.ResultFilename),
			Start:         start,
			DurationMs:    time.Since(start).Milliseconds(),
			ProcStatus:    "in_progress",
			Progress:      progress,
		})
		if err != nil {
			return DocMetadataUpdate{}, err
		}
		return DocMetadataUpdate{StatusRaw: statusRaw}, nil
	}); err != nil {
		p.Logger.Warn("failed persisting metrics in-progress status", "record_id", rec.ID, "error", err)
	}
}

func (p *MetricsProcessor) persistMetricsStatus(ctx context.Context, rec DocMetadataInputRecord, start time.Time, procErr error) {
	errMsg := (*string)(nil)
	if procErr != nil {
		msg := strings.TrimSpace(procErr.Error())
		errMsg = &msg
	}
	if err := updateInputStatusAtomic(ctx, p.InputStore, rec.ID, func(current string) (DocMetadataUpdate, error) {
		statusRaw, err := appendMetricsStatus(current, metricsStatusParams{
			Operation:     p.Name(),
			RecordID:      rec.ID,
			FileType:      detectMetricsFileType(rec),
			InputFilename: strings.TrimSpace(rec.ResultFilename),
			Start:         start,
			DurationMs:    time.Since(start).Milliseconds(),
			ProcErr:       procErr,
		})
		if err != nil {
			return DocMetadataUpdate{}, err
		}
		return DocMetadataUpdate{StatusRaw: statusRaw, ErrorMsg: errMsg}, nil
	}); err != nil {
		p.Logger.Error("failed persisting metrics status", "record_id", rec.ID, "error", err)
	}
}

func (p *MetricsProcessor) stopAndPersistMetrics(ctx context.Context, rec DocMetadataInputRecord, start time.Time) {
	if updateErr := updateInputStatusAtomic(ctx, p.InputStore, rec.ID, func(current string) (DocMetadataUpdate, error) {
		statusRaw, err := appendMetricsStatus(current, metricsStatusParams{
			Operation:     p.Name(),
			RecordID:      rec.ID,
			FileType:      detectMetricsFileType(rec),
			InputFilename: strings.TrimSpace(rec.ResultFilename),
			Start:         start,
			DurationMs:    time.Since(start).Milliseconds(),
			ProcStatus:    "stopped",
		})
		if err != nil {
			return DocMetadataUpdate{}, err
		}
		return DocMetadataUpdate{StatusRaw: statusRaw}, nil
	}); updateErr != nil {
		p.Logger.Error("(MID_26052842) failed persisting metrics stopped status", "record_id", rec.ID, "error", updateErr)
	}
	p.Logger.Info("(MID_26052843) extract_metrics stopped by user request", "record_id", rec.ID)
}

func appendMetricsStatus(raw string, p metricsStatusParams) (string, error) {
	entries := decodeDocMetaStatus(raw)
	operation := firstNonEmptyTrimmed(p.Operation, "extract_metrics")
	entry := map[string]any{
		"record_id":      strconv.FormatInt(p.RecordID, 10),
		"file_type":      strings.ToLower(strings.TrimSpace(p.FileType)),
		"operation":      operation,
		"input_filename": strings.TrimSpace(p.InputFilename),
		"start_time":     p.Start.Format(defaultDocMetaStatusTime),
		"ms_used":        p.DurationMs,
	}
	if progress := strings.TrimSpace(p.Progress); progress != "" {
		entry["progress"] = progress
	}
	if override := strings.TrimSpace(p.ProcStatus); override != "" {
		entry["proc_status"] = override
		if p.ProcErr != nil {
			entry["error"] = strings.TrimSpace(p.ProcErr.Error())
		}
	} else if p.ProcErr == nil {
		entry["proc_status"] = "success"
	} else {
		entry["proc_status"] = "failed"
		entry["error"] = strings.TrimSpace(p.ProcErr.Error())
	}

	replaced := false
	out := make([]map[string]any, 0, len(entries)+1)
	for _, e := range entries {
		op := strings.ToLower(strings.TrimSpace(asString(e["operation"])))
		if op != operation && (operation != "extract_metrics" || op != "extract-metrics") {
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

func normalizeMetricList(items []any) []map[string]any {
	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		raw, ok := item.(map[string]any)
		if !ok {
			continue
		}
		normalized := map[string]any{
			"candidate_id":          strings.TrimSpace(asString(raw["candidate_id"])),
			"metric_name":           strings.TrimSpace(asString(raw["metric_name"])),
			"metric_name_en":        strings.TrimSpace(asString(raw["metric_name_en"])),
			"subject":               strings.TrimSpace(asString(raw["subject"])),
			"subject_en":            strings.TrimSpace(asString(raw["subject_en"])),
			"desc":                  strings.TrimSpace(asString(raw["desc"])),
			"desc_en":               strings.TrimSpace(asString(raw["desc_en"])),
			"context":               strings.TrimSpace(asString(raw["context"])),
			"context_en":            strings.TrimSpace(asString(raw["context_en"])),
			"keywords":              toStringSlice(raw["keywords"]),
			"keywords_en":           toStringSlice(raw["keywords_en"]),
			"location_type":         strings.TrimSpace(asString(raw["location_type"])),
			"unit":                  strings.TrimSpace(asString(raw["unit"])),
			"unit_en":               strings.TrimSpace(asString(raw["unit_en"])),
			"metric_value":          strings.TrimSpace(asString(raw["metric_value"])),
			"value_structure":       normalizeMetricValueStructureForValue(raw["value_structure"], asString(raw["metric_value"])),
			"value_data_type":       strings.TrimSpace(asString(raw["value_data_type"])),
			"value_range_type":      strings.TrimSpace(asString(raw["value_range_type"])),
			"value_class":           strings.TrimSpace(asString(raw["value_class"])),
			"value_class_en":        strings.TrimSpace(asString(raw["value_class_en"])),
			"formula_or_definition": strings.TrimSpace(asString(raw["formula_or_definition"])),
			"threshold_or_target":   strings.TrimSpace(asString(raw["threshold_or_target"])),
			"measurement_frequency": strings.TrimSpace(asString(raw["measurement_frequency"])),
			"condition":             strings.TrimSpace(asString(raw["condition"])),
			"condition_en":          strings.TrimSpace(asString(raw["condition_en"])),
			"value_min":             toOptionalFloat(raw["value_min"]),
			"value_max":             toOptionalFloat(raw["value_max"]),
			"confidence":            toFloat(raw["confidence"]),
			"is_explicit_metric":    toBool(raw["is_explicit_metric"]),
			"table_name_or_section": strings.TrimSpace(asString(raw["table_name_or_section"])),
			"reasoning_tags":        toStringSlice(raw["reasoning_tags"]),
			"metric_categories":     metricCategoryKeysFromValue(raw["metric_categories"]),
			"metric_categories_en":  metricCategoryKeysFromValue(raw["metric_categories_en"]),
			"category_paths":        raw["category_paths"],
			"category_paths_en":     raw["category_paths_en"],
		}
		if objects := objectItemsFromValue(raw["objects"]); len(objects) > 0 {
			normalized["objects"] = objects
		}
		if f, invalid := metricFrameFromValue(raw["frame"]); f != nil || invalid > 0 {
			setMetricRowFrame(normalized, f)
			if invalid > 0 {
				normalized[metricFrameInvalidRolesKey] = invalid
			}
		}
		normalized["source_line_spans"] = normalizeSourceLineSpans(raw["source_line_spans"])
		if refs := tableRowRefsFromValue(raw["source_table_rows"]); len(refs) > 0 {
			normalized["source_table_rows"] = refs
		}
		out = append(out, normalized)
	}
	return out
}

func parseMetricLineSpan(span string) (int, int, bool) {
	span = stripTableRowRefs(strings.TrimSpace(span))
	if span == "" {
		return 0, 0, false
	}
	sepIdx := strings.Index(span, ":")
	if sepIdx < 0 {
		sepIdx = strings.Index(span, "-")
	}
	if sepIdx > 0 {
		parts := []string{span[:sepIdx], span[sepIdx+1:]}
		start, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
		end, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
		if err1 != nil || err2 != nil || start <= 0 || end < start {
			return 0, 0, false
		}
		return start, end, true
	}
	n, err := strconv.Atoi(span)
	if err != nil || n <= 0 {
		return 0, 0, false
	}
	return n, n, true
}

func normalizedMetricCandidateKey(parts ...string) string {
	normalized := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.ToLower(strings.TrimSpace(part))
		part = strings.Join(strings.Fields(part), " ")
		if part != "" {
			normalized = append(normalized, part)
		}
	}
	return strings.Join(normalized, "|")
}

func dedupeFinalMetricRows(metrics []map[string]any) []map[string]any {
	grouped := map[string]map[string]any{}
	order := make([]string, 0, len(metrics))
	for _, metric := range metrics {
		key := normalizedMetricCandidateKey(
			asString(metric["metric_name"]),
			asString(metric["subject"]),
			asString(metric["unit"]),
			asString(metric["metric_value"]),
			strings.Join(normalizeSourceLineSpans(metric["source_line_spans"]), ","),
		) + "|condition=" + metricConditionKey(metric) + "|frame=" + metricFrameIdentityKey(metric) + "|value_structure=" + metricValueStructureKey(metric)
		if existing, ok := grouped[key]; ok {
			mergedSpans := normalizeSourceLineSpans(existing["source_line_spans"])
			for _, span := range normalizeSourceLineSpans(metric["source_line_spans"]) {
				if !slices.Contains(mergedSpans, span) {
					mergedSpans = append(mergedSpans, span)
				}
			}
			existing["source_line_spans"] = mergedSpans
			mergedCategories := metricCategoryKeysFromValue(existing["metric_categories"])
			for _, category := range metricCategoryKeysFromValue(metric["metric_categories"]) {
				mergedCategories = appendUniqueString(mergedCategories, category)
			}
			if len(mergedCategories) > 0 {
				existing["metric_categories"] = mergedCategories
			}
			mergedCategoriesEn := metricCategoryKeysFromValue(existing["metric_categories_en"])
			for _, category := range metricCategoryKeysFromValue(metric["metric_categories_en"]) {
				mergedCategoriesEn = appendUniqueString(mergedCategoriesEn, category)
			}
			if len(mergedCategoriesEn) > 0 {
				existing["metric_categories_en"] = mergedCategoriesEn
			}
			if toFloat(metric["confidence"]) > toFloat(existing["confidence"]) {
				existing["confidence"] = metric["confidence"]
			}
			continue
		}
		cloned := map[string]any{}
		for k, v := range metric {
			cloned[k] = v
		}
		grouped[key] = cloned
		order = append(order, key)
	}
	out := make([]map[string]any, 0, len(order))
	for _, key := range order {
		out = append(out, grouped[key])
	}
	return out
}

// metricDropReasonTags are dropped_candidates reasons (enrich prompt v9+) for candidates that
// must not become rows. The LLM sometimes emits the row anyway, tagged with the reason.
var metricDropReasonTags = map[string]bool{
	"categorical_label":       true,
	"applicability_scope":     true,
	"formula_operand":         true,
	"procedure_count":         true,
	"no_named_quantity":       true,
	"term_definition":         true,
	"document_identifier":     true,
	"activity_schedule":       true,
	"own_table_pointer":       true,
	"obligation_no_property":  true,
	"inspection_requirement":  true,
	"delegated_requirement":   true,
	"qualitative_requirement": true,
	"dataset_record":          true,
}

// dropRowsTaggedWithDropReason splits off rows whose reasoning_tags carry a drop reason.
func dropRowsTaggedWithDropReason(metrics []map[string]any) (kept, dropped []map[string]any) {
	for _, m := range metrics {
		if metricDropReasonTag(m) != "" {
			dropped = append(dropped, m)
		} else {
			kept = append(kept, m)
		}
	}
	return kept, dropped
}

// metricDropReasonTag returns the row's first drop-reason tag, or "".
func metricDropReasonTag(m map[string]any) string {
	for _, tag := range toStringSlice(m["reasoning_tags"]) {
		if t := strings.ToLower(strings.TrimSpace(tag)); metricDropReasonTags[t] {
			return t
		}
	}
	return ""
}

func cloneMetricRows(metrics []map[string]any) []map[string]any {
	if len(metrics) == 0 {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0, len(metrics))
	for _, metric := range metrics {
		out = append(out, cloneMetricMap(metric))
	}
	return out
}

func compactNonEmptyStrings(items []string) []string {
	seen := map[string]struct{}{}
	out := make([]string, 0, len(items))
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		out = append(out, item)
	}
	return out
}

func normalizeSourceLineSpans(value any) []string {
	var items []any
	switch v := value.(type) {
	case []any:
		items = v
	case []string:
		// Already normalized by a prior normalizeSourceLineSpans call; convert back to
		// []any so the parsing/merging logic below can run uniformly.
		items = make([]any, len(v))
		for i, s := range v {
			items[i] = s
		}
	default:
		return nil
	}

	type lineSpan struct{ start, end int }
	spans := make([]lineSpan, 0, len(items))

	for _, item := range items {
		switch v := item.(type) {
		case map[string]any:
			lineNo := int(toFloat(v["line_number"]))
			if lineNo > 0 {
				spans = append(spans, lineSpan{lineNo, lineNo})
			}
		case float64:
			lineNo := int(v)
			if lineNo > 0 {
				spans = append(spans, lineSpan{lineNo, lineNo})
			}
		case string:
			s := strings.TrimSpace(v)
			start, end, ok := parseMetricLineSpan(s)
			if ok {
				spans = append(spans, lineSpan{start, end})
			}
		}
	}

	if len(spans) == 0 {
		return nil
	}

	sort.Slice(spans, func(i, j int) bool {
		if spans[i].start != spans[j].start {
			return spans[i].start < spans[j].start
		}
		return spans[i].end < spans[j].end
	})

	merged := []lineSpan{spans[0]}
	for _, s := range spans[1:] {
		last := &merged[len(merged)-1]
		if s.start <= last.end+1 {
			if s.end > last.end {
				last.end = s.end
			}
		} else {
			merged = append(merged, s)
		}
	}

	out := make([]string, 0, len(merged))
	for _, s := range merged {
		if s.start == s.end {
			out = append(out, strconv.Itoa(s.start))
		} else {
			out = append(out, fmt.Sprintf("%d:%d", s.start, s.end))
		}
	}
	return out
}

func toStringSlice(v any) []string {
	switch x := v.(type) {
	case []any:
		out := make([]string, 0, len(x))
		for _, item := range x {
			s := strings.TrimSpace(asString(item))
			if s != "" {
				out = append(out, s)
			}
		}
		return out
	case []string:
		return trimStringSlice(x)
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return nil
		}
		return []string{s}
	default:
		return nil
	}
}

func metricCategoryKeysFromValue(v any) []string {
	raw := toStringSlice(v)
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		for _, part := range strings.Split(item, ",") {
			key := normalizeCategorySegment(part)
			if key != "" {
				out = appendUniqueString(out, key)
			}
		}
	}
	return out
}

func metricCategoryKeysFromMetric(metric map[string]any) []string {
	keys := metricCategoryKeysFromValue(metric["metric_categories"])
	if len(keys) > 0 {
		return keys
	}
	return metricCategoryKeysFromCategoryPaths(metric["category_paths_en"], metric["category_paths"])
}

func metricCategoryKeysFromCategoryPaths(rawPaths ...any) []string {
	out := []string{}
	for _, raw := range rawPaths {
		for _, entry := range parseCategoryPathsAny(raw) {
			for _, node := range entry.Nodes {
				key := normalizeCategorySegment(node.Name)
				if key != "" {
					out = appendUniqueString(out, key)
				}
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return out
}

func toFloat(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case json.Number:
		f, _ := x.Float64()
		return f
	case string:
		f, _ := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f
	default:
		return 0
	}
}

func toBool(v any) bool {
	b, err := asBool(v, false)
	if err != nil {
		return false
	}
	return b
}

// logExtractMetricsChunk writes one extract_metrics log entry for a single chunk call.
func (p *MetricsProcessor) logExtractMetricsChunk(
	ctx context.Context,
	recordID int64,
	callID string,
	chunkIdx, totalChunks int,
	modelNames []string, promptName string,
	payload map[string]any, callErr error,
	start, end time.Time,
	progress string,
) {
	activity := p.Name()
	candidates, _ := payload["m"].([]any)
	numMetrics := len(candidates)
	extraInfo := map[string]any{
		"chunk":        chunkIdx,
		"total_chunks": totalChunks,
		"num_metrics":  numMetrics,
		"percent":      progress,
	}
	extraBytes, _ := json.Marshal(extraInfo)
	extraStr := string(extraBytes)
	procProgress := progress

	var artifactStr *string
	if payload != nil {
		if bs, err := json.Marshal(payload); err == nil {
			s := string(bs)
			artifactStr = &s
		}
	}
	var errStr *string
	if callErr != nil {
		s := callErr.Error()
		errStr = &s
	}
	cacheHit, cacheMiss := extractorCacheTokens(p.Extractor)
	rec := DocProcLogRecord{
		CallReason:            p.Name(),
		DocProcName:           p.Name(),
		ModelNames:            modelNames,
		PromptName:            promptName,
		RecordID:              int64Ptr(recordID),
		ProcProgress:          &procProgress,
		LLMCallID:             &callID,
		ActivityName:          &activity,
		ArtifactJSON:          artifactStr,
		Errors:                errStr,
		ExtraInfoJSON:         &extraStr,
		MSUsed:                int64Ptr(end.Sub(start).Milliseconds()),
		PromptCacheHitTokens:  cacheHit,
		PromptCacheMissTokens: cacheMiss,
	}
	if err := p.ProcLogger.LogExtractMetrics(ctx, rec, "MID-26052811"); err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			p.Logger.Info("extract_metrics log skipped: doc processor stopped by user request", "call_id", callID)
		} else {
			p.Logger.Warn("failed to write extract_metrics log", "call_id", callID, "error", err)
		}
	}
}

func (p *MetricsProcessor) logFinalMetricsSaved(
	ctx context.Context,
	recordID int64,
	language string,
	modelNames []string,
	promptName string,
	metrics []map[string]any,
	start, end time.Time,
) {
	payload := map[string]any{
		"language": firstNonEmptyTrimmed(language, "unknown"),
		"metrics":  cloneMetricRows(metrics),
	}
	artifactBytes, _ := json.Marshal(payload)
	artifactStr := string(artifactBytes)
	extraInfo := map[string]any{
		"num_metrics": len(metrics),
	}
	extraBytes, _ := json.Marshal(extraInfo)
	extraStr := string(extraBytes)
	progress := "100%"
	activityName := "extract_metrics_final"
	rec := DocProcLogRecord{
		CallReason:    p.Name(),
		DocProcName:   p.Name(),
		ModelNames:    compactNonEmptyStrings(modelNames),
		PromptName:    promptName,
		RecordID:      int64Ptr(recordID),
		ProcProgress:  &progress,
		ActivityName:  &activityName,
		ArtifactJSON:  &artifactStr,
		ExtraInfoJSON: &extraStr,
		MSUsed:        int64Ptr(end.Sub(start).Milliseconds()),
	}
	if err := p.ProcLogger.LogExtractMetrics(ctx, rec, "MID-26071201"); err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			p.Logger.Info("extract_metrics_final log skipped: doc processor stopped by user request", "record_id", recordID)
		} else {
			p.Logger.Warn("failed to write extract_metrics_final log", "record_id", recordID, "error", err)
		}
	}
}

// logMetricsSummary writes one extract_metrics log entry after the processor finishes.
func (p *MetricsProcessor) logMetricsSummary(
	ctx context.Context,
	recordID int64,
	start, end time.Time,
	result metricExtractionResult,
	total_candidates int64,
	inserted int64,
	numChunks int,
) {
	extraInfo := map[string]any{
		"total_candidates":  total_candidates,
		"total_metrics":     inserted,
		"uncertain_metrics": len(result.UncertainMetrics),
		"fallback_count":    result.FallbackCount,
		"llm_call_count":    result.LLMCallCount,
		"num_chunks":        numChunks,
	}
	extraJSON, _ := json.Marshal(extraInfo)
	extraStr := string(extraJSON)

	seen := map[string]struct{}{}
	modelNames := make([]string, 0, 1)
	for _, n := range []string{p.ModelName} {
		n = strings.TrimSpace(n)
		if n == "" {
			continue
		}
		if _, ok := seen[n]; ok {
			continue
		}
		seen[n] = struct{}{}
		modelNames = append(modelNames, n)
	}
	promptName := firstNonEmptyTrimmed(p.PromptRef, p.PromptRef)
	progress := "100%"
	activityName := "extract_metrics_finish"

	rec := DocProcLogRecord{
		CallReason:    p.Name(),
		DocProcName:   p.Name(),
		ModelNames:    modelNames,
		PromptName:    promptName,
		RecordID:      int64Ptr(recordID),
		ProcProgress:  &progress,
		ActivityName:  &activityName,
		ExtraInfoJSON: &extraStr,
		MSUsed:        int64Ptr(end.Sub(start).Milliseconds()),
	}
	if err := p.ProcLogger.LogExtractMetricsSummary(ctx, rec, "MID-26060802"); err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			p.Logger.Info("extract_metrics log skipped: doc processor stopped by user request")
		} else {
			p.Logger.Warn("failed to write extract_metrics log", "error", err)
		}
	}
}

// chunksToBlocks converts Chunk values (from the chunking processor) into Block
// values so that the metrics extractor can process them uniformly. The Mark field
// "o" (overlap) maps to Flag "o"; everything else maps to Flag "n" (normal).
func chunksToBlocks(chunks []Chunk) []Block {
	blocks := make([]Block, 0, len(chunks))
	for _, c := range chunks {
		lines := make([]BlockLine, 0, len(c.Lines))
		for _, ml := range c.Lines {
			flag := "n"
			if strings.EqualFold(strings.TrimSpace(ml.Mark), "o") {
				flag = "o"
			}
			lines = append(lines, BlockLine{
				Flag:       flag,
				LineNumber: ml.Line.LineNo,
				PageNumber: ml.Line.PageNo,
				LineType:   ml.Line.LineType,
				Content:    ml.Line.Content,
			})
		}
		blocks = append(blocks, Block{Index: c.SeqNo, Lines: lines})
	}
	return blocks
}

func (s MetricsSQLStore) ensureMetricsTable(ctx context.Context) error {
	if s.DB == nil {
		return fmt.Errorf("(MID_26042456) db is nil")
	}
	const ddl = `
CREATE SCHEMA IF NOT EXISTS kb;

CREATE TABLE IF NOT EXISTS kb.metrics (
    id BIGSERIAL PRIMARY KEY,
    event_id TEXT,
    input_record_id BIGINT NOT NULL,
    metric_id TEXT,
    metric_name TEXT,
    metric_name_en TEXT,
    source_line_spans JSONB,
    metric_subject TEXT,
    metric_subject_en TEXT,
    metric_desc TEXT,
    metric_desc_en TEXT,
    metric_context TEXT,
    metric_context_en TEXT,
    metric_keywords JSONB,
    metric_keywords_en JSONB,
    model_name TEXT,
    prompt_name TEXT,
    location_type TEXT,
    metric_unit TEXT,
    metric_unit_en TEXT,
    metric_value TEXT,
    value_data_type TEXT,
    value_range_type TEXT,
    value_class TEXT,
    value_class_en TEXT,
    formula_or_definition TEXT,
    threshold_or_target TEXT,
    measurement_frequency TEXT,
    confidence DOUBLE PRECISION,
    is_explicit_metric BOOLEAN,
    table_name_or_section TEXT,
    reasoning_tags JSONB,
    metric_categories TEXT NOT NULL DEFAULT '',
    metric_categories_en TEXT,
    category_paths JSONB,
    category_paths_en JSONB,
    search_document TEXT,
    search_vector TSVECTOR,
    ext_info JSONB,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

ALTER TABLE kb.metrics ADD COLUMN IF NOT EXISTS metric_categories TEXT NOT NULL DEFAULT '';
ALTER TABLE kb.metrics ADD COLUMN IF NOT EXISTS metric_categories_en TEXT;
ALTER TABLE kb.metrics ADD COLUMN IF NOT EXISTS provision_id BIGINT;
ALTER TABLE kb.metrics ADD COLUMN IF NOT EXISTS value_min DOUBLE PRECISION;
ALTER TABLE kb.metrics ADD COLUMN IF NOT EXISTS value_max DOUBLE PRECISION;
ALTER TABLE kb.metrics ADD COLUMN IF NOT EXISTS condition TEXT;
ALTER TABLE kb.metrics ADD COLUMN IF NOT EXISTS condition_en TEXT;
`
	_, err := s.DB.ExecContext(ctx, ddl)
	return err
}

func (s MetricsSQLStore) MetricsExist(ctx context.Context, inputRecordID int64) (bool, error) {
	if err := s.ensureMetricsTable(ctx); err != nil {
		return false, err
	}
	const q = `SELECT 1 FROM kb.metrics WHERE input_record_id = $1 AND ref_mention_id IS NULL LIMIT 1`
	var one int
	err := s.DB.QueryRowContext(ctx, q, inputRecordID).Scan(&one)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

func (s MetricsSQLStore) DeleteMetricsByInputRecordID(ctx context.Context, inputRecordID int64) (int64, error) {
	if err := s.ensureMetricsTable(ctx); err != nil {
		return 0, err
	}
	// Retire evidence first: re-extraction reuses metric_id values (ADR 2026100603).
	evStore := assertions.EvidenceStore{DB: s.DB, Assertions: assertions.AssertionStore{DB: s.DB}}
	retired, err := evStore.RetireMetricEvidenceForRecord(ctx, inputRecordID, "extract_metrics", "metric rows deleted for re-extraction")
	if err != nil {
		return 0, fmt.Errorf("(MID_26100601) retire metric evidence for record_id=%d: %w", inputRecordID, err)
	}
	if retired > 0 {
		loggerutil.CreateDefaultLogger("MID_26100602").Info("retired metric evidence before metric delete",
			"record_id", inputRecordID, "retired_evidence", retired)
	}
	// Resolved reference rows (ref_mention_id set) belong to the reference resolver, not to this
	// extraction (openspec change extract-references-processor): never delete them here.
	res, err := s.DB.ExecContext(ctx, `DELETE FROM kb.metrics WHERE input_record_id = $1 AND ref_mention_id IS NULL`, inputRecordID)
	if err != nil {
		return 0, err
	}
	// Dropped rows are re-created by the re-extraction; drop ids restart at 1
	// (spec metric-row-soft-drop).
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM kb.metrics_dropped WHERE input_record_id = $1`, inputRecordID); err != nil {
		return 0, fmt.Errorf("(MID_26100807) delete dropped metrics for record_id=%d: %w", inputRecordID, err)
	}
	return res.RowsAffected()
}

// GetMetricsByInputRecordID reads every persisted metric row for a record into
// memory so incremental-merge logic (Task 8+) can diff against freshly
// extracted metrics before deciding what to upsert.
func (s MetricsSQLStore) GetMetricsByInputRecordID(ctx context.Context, inputRecordID int64) ([]map[string]any, error) {
	if err := s.ensureMetricsTable(ctx); err != nil {
		return nil, err
	}
	const q = `
SELECT id, metric_id, metric_name, metric_name_en, source_line_spans, metric_subject,
       metric_subject_en, metric_desc, metric_desc_en, metric_context, metric_context_en,
       metric_keywords, metric_keywords_en, metric_unit, metric_unit_en, metric_value,
       value_data_type, value_range_type, value_class, value_class_en,
       formula_or_definition, threshold_or_target, measurement_frequency,
	       metric_categories, metric_categories_en, category_paths, category_paths_en,
	       keyword_concept_id, metric_definition_term_id, subject_concept_id, ext_info,
	       source_table_rows, condition, condition_en, value_min, value_max, frame, value_structure
FROM kb.metrics
WHERE input_record_id = $1 AND ref_mention_id IS NULL`
	rows, err := s.DB.QueryContext(ctx, q, inputRecordID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []map[string]any
	for rows.Next() {
		var (
			id                                                                           int64
			metricID, name, nameEn, subject, subjectEn, desc, descEn, ctx1, ctxEn        sql.NullString
			unit, unitEn, value, valueDataType, valueRangeType, valueClass, valueClassEn sql.NullString
			formula, threshold, freq, categories, categoriesEn, catPaths, catPathsEn     sql.NullString
			keywordConceptID, metricDefinitionTermID, subjectConceptID                   sql.NullString
			spansJSON, keywordsJSON, keywordsEnJSON, extInfoJSON                         sql.NullString
			tableRowsJSON, condition, conditionEn, frameJSON, structureJSON              sql.NullString
			valueMin, valueMax                                                           sql.NullFloat64
		)
		if err := rows.Scan(&id, &metricID, &name, &nameEn, &spansJSON, &subject, &subjectEn,
			&desc, &descEn, &ctx1, &ctxEn, &keywordsJSON, &keywordsEnJSON, &unit, &unitEn, &value,
			&valueDataType, &valueRangeType, &valueClass, &valueClassEn, &formula, &threshold, &freq,
			&categories, &categoriesEn, &catPaths, &catPathsEn, &keywordConceptID,
			&metricDefinitionTermID, &subjectConceptID, &extInfoJSON, &tableRowsJSON,
			&condition, &conditionEn, &valueMin, &valueMax, &frameJSON, &structureJSON); err != nil {
			return nil, err
		}
		m := map[string]any{
			"id": id, "metric_id": metricID.String, "metric_name": name.String,
			"metric_name_en": nameEn.String, "metric_subject": subject.String,
			"metric_subject_en": subjectEn.String, "metric_desc": desc.String,
			"metric_desc_en": descEn.String, "metric_context": ctx1.String,
			"metric_context_en": ctxEn.String, "metric_unit": unit.String,
			"metric_unit_en": unitEn.String, "metric_value": value.String,
			"value_data_type": valueDataType.String, "value_range_type": valueRangeType.String,
			"value_class": valueClass.String, "value_class_en": valueClassEn.String,
			"formula_or_definition": formula.String, "threshold_or_target": threshold.String,
			"measurement_frequency":     freq.String,
			"keyword_concept_id":        keywordConceptID.String,
			"metric_definition_term_id": metricDefinitionTermID.String,
			"subject_concept_id":        subjectConceptID.String,
			"value_structure":           normalizeMetricValueStructure(structureJSON.String),
			"condition":                 condition.String,
			"condition_en":              conditionEn.String,
			"value_min":                 nullFloatValue(valueMin),
			"value_max":                 nullFloatValue(valueMax),
		}
		if f, _ := metricFrameFromValue(frameJSON.String); f != nil {
			m["frame"] = f
		}
		if spansJSON.Valid {
			var spans any
			_ = json.Unmarshal([]byte(spansJSON.String), &spans)
			m["source_line_spans"] = spans
		}
		if keywordsJSON.Valid {
			var kw any
			_ = json.Unmarshal([]byte(keywordsJSON.String), &kw)
			m["metric_keywords"] = kw
		}
		if keywordsEnJSON.Valid {
			var kwEn any
			_ = json.Unmarshal([]byte(keywordsEnJSON.String), &kwEn)
			m["metric_keywords_en"] = kwEn
		}
		if categories.Valid {
			var cats any
			_ = json.Unmarshal([]byte(categories.String), &cats)
			m["metric_categories"] = cats
		}
		if categoriesEn.Valid {
			var catsEn any
			_ = json.Unmarshal([]byte(categoriesEn.String), &catsEn)
			m["metric_categories_en"] = catsEn
		}
		if catPaths.Valid {
			var cp any
			_ = json.Unmarshal([]byte(catPaths.String), &cp)
			m["category_paths"] = cp
		}
		if catPathsEn.Valid {
			var cpEn any
			_ = json.Unmarshal([]byte(catPathsEn.String), &cpEn)
			m["category_paths_en"] = cpEn
		}
		if extInfoJSON.Valid {
			var ext map[string]any
			_ = json.Unmarshal([]byte(extInfoJSON.String), &ext)
			m["ext_info"] = ext
		}
		if refs := parseTableRowRefs(tableRowsJSON.String); len(refs) > 0 {
			m["source_table_rows"] = refs
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s MetricsSQLStore) SaveMetrics(ctx context.Context, req SaveMetricsRequest) (int64, error) {
	if err := s.ensureMetricsTable(ctx); err != nil {
		return 0, err
	}
	if len(req.Metrics) == 0 {
		return 0, nil
	}
	extInfoSeed, err := loadMetricExtInfoSeed(ctx, s.DB, req.InputRecordID)
	if err != nil {
		return 0, err
	}

	const stmt = `
INSERT INTO kb.metrics (
	event_id,
	input_record_id,
	metric_id,
	metric_name,
	metric_name_en,
	source_line_spans,
	metric_subject,
	metric_subject_en,
	metric_desc,
	metric_desc_en,
	metric_context,
	metric_context_en,
	metric_keywords,
	metric_keywords_en,
	model_name,
	prompt_name,
	location_type,
	metric_unit,
	metric_unit_en,
	metric_value,
	value_data_type,
	value_range_type,
	value_class,
	value_class_en,
	formula_or_definition,
	threshold_or_target,
	measurement_frequency,
	confidence,
	is_explicit_metric,
	table_name_or_section,
	reasoning_tags,
	metric_categories,
	metric_categories_en,
	category_paths,
	category_paths_en,
	search_document,
	ext_info,
	keyword_concept_id,
	metric_definition_term_id,
	subject_concept_id,
	source_table_rows,
	condition,
	condition_en,
	value_min,
	value_max,
	frame,
	provision_id,
 value_structure
)
VALUES (
	$1,$2,$3,$4,$5,$6::jsonb,$7,$8,$9,$10,$11,$12,$13::jsonb,$14::jsonb,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27,$28,$29,$30,$31::jsonb,$32,$33,$34::jsonb,$35::jsonb,$36,$37::jsonb,$38,$39,$40,$41::jsonb,
	$42,$43,$44,$45,$46::jsonb,$47,$48::jsonb
)`

	isEnglish := strings.EqualFold(strings.TrimSpace(req.Language), "en") ||
		strings.EqualFold(strings.TrimSpace(req.Language), "english")

	var eventIDVal interface{}
	if id := strings.TrimSpace(req.EventID); id != "" {
		eventIDVal = id
	}

	var inserted int64
	for _, metric := range req.Metrics {
		if err := metricvalue.ValidateForValue(metric["value_structure"], asString(metric["metric_value"])); err != nil {
			return 0, err
		}
		structureSQL, structureErr := metricvalue.SQLValue(metric["value_structure"])
		if structureErr != nil {
			return 0, structureErr
		}
		sourceSpansJSON, _ := json.Marshal(metric["source_line_spans"])
		keywordsJSON, _ := json.Marshal(metric["keywords"])
		reasoningTagsJSON, _ := json.Marshal(metric["reasoning_tags"])
		rowExt, _ := metric["ext_info"].(map[string]any)
		extInfo, _ := json.Marshal(buildMetricExtInfo(req.Language, rowExt, extInfoSeed))

		var (
			metricNameEn  any
			subjectEn     any
			descEn        any
			contextEn     any
			keywordsEnVal any
			unitEn        any
			valueClassEn  any
			conditionEn   any
		)
		if !isEnglish {
			metricNameEn = strings.TrimSpace(asString(metric["metric_name_en"]))
			subjectEn = strings.TrimSpace(asString(metric["subject_en"]))
			descEn = strings.TrimSpace(asString(metric["desc_en"]))
			contextEn = strings.TrimSpace(asString(metric["context_en"]))
			kw, _ := json.Marshal(metric["keywords_en"])
			keywordsEnVal = string(kw)
			unitEn = strings.TrimSpace(asString(metric["unit_en"]))
			valueClassEn = strings.TrimSpace(asString(metric["value_class_en"]))
			conditionEn = strings.TrimSpace(asString(metric["condition_en"]))
		}

		searchDocument := buildMetricSearchDocument(metric, !isEnglish)

		// metric_categories is a TEXT column; store the category keys as a JSON array
		// string so the post-save indexing step can parse them back for category links.
		metricCategoriesJSON, _ := json.Marshal(metricCategoryKeysFromMetric(metric))
		metricCategoriesText := string(metricCategoriesJSON)
		metricCategoriesEnJSON, _ := json.Marshal(metricCategoryKeysFromValue(metric["metric_categories_en"]))
		metricCategoriesEnText := string(metricCategoriesEnJSON)
		categoryPathsJSON, _ := json.Marshal(metric["category_paths"])
		categoryPathsEnJSON, _ := json.Marshal(metric["category_paths_en"])

		// keyword_concept_id / metric_definition_term_id are populated by the
		// ResolvingMetricsStore decorator (spec §16.3, REQ-3). Bind NULL when
		// absent so the two nullable columns stay NULL instead of ''.
		var keywordConceptIDVal any
		if id := strings.TrimSpace(asString(metric["keyword_concept_id"])); id != "" {
			keywordConceptIDVal = id
		}
		var metricDefTermIDVal any
		if id := strings.TrimSpace(asString(metric["metric_definition_term_id"])); id != "" {
			metricDefTermIDVal = id
		}
		// subject_concept_id is populated by the ResolvingMetricsStore
		// decorator, same as keyword_concept_id (openspec change
		// governed-property-normalization).
		var subjectConceptIDVal any
		if id := strings.TrimSpace(asString(metric["subject_concept_id"])); id != "" {
			subjectConceptIDVal = id
		}

		_, err = s.DB.ExecContext(ctx, stmt,
			eventIDVal,
			req.InputRecordID,
			strings.TrimSpace(asString(metric["metric_id"])),
			strings.TrimSpace(asString(metric["metric_name"])),
			metricNameEn,
			string(sourceSpansJSON),
			strings.TrimSpace(asString(metric["subject"])),
			subjectEn,
			strings.TrimSpace(asString(metric["desc"])),
			descEn,
			strings.TrimSpace(asString(metric["context"])),
			contextEn,
			string(keywordsJSON),
			keywordsEnVal,
			strings.TrimSpace(req.ModelName),
			strings.TrimSpace(req.PromptName),
			strings.TrimSpace(asString(metric["location_type"])),
			strings.TrimSpace(asString(metric["unit"])),
			unitEn,
			strings.TrimSpace(asString(metric["metric_value"])),
			strings.TrimSpace(asString(metric["value_data_type"])),
			strings.TrimSpace(asString(metric["value_range_type"])),
			strings.TrimSpace(asString(metric["value_class"])),
			valueClassEn,
			strings.TrimSpace(asString(metric["formula_or_definition"])),
			strings.TrimSpace(asString(metric["threshold_or_target"])),
			strings.TrimSpace(asString(metric["measurement_frequency"])),
			toFloat(metric["confidence"]),
			toBool(metric["is_explicit_metric"]),
			strings.TrimSpace(asString(metric["table_name_or_section"])),
			string(reasoningTagsJSON),
			metricCategoriesText,
			metricCategoriesEnText,
			string(categoryPathsJSON),
			string(categoryPathsEnJSON),
			searchDocument,
			string(extInfo),
			keywordConceptIDVal,
			metricDefTermIDVal,
			subjectConceptIDVal,
			sourceTableRowsSQLValue(metric["source_table_rows"]),
			strings.TrimSpace(asString(metric["condition"])),
			conditionEn,
			metricValueBoundSQLValue(metric["value_min"]),
			metricValueBoundSQLValue(metric["value_max"]),
			metricFrameSQLValue(metric),
			metricProvisionIDSQLValue(metric["provision_id"]), structureSQL,
		)
		if err != nil {
			return inserted, err
		}
		inserted++
	}
	return inserted, nil
}

// ---- Phase C artifact file refresh ----

// loadPersistedMetricArtifactRows loads all metric rows for a record from the DB,
// including connected_artifacts populated by Phase C.
func loadPersistedMetricArtifactRows(ctx context.Context, db *sql.DB, recordID int64) ([]map[string]any, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT metric_id,
		       COALESCE(metric_name, ''),
		       COALESCE(metric_name_en, ''),
		       COALESCE(source_line_spans, '[]'::jsonb),
		       COALESCE(metric_subject, ''),
		       COALESCE(metric_subject_en, ''),
		       COALESCE(metric_desc, ''),
		       COALESCE(metric_desc_en, ''),
		       COALESCE(metric_context, ''),
		       COALESCE(metric_context_en, ''),
		       COALESCE(metric_keywords, '[]'::jsonb),
		       COALESCE(metric_keywords_en, '[]'::jsonb),
		       COALESCE(location_type, ''),
		       COALESCE(metric_unit, ''),
		       COALESCE(metric_unit_en, ''),
		       COALESCE(metric_value, ''),
		       COALESCE(value_data_type, ''),
		       COALESCE(value_range_type, ''),
		       COALESCE(value_class, ''),
		       COALESCE(value_class_en, ''),
		       COALESCE(formula_or_definition, ''),
		       COALESCE(threshold_or_target, ''),
		       COALESCE(measurement_frequency, ''),
		       COALESCE(confidence, 0),
		       COALESCE(is_explicit_metric, false),
		       COALESCE(table_name_or_section, ''),
		       COALESCE(reasoning_tags, '[]'::jsonb),
		       COALESCE(metric_categories, ''),
		       COALESCE(metric_categories_en, ''),
		       COALESCE(category_paths, '[]'::jsonb),
		       COALESCE(category_paths_en, '[]'::jsonb),
		       COALESCE(search_document, ''),
		       kb.connected_artifacts(input_record_id, 'metric', id),
		       COALESCE(source_table_rows::text, ''),
		       COALESCE(condition, ''),
		       COALESCE(condition_en, ''),
		       value_min,
		       value_max, value_structure
		FROM kb.metrics
		WHERE input_record_id = $1 AND ref_mention_id IS NULL
		ORDER BY id`, recordID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []map[string]any
	for rows.Next() {
		var (
			metricID, metricName, metricNameEn        string
			sourceLineSpansRaw                        []byte
			metricSubject, metricSubjectEn            string
			metricDesc, metricDescEn                  string
			metricContext, metricContextEn            string
			metricKeywordsRaw, metricKeywordsEnRaw    []byte
			locationType                              string
			metricUnit, metricUnitEn                  string
			metricValue                               string
			valueDataType, valueRangeType             string
			valueClass, valueClassEn                  string
			formulaOrDef, thresholdOrTarget, measFreq string
			confidence                                float64
			isExplicit                                bool
			tableNameOrSection                        string
			reasoningTagsRaw                          []byte
			metricCategories, metricCategoriesEn      string
			categoryPathsRaw, categoryPathsEnRaw      []byte
			searchDocument                            string
			connectedArtifactsRaw                     []byte
			sourceTableRowsRaw                        string
			condition, conditionEn                    string
			valueMin, valueMax                        sql.NullFloat64
			structureRaw                              []byte
		)
		if err := rows.Scan(
			&metricID, &metricName, &metricNameEn,
			&sourceLineSpansRaw,
			&metricSubject, &metricSubjectEn,
			&metricDesc, &metricDescEn,
			&metricContext, &metricContextEn,
			&metricKeywordsRaw, &metricKeywordsEnRaw,
			&locationType,
			&metricUnit, &metricUnitEn,
			&metricValue,
			&valueDataType, &valueRangeType,
			&valueClass, &valueClassEn,
			&formulaOrDef, &thresholdOrTarget, &measFreq,
			&confidence, &isExplicit, &tableNameOrSection,
			&reasoningTagsRaw,
			&metricCategories, &metricCategoriesEn,
			&categoryPathsRaw, &categoryPathsEnRaw,
			&searchDocument,
			&connectedArtifactsRaw,
			&sourceTableRowsRaw,
			&condition, &conditionEn,
			&valueMin, &valueMax, &structureRaw,
		); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{
			"metric_id":             strings.TrimSpace(metricID),
			"metric_name":           strings.TrimSpace(metricName),
			"metric_name_en":        strings.TrimSpace(metricNameEn),
			"source_line_spans":     jsonColumnToValue(sourceLineSpansRaw, []any{}),
			"metric_subject":        strings.TrimSpace(metricSubject),
			"metric_subject_en":     strings.TrimSpace(metricSubjectEn),
			"metric_desc":           strings.TrimSpace(metricDesc),
			"metric_desc_en":        strings.TrimSpace(metricDescEn),
			"metric_context":        strings.TrimSpace(metricContext),
			"metric_context_en":     strings.TrimSpace(metricContextEn),
			"keywords":              jsonColumnToValue(metricKeywordsRaw, []any{}),
			"keywords_en":           jsonColumnToValue(metricKeywordsEnRaw, []any{}),
			"location_type":         strings.TrimSpace(locationType),
			"metric_unit":           strings.TrimSpace(metricUnit),
			"metric_unit_en":        strings.TrimSpace(metricUnitEn),
			"metric_value":          strings.TrimSpace(metricValue),
			"value_data_type":       strings.TrimSpace(valueDataType),
			"value_range_type":      strings.TrimSpace(valueRangeType),
			"value_class":           strings.TrimSpace(valueClass),
			"value_class_en":        strings.TrimSpace(valueClassEn),
			"formula_or_definition": strings.TrimSpace(formulaOrDef),
			"threshold_or_target":   strings.TrimSpace(thresholdOrTarget),
			"measurement_frequency": strings.TrimSpace(measFreq),
			"confidence":            confidence,
			"is_explicit_metric":    isExplicit,
			"table_name_or_section": strings.TrimSpace(tableNameOrSection),
			"reasoning_tags":        jsonColumnToValue(reasoningTagsRaw, []any{}),
			"metric_categories":     strings.TrimSpace(metricCategories),
			"metric_categories_en":  strings.TrimSpace(metricCategoriesEn),
			"category_paths":        jsonColumnToValue(categoryPathsRaw, []any{}),
			"category_paths_en":     jsonColumnToValue(categoryPathsEnRaw, []any{}),
			"search_document":       strings.TrimSpace(searchDocument),
			"connected_artifacts":   jsonColumnToValue(connectedArtifactsRaw, map[string]any{}),
			"source_table_rows":     parseTableRowRefs(sourceTableRowsRaw),
			"condition":             strings.TrimSpace(condition),
			"condition_en":          strings.TrimSpace(conditionEn),
			"value_min":             nullFloatValue(valueMin),
			"value_max":             nullFloatValue(valueMax),
			"value_structure":       normalizeMetricValueStructure(structureRaw),
		})
	}
	return out, rows.Err()
}

func refreshMetricArtifactFile(ctx context.Context, db *sql.DB, artifactDir string, recordID int64, rec DocMetadataInputRecord) (stepErr error) {
	started := time.Now()
	defer func() { recordProcessorStep(ctx, "8_refresh_artifact_file", started, stepErr, nil) }()
	rows, err := loadPersistedMetricArtifactRows(ctx, db, recordID)
	if err != nil {
		return err
	}
	return writeEntityRelationArtifactFile(artifactDir, recordID, rec, rows, ".metrics", "MID_26060703")
}

// ---- ChunkBatchProcessor implementation ----

// finishMetricRows runs every deterministic step that follows the LLM calls: frames, condition
// inheritance, dedup, value notation and the set-aside stages, in that order. It runs after the
// per-chunk calls. dropped holds the rows the LLM already set aside; tagged the rows it emitted with a drop-reason tag.
func (p *MetricsProcessor) finishMetricRows(ctx context.Context, recordID int64, metrics, tagged []map[string]any, dropped []droppedMetricRow, chunks []Chunk) ([]map[string]any, []droppedMetricRow) {
	p.applyMetricFrames(recordID, "metrics", metrics)
	p.applyMetricFrames(recordID, "tagged", tagged)
	if n := inheritClauseConditions(metrics, chunks); n > 0 {
		p.Logger.Info("pass2: inherited clause-wide condition qualifiers",
			"record_id", recordID, "rows_changed", n)
	}
	if n := inheritServedQuantityConditions(metrics); n > 0 {
		p.Logger.Info("pass2: inherited the served quantity's qualifiers on error/resolution rows",
			"record_id", recordID, "rows_changed", n)
	}
	dropConditionPropertyRepeats(metrics)
	dedupStart := time.Now()
	numBeforeDedup := len(metrics)
	metrics = dedupeFinalMetricRows(metrics)
	recordProcessorStep(ctx, "4_deduplicate", dedupStart, nil, map[string]int{"num_candidates": numBeforeDedup, "num_remaining": len(metrics)})
	canonicalizeMetricValueRangeTypes(metrics)
	normalizeMetricValueNotation(metrics)
	p.logMultiValueMetricRows(ctx, recordID, metrics)

	// Set-aside rows, in stage order (spec metric-row-soft-drop, design D2).
	metrics, specDrops := dropResourceSpecRows(metrics)
	if len(specDrops) > 0 {
		p.Logger.Info("pass2: set aside rows that only state a resource's spec",
			"record_id", recordID, "rows", len(specDrops))
	}
	dropped = append(dropped, specDrops...)
	dropConditionPropertyRepeats(tagged)
	tagged = dedupeFinalMetricRows(tagged)
	canonicalizeMetricValueRangeTypes(tagged)
	normalizeMetricValueNotation(tagged)
	for _, m := range tagged {
		dropped = append(dropped, newDroppedMetricRow(m, metricDropStageLLMTag, metricDropReasonTag(m)))
	}
	metrics, excluded := excludePureRequirements(metrics)
	dropped = append(dropped, excluded...)
	metrics, valueless := excludeRowsWithoutValue(metrics)
	dropped = append(dropped, valueless...)
	if !isCtxStopped(ctx) {
		var judgedOut []droppedMetricRow
		metrics, judgedOut = p.judgeOpenValueRows(ctx, recordID, metrics)
		dropped = append(dropped, judgedOut...)
	}
	return metrics, dropped
}

func (p *MetricsProcessor) InitChunkBatch(ctx context.Context, recordID int64, chunks []Chunk, docCtx string) error {
	if p.PromptErr != nil {
		return fmt.Errorf("(MID_26062750) %s candidate prompt error: %w", p.Name(), p.PromptErr)
	}
	p.batchSkip = p.ModelErr != nil
	if p.batchSkip {
		p.Logger.Warn(p.Name()+" skipped: model config error", "record_id", recordID, "error", p.ModelErr)
		return nil
	}

	force, forceClear := docProcessorFlagsFromContext(ctx)
	p.batchFailedChunks = 0
	p.simpleAccountErr = nil

	p.Logger.Info("metrics InitChunkBatch", "record_id", recordID,
		"force", force, "force_clear", forceClear, "record_stage", "init_batch")

	p.batchStart = p.Now()
	p.batchRecordID = recordID
	p.batchChunks = chunks
	p.batchDocCtx = docCtx
	p.batchLang = "unknown"
	p.batchModelName = strings.TrimSpace(p.ModelName)
	p.batchSimple = metricSimpleResult{}
	p.simpleWarmup = newMetricWarmupGate(p.Now, p.simpleWarmupWait)
	return nil
}

func (p *MetricsProcessor) ProcessChunk(ctx context.Context, chunkIdx int) error {
	if p.batchSkip {
		return nil
	}
	if chunkIdx < 0 || chunkIdx >= len(p.batchChunks) {
		return fmt.Errorf("(MID_26062751) %s chunk index %d out of range (len=%d)", p.Name(), chunkIdx, len(p.batchChunks))
	}
	if isCtxStopped(ctx) {
		return ErrPipelineStopped
	}
	return p.processSimpleChunk(ctx, chunkIdx)
}

func (p *MetricsProcessor) FinalizeChunkBatch(ctx context.Context) error {
	if p.batchSkip {
		return nil
	}
	if p.batchSimple.empty() {
		if p.batchFailedChunks > 0 {
			return fmt.Errorf("(MID-20261118-01) %s: %d of %d chunks failed and the rest found no metrics; existing metrics kept",
				p.Name(), p.batchFailedChunks, len(p.batchChunks))
		}
		deleted, err := p.Store.DeleteMetricsByInputRecordID(ctx, p.batchRecordID)
		if err != nil {
			return fmt.Errorf("%s delete previous metrics: %w", p.Name(), err)
		}
		p.Logger.Info("metrics wipe", "record_id", p.batchRecordID,
			"deleted_rows", deleted, "new_count", 0)
		p.Logger.Info(p.Name()+" batch: no candidates", "record_id", p.batchRecordID)
		p.resolveIncomingReferences(ctx, p.batchRecordID)
		return nil
	}
	if isCtxStopped(ctx) {
		return ErrPipelineStopped
	}
	metrics, dropped := p.finishMetricRows(ctx, p.batchRecordID, p.batchSimple.rows, p.batchSimple.tagged, p.batchSimple.dropped, p.batchChunks)
	if p.batchSimple.language != "" {
		p.batchLang = p.batchSimple.language
	}
	canonicalizeMetricValueRangeTypes(metrics)
	normalizeMetricValueNotation(metrics)
	rec, err := p.InputStore.GetInputRecord(ctx, p.batchRecordID)
	if err != nil {
		return fmt.Errorf("(MID_26062753) %s load record: %w", p.Name(), err)
	}

	for i, m := range metrics {
		m["metric_id"] = fmt.Sprintf("%d_mtc_%d", p.batchRecordID, i+1)
		metrics[i] = m
	}
	p.applyTableMetricContextsForRecord(rec, p.batchRecordID, metrics)
	deleted, err := p.Store.DeleteMetricsByInputRecordID(ctx, p.batchRecordID)
	if err != nil {
		return fmt.Errorf("%s delete previous metrics: %w", p.Name(), err)
	}
	p.Logger.Info("metrics wipe", "record_id", p.batchRecordID,
		"deleted_rows", deleted, "new_count", len(metrics))
	saveStepStart := time.Now()
	_, saveErr := p.Store.SaveMetrics(ctx, SaveMetricsRequest{
		InputRecordID: p.batchRecordID,
		EventID:       eventIDFromContext(ctx),
		Language:      firstNonEmptyTrimmed(p.batchLang, "unknown"),
		ModelName:     firstNonEmptyTrimmed(p.batchModelName, p.ModelName),
		PromptName:    p.PromptRef,
		Metrics:       metrics,
	})
	recordProcessorStep(ctx, "5_save_artifacts", saveStepStart, saveErr, map[string]int{"num_artifacts": len(metrics)})
	if saveErr != nil {
		return fmt.Errorf("(MID_26062754) %s save metrics: %w", p.Name(), saveErr)
	}
	if err := p.persistCurrentMetricObjects(ctx, p.batchRecordID); err != nil {
		return fmt.Errorf("(MID_26062755) %s persist metric objects: %w", p.Name(), err)
	}
	p.logFinalMetricsSaved(ctx, p.batchRecordID, firstNonEmptyTrimmed(p.batchLang, "unknown"),
		[]string{firstNonEmptyTrimmed(p.batchModelName, p.ModelName)}, p.PromptRef,
		metrics, p.batchStart, p.Now())
	p.linkMetricProvisions(ctx, p.batchRecordID)
	p.saveDroppedMetricRows(ctx, p.batchRecordID, dropped)
	if fileErr := p.saveMetricsToFile(p.batchRecordID, rec, metrics); fileErr != nil {
		p.Logger.Warn("save metrics to file failed", "record_id", p.batchRecordID, "error", fileErr)
	}
	if err := p.harvestMetricDefinitionCandidates(ctx, p.batchRecordID, metrics); err != nil {
		return err
	}
	p.resolveIncomingReferences(ctx, p.batchRecordID)
	return nil
}

// resolveIncomingReferences is step 6 of the reference layer (openspec change
// extract-references-processor): after this record's metrics are saved, other records' metric
// references to it are resolved again against them. A failure is logged and never fails
// extract_metrics; the next event on either side resolves again.
func (p *MetricsProcessor) resolveIncomingReferences(ctx context.Context, recordID int64) {
	db := ApiTypes.ProjectDBHandle
	if db == nil {
		return
	}
	sum, err := ResolveIncoming(ctx, db, "metric", recordID)
	if err != nil {
		p.Logger.Warn("metric reference resolution (step 6) failed", "record_id", recordID, "error", err)
		return
	}
	if len(sum) > 0 {
		p.Logger.Info("metric references resolved (step 6)", "record_id", recordID, "outcome", sum)
	}
}

func canonicalizeMetricValueRangeTypes(metrics []map[string]any) {
	for _, metric := range metrics {
		raw := strings.TrimSpace(asString(metric["value_range_type"]))
		if raw == "" {
			continue
		}
		metric["value_range_type"] = assertions.CanonicalMetricValueRangeType(raw)
	}
}

// excludePureRequirements splits enriched rows into those kept as metrics and
// pure requirements (inspection or delegated: nothing to measure), which
// extract_metrics sets aside (spec metric-row-soft-drop, which supersedes the
// discard of spec metric-pure-requirement-exclusion). Range types must already be
// canonical.
func excludePureRequirements(metrics []map[string]any) (kept []map[string]any, excluded []droppedMetricRow) {
	kept = make([]map[string]any, 0, len(metrics))
	for _, m := range metrics {
		kind := metricStatementKind(m)
		if !isPureRequirementKind(kind) {
			kept = append(kept, m)
			continue
		}
		excluded = append(excluded, droppedMetricRow{Row: m, Stage: metricDropStageStatementKind, Reason: kind, Kind: kind})
	}
	return kept, excluded
}

// persistCurrentMetricObjects rebuilds the complete metric-object snapshot
// after a batch write. metric_id is positional, so retaining rows from a
// prior extraction run can silently attach an old subject to a new metric.
func (p *MetricsProcessor) persistCurrentMetricObjects(ctx context.Context, recordID int64) error {
	metrics, err := p.Store.GetMetricsByInputRecordID(ctx, recordID)
	if err != nil {
		return err
	}
	return p.persistMetricObjects(ctx, recordID, metrics)
}

func (p *MetricsProcessor) harvestMetricDefinitionCandidates(ctx context.Context, recordID int64, metrics []map[string]any) error {
	if p.CandidateSink == nil || len(metrics) == 0 {
		return nil
	}
	if err := harvestMetricDefinitions(ctx, recordID, metrics, p.CandidateSink); err != nil {
		return fmt.Errorf("%s harvest metric definitions: %w", p.Name(), err)
	}
	return nil
}

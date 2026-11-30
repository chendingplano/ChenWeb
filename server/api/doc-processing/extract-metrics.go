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
	"github.com/chendingplano/shared/go/api/ApiUtils"
	llmclients "github.com/chendingplano/shared/go/api/llm"
	"github.com/chendingplano/shared/go/api/loggerutil"
)

type MetricsProcessor struct {
	InputStore       DocMetadataStore
	Store            MetricsStore
	CandidateSink    OntologyCandidateSink
	ObjectStore      ArtifactObjectsStore
	ObjectReconciler ObjectReconciler
	// Attention records rows whose value semantics stay unresolved for human review; nil skips it.
	Attention                        attention.Recorder
	AmbiguousObjectLLMResolver       AmbiguousObjectLLMResolver
	ResolveAmbiguousMinConfidence    float64
	Extractor                        LLMJSONExtractor
	Logger                           ApiTypes.JimoLogger
	ProcLogger                       DocProcLogger
	Now                              func() time.Time
	MentionPromptText                string
	MentionPromptRef                 string
	MentionPromptPath                string
	MentionPromptErr                 error
	MentionModelRef                  string
	MentionModelCfgPath              string
	MentionModelErr                  error
	MentionModelName                 string
	MentionModelCfg                  structureModelConfig
	FallbackMentionModelRef          string
	FallbackMentionModelCfgPath      string
	FallbackMentionModelErr          error
	FallbackMentionModelName         string
	FallbackMentionModelCfg          structureModelConfig
	MergeResolvePromptText           string
	MergeResolvePromptRef            string
	MergeResolvePromptPath           string
	MergeResolvePromptErr            error
	MergeResolveModelRef             string
	MergeResolveModelCfgPath         string
	MergeResolveModelErr             error
	MergeResolveModelName            string
	MergeResolveModelCfg             structureModelConfig
	FallbackMergeResolveModelRef     string
	FallbackMergeResolveModelCfgPath string
	FallbackMergeResolveModelErr     error
	FallbackMergeResolveModelName    string
	FallbackMergeResolveModelCfg     structureModelConfig
	RelationPromptText               string
	RelationPromptRef                string
	RelationPromptPath               string
	RelationPromptErr                error
	RelationModelRef                 string
	RelationModelCfgPath             string
	RelationModelErr                 error
	RelationModelName                string
	RelationModelCfg                 structureModelConfig
	PromptText                       string
	PromptRef                        string
	PromptPath                       string
	PromptErr                        error
	ModelRef                         string
	ModelCfgPath                     string
	ModelErr                         error
	ModelName                        string
	ChunkDir                         string
	MetricEnrichGroupSize            int
	MaxTasks                         int
	// Open-value decision (spec metric-open-value-decision). Nil judge: rows are kept.
	OpenValueJudge    openValueJudge
	OpenValueJudgeErr error
	OpenValueDropMinP float64
	// OpenValueProvisionMinP: below it, provision_only vetoes a no_named_quantity drop.
	OpenValueProvisionMinP float64

	// name overrides Name(); simple selects extract_metrics_simple's one call per chunk instead
	// of the two passes (openspec change extract-metrics-simple, extract-metrics-simple.go).
	name   string
	simple bool

	// batch state (set by ChunkBatchProcessor.InitChunkBatch)
	batchRecordID  int64
	batchChunks    []Chunk
	batchDocCtx    string
	batchStart     time.Time
	batchMentions  []metricCandidateMention // Pass 1 accumulator (converted to candidates in Finalize)
	batchMu        sync.Mutex               // protects batchMentions/batchLang/batchModelName under concurrent Phase 3
	batchLang      string
	batchModelName string

	batchSkip            bool
	batchForceClear      bool
	batchExistingMetrics []map[string]any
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

type metricsProgressTracker struct {
	mu        sync.Mutex
	Total     int
	Completed int
}

func (t *metricsProgressTracker) advance() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.Completed < t.Total {
		t.Completed++
	}
	pct := 0
	if t.Total > 0 {
		pct = t.Completed * 100 / t.Total
	}
	return fmt.Sprintf("%d%% (%d/%d)", pct, t.Completed, t.Total)
}

type MetricsStore interface {
	MetricsExist(ctx context.Context, inputRecordID int64) (bool, error)
	DeleteMetricsByInputRecordID(ctx context.Context, inputRecordID int64) (int64, error)
	SaveMetrics(ctx context.Context, req SaveMetricsRequest) (int64, error)
	GetMetricsByInputRecordID(ctx context.Context, inputRecordID int64) ([]map[string]any, error)
	UpsertMetrics(ctx context.Context, req SaveMetricsRequest) (int64, error)
}

// MetricIdentityResolver annotates fresh metrics before incremental merge.
// This is required because the normal resolving store seam runs at upsert,
// after merge classification has already happened.
type MetricIdentityResolver interface {
	ResolveMetricIdentities(ctx context.Context, metrics []map[string]any) error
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

// UpsertMetrics resolves every metric's name, then persists via Inner (spec
// step 12, REQ-3) — the merge path keeps the governed term ids on re-merge.
func (s *ResolvingMetricsStore) UpsertMetrics(ctx context.Context, req SaveMetricsRequest) (int64, error) {
	resolved, err := s.resolveAll(ctx, req.Metrics)
	if err != nil {
		return 0, err
	}
	req.Metrics = resolved
	return s.Inner.UpsertMetrics(ctx, req)
}

// ResolveMetricIdentities annotates fresh metrics before merge. Upsert safely
// repeats resolution later and preserves these already-populated identifiers.
func (s *ResolvingMetricsStore) ResolveMetricIdentities(ctx context.Context, metrics []map[string]any) error {
	_, err := s.resolveAll(ctx, metrics)
	return err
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

type metricCandidateMention struct {
	CandidateID       string
	MetricNameHint    string
	SubjectHint       string
	ObjectHint        string
	ObjectTypeHint    string
	ObjectRoleHint    string
	EvidenceQuote     string
	SourceLineSpans   []string
	UnitHint          string
	ValueHint         string
	ConditionHint     string
	Confidence        float64
	ConfidenceReason  string
	ChunkIndex        int
	HasNormalEvidence bool
}

type metricCandidate struct {
	CandidateID        string
	ChunkIndex         int
	MetricNameHint     string
	SubjectHint        string
	ObjectHint         string
	ObjectTypeHint     string
	ObjectRoleHint     string
	UnitHint           string
	ValueHint          string
	ConditionHint      string
	SupportingMentions []map[string]any
}

type candidateBatch struct {
	chunkIdx   int
	candidates []metricCandidate
}

// metricsPass1Result is the per-chunk candidate-extraction output, promoted from
// the local type in extractMetricsFromChunksWithLLM so batch methods can share it.
type metricsPass1Result struct {
	mentions    []metricCandidateMention
	language    string
	modelName   string
	didFallback bool
}

func groupCandidatesByChunk(candidates []metricCandidate, maxGroupSize int) []candidateBatch {
	if maxGroupSize <= 0 {
		maxGroupSize = 5
	}
	var batches []candidateBatch
	for i := 0; i < len(candidates); {
		chunkIdx := candidates[i].ChunkIndex
		j := i
		for j < len(candidates) && candidates[j].ChunkIndex == chunkIdx && j-i < maxGroupSize {
			j++
		}
		// Never cut between candidates quoting the same evidence (e.g. the cells of one table
		// row): an enrich call that sees only one of them re-emits its siblings' values, and
		// final dedupe cannot merge them when the names differ (计时分度值 vs 分度值).
		for j < len(candidates) && candidates[j].ChunkIndex == chunkIdx &&
			candidateEvidenceKey(candidates[j]) != "" &&
			candidateEvidenceKey(candidates[j]) == candidateEvidenceKey(candidates[j-1]) {
			j++
		}
		batches = append(batches, candidateBatch{chunkIdx: chunkIdx, candidates: candidates[i:j]})
		i = j
	}
	return batches
}

// candidateEvidenceKey identifies a candidate's evidence: its first mention's source lines and
// normalized quote. Empty when the candidate has no quote.
func candidateEvidenceKey(c metricCandidate) string {
	if len(c.SupportingMentions) == 0 {
		return ""
	}
	m := c.SupportingMentions[0]
	quote := normalizedMetricCandidateKey(asString(m["evidence_quote"]))
	if quote == "" {
		return ""
	}
	return strings.Join(normalizeSourceLineSpans(m["source_line_spans"]), ",") + "|" + quote
}

func NewMetricsProcessor(inputStore DocMetadataStore, store MetricsStore, extractor LLMJSONExtractor, _ ApiTypes.JimoLogger) *MetricsProcessor {
	// if logger == nil {
	logger := loggerutil.CreateDefaultLogger("MID_26042470")
	// }
	mentionPromptText, mentionPromptRef, mentionPromptPath, mentionPromptErr := loadProductPromptFromEnvKeys(
		[]string{"EXTRACT_METRIC_CANDIDATES_PROMPT"},
		"prompt-extract-metric-candidates-v30.md",
	)
	relationPromptText, relationPromptRef, relationPromptPath, relationPromptErr := loadProductPromptFromEnvKeys(
		[]string{"ENRICH_METRICS_PROMPT", "EXTRACT_METRICS_PROMPT", "PROMPT_FILE_NAME"},
		"prompt-enrich-metrics-v29.md",
	)
	mentionModelRef, mentionModelCfgPath, mentionModelCfg, mentionModelErr := loadModelConfigFromEnvKeys(
		[]string{"EXTRACT_METRIC_CANDIDATES_MODEL_NAME", "EXTRACT_METRICS_MODEL_NAME"},
		"MODEL_DEF_FILE",
	)
	fallbackMentionModelRef, fallbackMentionModelCfgPath, fallbackMentionModelCfg, fallbackMentionModelErr := loadOptionalModelConfigFromEnv(
		"EXTRACT_METRIC_CANDIDATES_MODEL_FALLBACK",
		"MODEL_DEF_FILE",
	)
	relationModelRef, relationModelCfgPath, relationModelCfg, relationModelErr := loadModelConfigFromEnvKeys(
		[]string{"ENRICH_METRICS_MODEL_NAME", "EXTRACT_METRICS_MODEL_NAME"},
		"MODEL_DEF_FILE",
	)
	mergeResolvePromptText, mergeResolvePromptRef, mergeResolvePromptPath, mergeResolvePromptErr := loadProductPromptFromEnvKeys(
		[]string{"METRIC_MERGE_RESOLVE_PROMPT"},
		"prompt-merge-resolve-metrics-v4.md",
	)
	mergeResolveModelRef, mergeResolveModelCfgPath, mergeResolveModelCfg, mergeResolveModelErr := loadModelConfigFromEnvKeys(
		[]string{"METRIC_MERGE_RESOLVE_MODEL_NAME"},
		"MODEL_DEF_FILE",
	)
	fallbackMergeResolveModelRef, fallbackMergeResolveModelCfgPath, fallbackMergeResolveModelCfg, fallbackMergeResolveModelErr := loadOptionalModelConfigFromEnv(
		"METRIC_MERGE_RESOLVE_MODEL_FALLBACK",
		"MODEL_DEF_FILE",
	)
	enrichGroupSize := 5
	if v, err := strconv.Atoi(strings.TrimSpace(os.Getenv("METRIC_ENRICH_GROUP_SIZE"))); err == nil && v > 0 {
		enrichGroupSize = v
	}
	maxTasks := envInt("EXTRACT_METRICS_MAX_TASKS", 1, 1)
	applyStructureModelConfigToExtractor(extractor, relationModelCfg)
	p := &MetricsProcessor{
		InputStore:                  inputStore,
		Store:                       store,
		Extractor:                   extractor,
		Logger:                      logger,
		ProcLogger:                  DocProcLogger{DB: ApiTypes.ProjectDBHandle},
		Now:                         time.Now,
		MentionPromptText:           mentionPromptText,
		MentionPromptRef:            mentionPromptRef,
		MentionPromptPath:           mentionPromptPath,
		MentionPromptErr:            mentionPromptErr,
		MentionModelRef:             mentionModelRef,
		MentionModelCfgPath:         mentionModelCfgPath,
		MentionModelErr:             mentionModelErr,
		MentionModelName:            mentionModelCfg.ModelName,
		MentionModelCfg:             mentionModelCfg,
		FallbackMentionModelRef:     fallbackMentionModelRef,
		FallbackMentionModelCfgPath: fallbackMentionModelCfgPath,
		FallbackMentionModelErr:     fallbackMentionModelErr,
		FallbackMentionModelName:    fallbackMentionModelCfg.ModelName,
		FallbackMentionModelCfg:     fallbackMentionModelCfg,

		MergeResolvePromptText:           mergeResolvePromptText,
		MergeResolvePromptRef:            mergeResolvePromptRef,
		MergeResolvePromptPath:           mergeResolvePromptPath,
		MergeResolvePromptErr:            mergeResolvePromptErr,
		MergeResolveModelRef:             mergeResolveModelRef,
		MergeResolveModelCfgPath:         mergeResolveModelCfgPath,
		MergeResolveModelErr:             mergeResolveModelErr,
		MergeResolveModelName:            mergeResolveModelCfg.ModelName,
		MergeResolveModelCfg:             mergeResolveModelCfg,
		FallbackMergeResolveModelRef:     fallbackMergeResolveModelRef,
		FallbackMergeResolveModelCfgPath: fallbackMergeResolveModelCfgPath,
		FallbackMergeResolveModelErr:     fallbackMergeResolveModelErr,
		FallbackMergeResolveModelName:    fallbackMergeResolveModelCfg.ModelName,
		FallbackMergeResolveModelCfg:     fallbackMergeResolveModelCfg,

		RelationPromptText:    relationPromptText,
		RelationPromptRef:     relationPromptRef,
		RelationPromptPath:    relationPromptPath,
		RelationPromptErr:     relationPromptErr,
		RelationModelRef:      relationModelRef,
		RelationModelCfgPath:  relationModelCfgPath,
		RelationModelErr:      relationModelErr,
		RelationModelName:     relationModelCfg.ModelName,
		RelationModelCfg:      relationModelCfg,
		PromptText:            relationPromptText,
		PromptRef:             relationPromptRef,
		PromptPath:            relationPromptPath,
		PromptErr:             relationPromptErr,
		ModelRef:              relationModelRef,
		ModelCfgPath:          relationModelCfgPath,
		ModelErr:              relationModelErr,
		ModelName:             relationModelCfg.ModelName,
		ChunkDir:              strings.TrimSpace(os.Getenv("ARTIFACT_DIR")),
		MetricEnrichGroupSize: enrichGroupSize,
		MaxTasks:              maxTasks,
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
	p.forceDisableThinking()
	applyStructureModelConfigToExtractor(extractor, p.RelationModelCfg)
	return p
}

func (p *MetricsProcessor) Name() string {
	if p.name != "" {
		return p.name
	}
	return "extract_metrics"
}

func (p *MetricsProcessor) HandleEvent(ctx context.Context, payload []byte) error {
	p.forceDisableThinking()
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
	if p.MentionPromptErr != nil {
		p.Logger.Error("prompt error", "error", p.MentionPromptErr)
		return fmt.Errorf("(MID_26042458) load metric candidates prompt %q: %w", p.MentionPromptRef, p.MentionPromptErr)
	}
	if p.RelationPromptErr != nil {
		p.Logger.Error("prompt error", "error", p.RelationPromptErr)
		return fmt.Errorf("(MID_26042458) load metrics prompt %q: %w", p.RelationPromptRef, p.RelationPromptErr)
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
	if p.MentionModelErr != nil {
		p.Logger.Warn("metrics extraction skipped: mention model config error",
			"record_id", evt.RecordID, "model_ref", p.MentionModelRef, "error", p.MentionModelErr)
		p.persistMetricsStatus(ctx, rec, start, p.MentionModelErr)
		return nil
	}
	if p.RelationModelErr != nil {
		p.Logger.Warn("metrics extraction skipped: relation model config error",
			"record_id", evt.RecordID, "model_ref", p.RelationModelRef, "error", p.RelationModelErr)
		p.persistMetricsStatus(ctx, rec, start, p.RelationModelErr)
		return nil
	}

	lineFilePath, lineFileErr := ResolveInputFilePath(evt, rec.ResultFilename, rec.ParserName, rec.StagingFilename)
	if lineFileErr != nil {
		p.Logger.Error("resolve input file path failed", "record_id", evt.RecordID, "error", lineFileErr)
		p.persistMetricsStatus(ctx, rec, start, fmt.Errorf("(MID_26042466) resolve line file for record_id=%d: %w", evt.RecordID, lineFileErr))
		return nil
	}

	if !evt.Force && !p.simple {
		exists, err := p.Store.MetricsExist(ctx, evt.RecordID)
		if err != nil {
			p.Logger.Error("check metrics exist failed", "record_id", evt.RecordID, "error", err)
			p.persistMetricsStatus(ctx, rec, start, err)
			return fmt.Errorf("(MID_26050707) failed checking metrics, error:%w, record_id:%d", err, evt.RecordID)
		}
		if exists {
			p.Logger.Info("metrics extraction skipped", "record_id", evt.RecordID, "reason", "metrics already exist and force=false")
			// Indexing (search registry + connections) is deferred to Phase C
			// (PostProcessIndex), which reindexes existing metrics too.
			p.persistMetricsStatus(ctx, rec, start, nil)
			return nil
		}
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
	result, err := p.extractMetricsFromChunksWithLLM(ctx, evt.RecordID, chunks, buildDocContextLine(rec))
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
	if evt.Force || p.simple {
		if _, err := p.Store.DeleteMetricsByInputRecordID(ctx, evt.RecordID); err != nil {
			p.persistMetricsStatus(ctx, rec, start, err)
			return fmt.Errorf("(MID_26101602) delete previous metrics: %w", err)
		}
	}
	saveStepStart := time.Now()
	inserted, err := p.Store.SaveMetrics(ctx, SaveMetricsRequest{
		InputRecordID: evt.RecordID,
		EventID:       eventIDFromContext(ctx),
		Language:      detectedLanguage,
		ModelName:     firstNonEmptyTrimmed(result.ModelName, p.ModelName),
		PromptName:    p.RelationPromptRef,
		Metrics:       allMetrics,
	})
	recordProcessorStep(ctx, "5_save_artifacts", saveStepStart, err, nil)
	if err != nil {
		p.persistMetricsStatus(ctx, rec, start, err)
		return fmt.Errorf("(MID_26050703) insert records failed, error:%w", err)
	}
	p.logFinalMetricsSaved(ctx, evt.RecordID, detectedLanguage,
		[]string{firstNonEmptyTrimmed(result.ModelName, p.ModelName)}, p.RelationPromptRef,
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
	IndexMetricsForRecord(ctx, recordID, p.RelationModelName, p.RelationPromptRef, chunks, p.Logger)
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

func (p *MetricsProcessor) forceDisableThinking() {
	p.MentionModelCfg = forceDisableThinking(p.MentionModelCfg)
	p.FallbackMentionModelCfg = forceDisableThinking(p.FallbackMentionModelCfg)
	p.RelationModelCfg = forceDisableThinking(p.RelationModelCfg)
	p.MergeResolveModelCfg = forceDisableThinking(p.MergeResolveModelCfg)
	p.FallbackMergeResolveModelCfg = forceDisableThinking(p.FallbackMergeResolveModelCfg)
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

/*
func (p *MetricsProcessor) extractMetricsFromLinesWithLLM(ctx context.Context, lines []string) (metricExtractionResult, error) {
	parsedLines := parseMetricInputLines(lines)
	blockLines := make([]BlockLine, 0, len(parsedLines))
	for _, line := range parsedLines {
		blockLines = append(blockLines, BlockLine{
			Flag:       line.Flag,
			LineNumber: line.LineNumber,
			PageNumber: line.PageNumber,
			LineType:   line.LineType,
			Content:    line.Content,
		})
	}
	return p.extractMetricsFromBlocksWithLLM(ctx, []Block{{Index: 1, Lines: blockLines}})
}
*/

func (p *MetricsProcessor) extractMetricsFromChunksWithLLM(
	ctx context.Context,
	record_id int64,
	chunks []Chunk,
	docCtx string) (metricExtractionResult, error) {

	if p.simple {
		return p.extractMetricsSimple(ctx, record_id, chunks, docCtx)
	}

	// Convert to blocks for internal output mapping; chunksToBlocks is 1:1 so
	// chunks[i] and blocks[i] correspond to the same logical unit.
	blocks := chunksToBlocks(chunks)

	maxTasks := p.MaxTasks
	if maxTasks <= 0 {
		maxTasks = 1
	}

	// ── Pass 1: concurrent candidate extraction ──────────────────────────────
	tracker := &metricsProgressTracker{Total: len(chunks)}

	p.Logger.Info("extract metric",
		"record_id", record_id,
		"chunks", len(chunks),
		"model name", p.MentionModelName,
		"prompt", p.MentionPromptRef,
	)
	pass1Results, pass1Err := runConcurrent(ctx, maxTasks, len(chunks), func(concCtx context.Context, i int) (metricsPass1Result, error) {
		origChunk := chunks[i]
		block := blocks[i]
		if isCtxStopped(concCtx) {
			return metricsPass1Result{}, ErrPipelineStopped
		}
		// Canonical chunk InputText (shared, cacheable prefix); schema in the prompt.
		// See ADR 2026062701 §Phase 2.3.
		inputText := canonicalChunkInputText(origChunk.Lines, docCtx)
		taskPrompt := metricCandidateTask(p.MentionPromptText)
		callStart := p.Now()
		p.Logger.Info("extract metrics start",
			"record_id", record_id,
			"chunk", i,
			"total", len(chunks),
			"model name", p.MentionModelName,
			"prompt name", p.MentionPromptRef,
		)
		callID := fmt.Sprintf("%s_p1_b%d", eventIDFromContext(ctx), block.Index)
		payload, modelName, err := p.extractMetricCandidatePayloadWithFallback(concCtx, inputText, taskPrompt)
		annotateMetricCandidatePayload(payload, block.Index)
		progress := tracker.advance()
		p.logExtractMetricsChunk(ctx, record_id, callID, block.Index, len(chunks),
			[]string{strings.TrimSpace(modelName)}, p.MentionPromptRef,
			payload, err, callStart, p.Now(), progress)
		if err != nil {
			if isCtxStopped(concCtx) {
				return metricsPass1Result{}, ErrPipelineStopped
			}
			return metricsPass1Result{}, fmt.Errorf("(MID_26042451) extract metric candidates via llm: %w", err)
		}
		lang := ApiUtils.NormalizeLang(asString(payload["language"]))
		if lang == "chinese" || lang == "中文" || lang == "zh-cn" {
			lang = "zh"
		}
		usedModel := strings.TrimSpace(firstNonEmptyTrimmed(modelName, p.MentionModelName))
		didFallback := strings.TrimSpace(modelName) != strings.TrimSpace(p.MentionModelName)
		raw, _ := payload["candidates"].([]any)
		result := metricsPass1Result{
			mentions:    normalizeMetricCandidateMentions(raw, block),
			language:    lang,
			modelName:   usedModel,
			didFallback: didFallback,
		}
		for _, mention := range result.mentions {
			if len(mention.SourceLineSpans) == 0 {
				p.Logger.Error("pass1: candidate has empty source_line_spans",
					"record_id", record_id,
					"chunk_index", block.Index,
					"metric_name_hint", mention.MetricNameHint,
					"evidence_quote", mention.EvidenceQuote,
				)
			}
		}
		cacheHit, cacheMiss := cacheTokenCounts(p.Extractor)
		p.Logger.Info("extract metrics end  ",
			"record_id", record_id,
			"extracted metrics", len(result.mentions),
			"chunk", i,
			"cache_hit", cacheHit,
			"cache_miss", cacheMiss,
			"ms_used", time.Since(callStart).Milliseconds(),
		)

		return result, nil
	})

	if pass1Err != nil {
		if isCtxStopped(ctx) {
			return metricExtractionResult{}, ErrPipelineStopped
		}
		return metricExtractionResult{}, pass1Err
	}

	// Merge pass1 results in chunk-index order (deterministic)
	mentions := make([]metricCandidateMention, 0, len(chunks))
	detectedLanguage := "unknown"
	usedMentionModel := strings.TrimSpace(p.MentionModelName)
	var fallbackCount int
	llmCallCount := len(chunks)

	for _, r := range pass1Results {
		mentions = append(mentions, r.mentions...)
		if r.language != "" && detectedLanguage == "unknown" {
			detectedLanguage = r.language
		}
		usedMentionModel = strings.TrimSpace(firstNonEmptyTrimmed(r.modelName, usedMentionModel, p.MentionModelName))
		if r.didFallback {
			fallbackCount++
		}
	}

	// ── Step 2 (deterministic): convert mentions to candidates ───────────────
	candidates := mentionsAsCandidates(mentions)
	p.Logger.Info("Metric candidates (merge disabled)",
		"record_id", record_id,
		"mentions_count", len(mentions),
		"candidate_count", len(candidates),
		"record_stage", "post_merge",
	)

	// ── Pass 2: concurrent enrichment batches (delegated to enrichMetricCandidates) ──
	metrics, uncertainMetrics, dropped, enrichErr := p.enrichMetricCandidates(ctx, record_id, candidates, chunks, docCtx)
	if enrichErr != nil {
		if isCtxStopped(ctx) {
			return metricExtractionResult{}, ErrPipelineStopped
		}
		if len(metrics) == 0 || errors.Is(enrichErr, errMetricCandidateCoverage) {
			return metricExtractionResult{}, enrichErr
		}
		p.Logger.Warn("enrich metric batch failed; retaining successful batch results",
			"record_id", record_id,
			"error", enrichErr,
			"successful_metrics", len(metrics),
			"record_stage", "partial_enrichment")
	}

	usedRelationModel := strings.TrimSpace(p.RelationModelName)
	p.Logger.Info("Final metric rows",
		"record_id", record_id,
		"metrics_after_dedup", len(metrics),
		"record_stage", "post_metric_dedup",
	)

	return metricExtractionResult{
		Language:         detectedLanguage,
		Candidates:       len(candidates),
		Metrics:          metrics,
		Dropped:          dropped,
		UncertainMetrics: uncertainMetrics,
		ModelName:        firstNonEmptyTrimmed(usedRelationModel, usedMentionModel, p.RelationModelName, p.ModelName),
		FallbackCount:    fallbackCount,
		LLMCallCount:     llmCallCount,
	}, nil
}

/*
// metricParsedLine mirrors the block format: <flag>\t<line_number>\t<page_number>\t<line_type>\t<content>
type metricParsedLine struct {
	Flag       string `json:"flag"`
	LineNumber int    `json:"line_number"`
	PageNumber int    `json:"page_number"`
	LineType   string `json:"line_type"`
	Content    string `json:"content"`
}

func parseMetricInputLine(line string) (metricParsedLine, bool, error) {
	raw := strings.TrimSpace(line)
	if raw == "" {
		return metricParsedLine{}, false, nil
	}
	// Block format: <flag>\t<line_number>\t<page_number>\t<line_type>\t<content>
	fields := strings.Split(raw, "\t")
	if len(fields) != 5 {
		return metricParsedLine{}, false, fmt.Errorf("expected 5 tab-separated fields, got %d: %q", len(fields), raw)
	}
	flag := strings.TrimSpace(fields[0])
	if flag != "o" && flag != "n" {
		return metricParsedLine{}, false, fmt.Errorf("invalid flag %q (expected 'o' or 'n'): %q", flag, raw)
	}
	lineNo, err := strconv.Atoi(strings.TrimSpace(fields[1]))
	if err != nil || lineNo < 1 {
		return metricParsedLine{}, false, fmt.Errorf("invalid line_number %q: %q", fields[1], raw)
	}
	pageNo, err := strconv.Atoi(strings.TrimSpace(fields[2]))
	if err != nil || pageNo < 1 {
		return metricParsedLine{}, false, fmt.Errorf("invalid page_number %q: %q", fields[2], raw)
	}
	lineType := strings.TrimSpace(fields[3])
	if lineType == "" {
		return metricParsedLine{}, false, fmt.Errorf("empty line_type: %q", raw)
	}
	return metricParsedLine{
		Flag:       flag,
		LineNumber: lineNo,
		PageNumber: pageNo,
		LineType:   lineType,
		Content:    strings.TrimSpace(fields[4]),
	}, true, nil
}

func parseMetricInputLines(lines []string) ([]metricParsedLine, error) {
	parsedLines := make([]metricParsedLine, 0, len(lines))
	for _, raw := range lines {
		line, ok, err := parseMetricInputLine(raw)
		if err != nil {
			return nil, err
		}
		if ok {
			parsedLines = append(parsedLines, line)
		}
	}
	return parsedLines, nil
}
*/

// metricCandidateTask is the pass-1 task prompt (base prompt + output schema).
// The chunk lines are NOT included — they are the canonical InputText (document section)
// under document-first layout, so this chunk's prefix matches the other chunk processors.
// See ADR 2026062701 §Phase 2.3.
func metricCandidateTask(base string) string {
	schema := map[string]any{
		"language": "string",
		"candidates": []map[string]any{{
			"metric_name_hint":  "string",
			"subject_hint":      "string",
			"object_hint":       "string",
			"object_type_hint":  "string",
			"object_role_hint":  "string",
			"evidence_quote":    "string",
			"source_line_spans": []string{"5", "12:14"},
			"unit_hint":         "string",
			"value_hint":        "string",
			"condition_hint":    "string",
			"confidence":        0.0,
			"confidence_reason": "string",
		}},
	}
	schemaJSON, _ := json.Marshal(schema)
	task := "Return JSON only. Use exactly this top-level schema:\n" + string(schemaJSON)
	if strings.TrimSpace(base) == "" {
		return task
	}
	return strings.TrimSpace(base) + "\n\n" + task
}

/*
func buildMetricUserPrompt(lines []string, parsedLines []metricParsedLine) string {
	schema := map[string]any{
		"language": "string",
		"metrics": []map[string]any{{
			"candidate_id":          "string",
			"metric_name":           "string",
			"metric_name_en":        "string",
			"source_line_spans":     []string{"5", "12:14"},
			"subject":               "string",
			"subject_en":            "string",
			"desc":                  "string",
			"desc_en":               "string",
			"context":               "string",
			"context_en":            "string",
			"keywords":              []string{"string"},
			"keywords_en":           []string{"string"},
			"location_type":         "string",
			"unit":                  "string",
			"unit_en":               "string",
			"metric_value":          "string",
			"value_data_type":       "string",
			"value_range_type":      "string",
			"value_class":           "string",
			"value_class_en":        "string",
			"formula_or_definition": "string",
			"threshold_or_target":   "string",
			"measurement_frequency": "string",
			"confidence":            0.0,
			"is_explicit_metric":    true,
			"table_name_or_section": "string",
			"reasoning_tags":        []string{"string"},
			"category_paths": []map[string]any{{
				"category_path": []map[string]any{{
					"name":       "string",
					"keywords":   []string{"string"},
					"confidence": 0.0,
				}},
				"path_keywords":   []string{"string"},
				"path_confidence": 0.0,
			}},
			"category_paths_en": []map[string]any{{
				"category_path": []map[string]any{{
					"name":       "string",
					"keywords":   []string{"string"},
					"confidence": 0.0,
				}},
				"path_keywords":   []string{"string"},
				"path_confidence": 0.0,
			}},
		}},
		"uncertain_metrics": []any{},
	}

	linesJSON, _ := json.Marshal(lines)
	parsedLinesJSON, _ := json.Marshal(parsedLines)
	schemaJSON, _ := json.Marshal(schema)
	return "Return JSON only. Use exactly this top-level schema:\n" + string(schemaJSON) +
		"\n\nInput lines (raw, JSON array):\n" + string(linesJSON) +
		"\n\nParsed line hints (best effort; do not treat as complete):\n" + string(parsedLinesJSON)
}

func buildMetricRelationUserPrompt(candidate metricCandidate) string {
	candidateJSON, _ := json.Marshal(map[string]any{
		"candidate_id":        candidate.CandidateID,
		"metric_name_hint":    candidate.MetricNameHint,
		"subject_hint":        candidate.SubjectHint,
		"unit_hint":           candidate.UnitHint,
		"value_hint":          candidate.ValueHint,
		"supporting_mentions": candidate.SupportingMentions,
	})
	schema := map[string]any{
		"language": "string",
		"metrics": []map[string]any{{
			"metric_name":           "string",
			"metric_name_en":        "string",
			"source_line_spans":     []string{"5", "12:14"},
			"subject":               "string",
			"subject_en":            "string",
			"desc":                  "string",
			"desc_en":               "string",
			"context":               "string",
			"context_en":            "string",
			"keywords":              []string{"string"},
			"keywords_en":           []string{"string"},
			"location_type":         "string",
			"unit":                  "string",
			"unit_en":               "string",
			"metric_value":          "string",
			"value_data_type":       "string",
			"value_range_type":      "string",
			"value_class":           "string",
			"value_class_en":        "string",
			"formula_or_definition": "string",
			"threshold_or_target":   "string",
			"measurement_frequency": "string",
			"confidence":            0.0,
			"is_explicit_metric":    true,
			"table_name_or_section": "string",
			"reasoning_tags":        []string{"string"},
			"metric_categories":     []string{"category_key"},
			"metric_categories_en":  []string{"category_key_en"},
		}},
		"uncertain_metrics": []any{},
	}
	schemaJSON, _ := json.Marshal(schema)
	return "Return JSON only. Use exactly this top-level schema:\n" + string(schemaJSON) +
		"\n\nCandidate:\n" + string(candidateJSON) +
		"\n\nSource lines (JSON array):\n" + blockLinesToJSON(candidate.SupportLines)
}
*/

func buildMetricRelationBatchPrompt(candidates []metricCandidate) string {
	candidatesData := make([]map[string]any, 0, len(candidates))
	for _, c := range candidates {
		candidatesData = append(candidatesData, map[string]any{
			"candidate_id":        c.CandidateID,
			"metric_name_hint":    c.MetricNameHint,
			"subject_hint":        c.SubjectHint,
			"object_hint":         c.ObjectHint,
			"object_type_hint":    c.ObjectTypeHint,
			"object_role_hint":    c.ObjectRoleHint,
			"unit_hint":           c.UnitHint,
			"value_hint":          c.ValueHint,
			"condition_hint":      c.ConditionHint,
			"supporting_mentions": c.SupportingMentions,
		})
	}
	candidatesJSON, _ := json.Marshal(candidatesData)
	schema := map[string]any{
		"language": "string",
		"metrics": []map[string]any{{
			"candidate_id":          "string",
			"metric_name":           "string",
			"metric_name_en":        "string",
			"source_line_spans":     []string{"5", "12:14"},
			"source_table_rows":     []string{"116#r1"},
			"subject":               "string",
			"subject_en":            "string",
			"desc":                  "string",
			"desc_en":               "string",
			"context":               "string",
			"context_en":            "string",
			"keywords":              []string{"string"},
			"keywords_en":           []string{"string"},
			"location_type":         "string",
			"unit":                  "string",
			"unit_en":               "string",
			"metric_value":          "string",
			"value_structure":       map[string]any{"kind": "alternatives|required_points|composite|expression|unresolved", "values": []string{"10", "20"}},
			"value_data_type":       "string",
			"value_range_type":      "string",
			"value_class":           "string",
			"value_class_en":        "string",
			"formula_or_definition": "string",
			"value_min":             0.0,
			"value_max":             0.0,
			"condition":             "string",
			"condition_en":          "string",
			"frame": map[string]any{
				"uses": []map[string]any{{"role": "agent|material|apparatus|reagent|medium|sample|device",
					"name": "string", "name_en": "string",
					"spec": []map[string]any{{"property": "string", "property_en": "string", "value": "string", "unit": "string"}}}},
				"method":    []map[string]any{{"label": "string", "value": "string", "label_en": "string", "value_en": "string"}},
				"procedure": map[string]any{"step": "string", "stage": "string", "stage_en": "string", "after": "string", "after_en": "string"},
			},
			"threshold_or_target":   "string",
			"measurement_frequency": "string",
			"confidence":            0.0,
			"is_explicit_metric":    true,
			"table_name_or_section": "string",
			"reasoning_tags":        []string{"string"},
			"metric_categories":     []string{"category_key"},
			"metric_categories_en":  []string{"category_key_en"},
			"objects": []map[string]any{{
				"object_name":       "string",
				"object_name_en":    "string",
				"object_name_zh":    "string",
				"language":          "string",
				"object_type":       "equipment|material|system|process|organization|person|place|document|concept|other",
				"object_role":       "measured_object|regulated_object|requirement_target|inventory_item|component|parent_system|self|other",
				"aliases":           []string{"string"},
				"acronyms":          []string{"string"},
				"description":       "string",
				"evidence_quote":    "string",
				"source_line_spans": []string{"5", "12:14"},
				"confidence":        0.0,
			}},
		}},
		"value_review_decisions": []map[string]any{{"candidate_id": "string", "action": "split|keep|unresolved", "reason": "string"}},
		"uncertain_metrics":      []any{},
		"dropped_candidates":     []map[string]any{{"candidate_id": "string", "reason": "string"}},
	}
	schemaJSON, _ := json.Marshal(schema)
	// No source-lines section here: the caller sends the full chunk (all of a candidate's
	// SupportLines is that candidate's whole originating chunk, see mentionsAsCandidates)
	// as the canonicalChunkInputText document, so the LLM already sees every line with its
	// page/line number. Duplicating a merged subset here would just add uncached tokens.
	return "Return JSON only. Use exactly this top-level schema:\n" + string(schemaJSON) +
		"\n\nCandidates:\n" + string(candidatesJSON)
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

func normalizeMetricCandidateMentions(items []any, block Block) []metricCandidateMention {
	out := make([]metricCandidateMention, 0, len(items))
	for _, item := range items {
		raw, ok := item.(map[string]any)
		if !ok {
			continue
		}
		spans := normalizeSourceLineSpans(raw["source_line_spans"])
		quote := strings.TrimSpace(asString(raw["evidence_quote"]))
		out = append(out, metricCandidateMention{
			CandidateID:       firstNonEmptyTrimmed(strings.TrimSpace(asString(raw["candidate_id"])), fmt.Sprintf("%d_%d", block.Index, len(out)+1)),
			MetricNameHint:    strings.TrimSpace(asString(raw["metric_name_hint"])),
			SubjectHint:       strings.TrimSpace(asString(raw["subject_hint"])),
			ObjectHint:        strings.TrimSpace(asString(raw["object_hint"])),
			ObjectTypeHint:    strings.TrimSpace(asString(raw["object_type_hint"])),
			ObjectRoleHint:    strings.TrimSpace(asString(raw["object_role_hint"])),
			EvidenceQuote:     quote,
			SourceLineSpans:   spans,
			UnitHint:          strings.TrimSpace(asString(raw["unit_hint"])),
			ValueHint:         strings.TrimSpace(asString(raw["value_hint"])),
			ConditionHint:     strings.TrimSpace(asString(raw["condition_hint"])),
			Confidence:        toFloat(raw["confidence"]),
			ConfidenceReason:  strings.TrimSpace(asString(raw["confidence_reason"])),
			ChunkIndex:        block.Index,
			HasNormalEvidence: metricCandidateHasNormalEvidence(block, spans, quote),
		})
	}
	return out
}

func annotateMetricCandidatePayload(payload map[string]any, chunkID int) {
	if payload == nil {
		return
	}
	rawItems, ok := payload["candidates"].([]any)
	if !ok {
		return
	}
	annotated := make([]any, 0, len(rawItems))
	for i, item := range rawItems {
		raw, ok := item.(map[string]any)
		if !ok {
			annotated = append(annotated, item)
			continue
		}
		cloned := cloneMetricMap(raw)
		if strings.TrimSpace(asString(cloned["candidate_id"])) == "" {
			cloned["candidate_id"] = fmt.Sprintf("%d_%d", chunkID, i+1)
		}
		annotated = append(annotated, cloned)
	}
	payload["candidates"] = annotated
}

func metricCandidateHasNormalEvidence(block Block, spans []string, quote string) bool {
	lineNums := make(map[int]struct{})
	for _, span := range spans {
		start, end, ok := parseMetricLineSpan(span)
		if !ok {
			continue
		}
		for i := start; i <= end; i++ {
			lineNums[i] = struct{}{}
		}
	}
	for _, line := range block.Lines {
		if line.Flag != "n" {
			continue
		}
		if len(lineNums) == 0 {
			if quote == "" || strings.Contains(strings.ToLower(line.Content), strings.ToLower(quote)) {
				return true
			}
			continue
		}
		if _, ok := lineNums[line.LineNumber]; ok {
			return true
		}
	}
	return false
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

func mentionsAsCandidates(mentions []metricCandidateMention) []metricCandidate {
	out := make([]metricCandidate, 0, len(mentions))
	for _, mention := range mentions {
		if !mention.HasNormalEvidence {
			continue
		}
		out = append(out, metricCandidate{
			CandidateID:    firstNonEmptyTrimmed(mention.CandidateID, fmt.Sprintf("%d_%d", mention.ChunkIndex, len(out)+1)),
			ChunkIndex:     mention.ChunkIndex,
			MetricNameHint: mention.MetricNameHint,
			SubjectHint:    mention.SubjectHint,
			ObjectHint:     mention.ObjectHint,
			ObjectTypeHint: mention.ObjectTypeHint,
			ObjectRoleHint: mention.ObjectRoleHint,
			UnitHint:       mention.UnitHint,
			ValueHint:      mention.ValueHint,
			ConditionHint:  mention.ConditionHint,
			SupportingMentions: []map[string]any{{
				"metric_name_hint":  mention.MetricNameHint,
				"subject_hint":      mention.SubjectHint,
				"evidence_quote":    mention.EvidenceQuote,
				"source_line_spans": mention.SourceLineSpans,
				"unit_hint":         mention.UnitHint,
				"value_hint":        mention.ValueHint,
				"condition_hint":    mention.ConditionHint,
				"confidence":        mention.Confidence,
				"confidence_reason": mention.ConfidenceReason,
			}},
		})
	}
	return out
}

/*
func mergeMetricMentionCandidates(mentions []metricCandidateMention) []metricCandidate {
	type bucket struct {
		mentions []metricCandidateMention
	}
	grouped := map[string]*bucket{}
	order := make([]string, 0, len(mentions))
	for _, mention := range mentions {
		key := normalizedMetricCandidateKey(mention.MetricNameHint, mention.SubjectHint, mention.UnitHint, mention.ValueHint)
		if key == "" {
			continue
		}
		if grouped[key] == nil {
			grouped[key] = &bucket{}
			order = append(order, key)
		}
		grouped[key].mentions = append(grouped[key].mentions, mention)
	}

	out := make([]metricCandidate, 0, len(order))
	for _, key := range order {
		b := grouped[key]
		if b == nil || len(b.mentions) == 0 {
			continue
		}
		hasNormal := false
		for _, mention := range b.mentions {
			if mention.HasNormalEvidence {
				hasNormal = true
				break
			}
		}
		if !hasNormal {
			continue
		}
		supportMentions := make([]map[string]any, 0, len(b.mentions))
		lineMap := map[string]BlockLine{}
		metricName := ""
		subject := ""
		unit := ""
		value := ""
		for _, mention := range b.mentions {
			metricName = firstNonEmptyTrimmed(metricName, mention.MetricNameHint)
			subject = firstNonEmptyTrimmed(subject, mention.SubjectHint)
			unit = firstNonEmptyTrimmed(unit, mention.UnitHint)
			value = firstNonEmptyTrimmed(value, mention.ValueHint)
			supportMentions = append(supportMentions, map[string]any{
				"metric_name_hint":  mention.MetricNameHint,
				"subject_hint":      mention.SubjectHint,
				"evidence_quote":    mention.EvidenceQuote,
				"source_line_spans": mention.SourceLineSpans,
				"unit_hint":         mention.UnitHint,
				"value_hint":        mention.ValueHint,
				"confidence":        mention.Confidence,
				"confidence_reason": mention.ConfidenceReason,
			})
			for _, line := range mention.BlockLines {
				lineKey := fmt.Sprintf("%d:%d:%s", line.PageNumber, line.LineNumber, line.Content)
				existing, exists := lineMap[lineKey]
				if !exists || (existing.Flag != "n" && line.Flag == "n") {
					lineMap[lineKey] = line
				}
			}
		}
		supportLines := make([]BlockLine, 0, len(lineMap))
		for _, line := range lineMap {
			supportLines = append(supportLines, line)
		}
		sort.Slice(supportLines, func(i, j int) bool {
			if supportLines[i].PageNumber != supportLines[j].PageNumber {
				return supportLines[i].PageNumber < supportLines[j].PageNumber
			}
			if supportLines[i].LineNumber != supportLines[j].LineNumber {
				return supportLines[i].LineNumber < supportLines[j].LineNumber
			}
			return supportLines[i].Flag < supportLines[j].Flag
		})
		out = append(out, metricCandidate{
			CandidateID:        fmt.Sprintf("metric_cand_%d", len(out)+1),
			MetricNameHint:     metricName,
			SubjectHint:        subject,
			UnitHint:           unit,
			ValueHint:          value,
			SupportingMentions: supportMentions,
			SupportLines:       supportLines,
		})
	}
	return out
}
*/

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

func backfillMetricResultCandidateIDs(metrics []map[string]any, candidates []metricCandidate) {
	candidateBySpanKey := make(map[string]string, len(candidates))
	ambiguousSpanKeys := map[string]struct{}{}
	for _, candidate := range candidates {
		spanKey := strings.Join(candidateSourceLineSpans(candidate), ",")
		if spanKey == "" {
			continue
		}
		if existing, ok := candidateBySpanKey[spanKey]; ok && existing != candidate.CandidateID {
			delete(candidateBySpanKey, spanKey)
			ambiguousSpanKeys[spanKey] = struct{}{}
			continue
		}
		if _, ambiguous := ambiguousSpanKeys[spanKey]; !ambiguous {
			candidateBySpanKey[spanKey] = candidate.CandidateID
		}
	}
	for i := range metrics {
		if strings.TrimSpace(asString(metrics[i]["candidate_id"])) != "" {
			continue
		}
		spanKey := strings.Join(normalizeSourceLineSpans(metrics[i]["source_line_spans"]), ",")
		if candidateID := strings.TrimSpace(candidateBySpanKey[spanKey]); candidateID != "" {
			metrics[i]["candidate_id"] = candidateID
		}
	}
	if len(metrics) != len(candidates) {
		return
	}
	for i := range metrics {
		if strings.TrimSpace(asString(metrics[i]["candidate_id"])) == "" {
			metrics[i]["candidate_id"] = candidates[i].CandidateID
		}
	}
}

// unaccountedMetricCandidates returns the IDs of batch candidates that no enriched row carries
// and the LLM did not list in dropped_candidates (enrich prompt v9+), i.e. silently lost.
func unaccountedMetricCandidates(metrics []map[string]any, dropped []any, candidates []metricCandidate) []string {
	seen := map[string]bool{}
	for _, m := range metrics {
		seen[strings.TrimSpace(asString(m["candidate_id"]))] = true
	}
	for _, d := range dropped {
		if raw, ok := d.(map[string]any); ok {
			seen[strings.TrimSpace(asString(raw["candidate_id"]))] = true
		}
	}
	var missing []string
	for _, c := range candidates {
		if !seen[c.CandidateID] {
			missing = append(missing, c.CandidateID)
		}
	}
	return missing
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

func candidateSourceLineSpans(candidate metricCandidate) []string {
	var combined []string
	for _, mention := range candidate.SupportingMentions {
		combined = append(combined, normalizeSourceLineSpans(mention["source_line_spans"])...)
	}
	return normalizeSourceLineSpans(combined)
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

func assignMergedMetricCandidateID(metric map[string]any, groupByID map[string]map[string]any, absorbed []any) {
	if strings.TrimSpace(asString(metric["candidate_id"])) != "" {
		return
	}
	if base := groupByID[asString(metric["metric_id"])]; base != nil {
		if candidateID := strings.TrimSpace(asString(base["candidate_id"])); candidateID != "" {
			metric["candidate_id"] = candidateID
			return
		}
	}
	for _, absorbedID := range absorbed {
		if base := groupByID[asString(absorbedID)]; base != nil {
			if candidateID := strings.TrimSpace(asString(base["candidate_id"])); candidateID != "" {
				metric["candidate_id"] = candidateID
				return
			}
		}
	}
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

// logLLMCall writes one llm_call log entry. Errors are logged as warnings and never abort processing.
/*
func (p *MetricsProcessor) logLLMCall(
	ctx context.Context,
	callID, activity string,
	pass int,
	modelNames []string,
	promptName string,
	payload map[string]any,
	callErr error,
	start, end time.Time,
) {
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
	rec := DocProcLogRecord{
		DocProcName:  p.Name(),
		ModelNames:   modelNames,
		PromptName:   promptName,
		Pass:         &pass,
		LLMCallID:    &callID,
		ActivityName: &activity,
		ArtifactJSON: artifactStr,
		Errors:       errStr,
		MSUsed:       int64Ptr(end.Sub(start).Milliseconds()),
	}
	if err := p.ProcLogger.LogLLMCall(ctx, rec, "MID-26052810"); err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			p.Logger.Info("llm_call log skipped: doc processor stopped by user request", "call_id", callID)
		} else {
			p.Logger.Warn("failed to write llm_call log", "call_id", callID, "error", err)
		}
	}
}
*/

// logExtractMetricsChunk writes one extract_metrics log entry for a single Pass 1 chunk.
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
	activity := "extract_metric_candidates"
	candidates, _ := payload["candidates"].([]any)
	if p.simple {
		activity = p.Name()
		candidates, _ = payload["m"].([]any)
	}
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

// logEnrichMetricsChunk writes one enrich_metrics log entry for a single Pass 2 chunk batch.
func (p *MetricsProcessor) logEnrichMetricsChunk(
	ctx context.Context,
	recordID int64,
	callID string,
	chunkIdx, totalChunks int,
	modelNames []string, promptName string,
	payload map[string]any, callErr error,
	start, end time.Time,
	progress string,
) {
	metricsRaw, _ := payload["metrics"].([]any)
	numMetrics := len(metricsRaw)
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
	activity := "enrich_metrics"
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
	if err := p.ProcLogger.LogEnrichMetrics(ctx, rec, "MID-26052812"); err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			p.Logger.Info("enrich_metrics log skipped: doc processor stopped by user request", "call_id", callID)
		} else {
			p.Logger.Warn("failed to write enrich_metrics log", "call_id", callID, "error", err)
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

// logMergeResolve writes one extract_metrics log entry (activity
// merge_resolve_metrics) for a single Merge Resolution LLM call (ADR
// 2026071002 DR2 Rule-4). Fires whether the call succeeded or failed, so a
// force_clear=false run always has a traceable record of exactly which
// candidates were sent to the LLM and what it returned.
func (p *MetricsProcessor) logMergeResolve(
	ctx context.Context,
	recordID int64,
	callID string,
	groupIdx, totalGroups int,
	modelName, promptName string,
	candidates, winners []map[string]any,
	callErr error,
	start, end time.Time,
) {
	payload := map[string]any{
		"candidates":      candidates,
		"winning_metrics": winners,
	}
	artifactBytes, _ := json.Marshal(payload)
	artifactStr := string(artifactBytes)
	extraInfo := map[string]any{
		"group_index":      groupIdx,
		"total_groups":     totalGroups,
		"candidates_count": len(candidates),
		"winners_count":    len(winners),
	}
	extraBytes, _ := json.Marshal(extraInfo)
	extraStr := string(extraBytes)
	var errStr *string
	if callErr != nil {
		s := callErr.Error()
		errStr = &s
	}
	activityName := "merge_resolve_metrics"
	rec := DocProcLogRecord{
		CallReason:    p.Name(),
		DocProcName:   p.Name(),
		ModelNames:    compactNonEmptyStrings([]string{modelName}),
		PromptName:    promptName,
		RecordID:      int64Ptr(recordID),
		LLMCallID:     &callID,
		ActivityName:  &activityName,
		ArtifactJSON:  &artifactStr,
		Errors:        errStr,
		ExtraInfoJSON: &extraStr,
		MSUsed:        int64Ptr(end.Sub(start).Milliseconds()),
	}
	if err := p.ProcLogger.LogExtractMetrics(ctx, rec, "MID-26071202"); err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			p.Logger.Info("merge_resolve_metrics log skipped: doc processor stopped by user request", "record_id", recordID)
		} else {
			p.Logger.Warn("failed to write merge_resolve_metrics log", "record_id", recordID, "error", err)
		}
	}
}

// logResolveMetric writes one resolve_metric entry for each newly extracted
// metric that remains ambiguous after static filtering. Existing metrics in
// the group are comparison context, not newly extracted metrics requiring a
// resolution entry of their own.
func (p *MetricsProcessor) logResolveMetric(
	ctx context.Context,
	recordID int64,
	callID string,
	groupIdx, totalGroups int,
	metric map[string]any,
	group []map[string]any,
) {
	artifact := map[string]any{
		"metric": metricMergeComparedFields(metric),
	}
	artifactBytes, _ := json.Marshal(artifact)
	artifactStr := string(artifactBytes)
	closeExistingIDs := make([]string, 0)
	for _, member := range group {
		if asString(member["_merge_source"]) == "existing" {
			closeExistingIDs = append(closeExistingIDs, asString(member["metric_id"]))
		}
	}
	extraInfo := map[string]any{
		"group_index":               groupIdx,
		"total_groups":              totalGroups,
		"group_metric_ids":          metricIDs(group),
		"close_existing_metric_ids": closeExistingIDs,
		"resolution":                "pending",
	}
	extraBytes, _ := json.Marshal(extraInfo)
	extraStr := string(extraBytes)
	activityName := "merge_resolve_metrics"
	rec := DocProcLogRecord{
		CallReason:    p.Name(),
		DocProcName:   p.Name(),
		ModelNames:    compactNonEmptyStrings([]string{p.MergeResolveModelName}),
		PromptName:    p.MergeResolvePromptRef,
		RecordID:      int64Ptr(recordID),
		LLMCallID:     &callID,
		ActivityName:  &activityName,
		ArtifactJSON:  &artifactStr,
		ExtraInfoJSON: &extraStr,
	}
	if err := p.ProcLogger.LogResolveMetric(ctx, rec, "MID-26071203"); err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			p.Logger.Info("resolve_metric log skipped: doc processor stopped by user request", "record_id", recordID,
				"metric_id", asString(metric["metric_id"]))
		} else {
			p.Logger.Warn("failed to write resolve_metric log", "record_id", recordID,
				"metric_id", asString(metric["metric_id"]), "error", err)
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
	modelNames := make([]string, 0, 3)
	for _, n := range []string{p.MentionModelName, p.FallbackMentionModelName, p.RelationModelName} {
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
	promptName := firstNonEmptyTrimmed(p.MentionPromptRef, p.RelationPromptRef)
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

func (p *MetricsProcessor) extractMetricPayload(
	ctx context.Context,
	inputText string,
	promptText string,
	modelName string,
	cfg structureModelConfig,
	promptName string,
	callReason string,
	loc string,
	documentFirst bool) (map[string]any, error) {
	applyStructureModelConfigToExtractor(p.Extractor, cfg)
	callLoc := strings.TrimSpace(loc)
	if callLoc == "" {
		callLoc = "MID-CWB-EXTRACT-METRICS"
	}
	in := newLLMJSONInput(ctx, promptName, promptText, modelName, inputText, callReason, callLoc)
	// Both passes use document-first (default from newLLMJSONInput): inputText goes first
	// as the stable/cacheable prefix, promptText (task instructions) goes last. For both
	// passes inputText is now canonicalChunkInputText(chunk, docCtx) — the same bytes
	// every chunk-based processor sends for that chunk — so pass 2's calls ride the cache
	// pass 1 (and the coordinator's seed processor) already warmed for that chunk earlier
	// in the run, instead of only caching pass 2's own small constant schema block.
	//
	// Pass 2 was briefly switched to task-first (the byte-identical enrichment
	// instructions in the system message, hoping a bigger constant prefix would cache
	// better — same reasoning as create_artifact_category's task-first layout, ADR
	// 2026062701). Measured on kb.doc_proc_logs (record 416): document-first got a steady
	// 384 prompt_cache_hit_tokens/call (just the schema, since pass 2's document was its
	// own bespoke schema+source-lines+candidates blob, not the shared chunk text);
	// task-first got 0 on every call in the next run. Fixed properly by making pass 2's
	// document the same canonicalChunkInputText pass 1 already sends, per that function's
	// doc comment in input_lines.go, instead of just reverting to task-first=false.
	in.DocumentFirst = documentFirst
	var (
		payload map[string]any
		err     error
	)

	// p.Logger.Info("llm_input_preview",
	// 	"prompt_name", in.PromptName,
	// 	"model_name", in.ModelName,
	// 	"document_first", in.DocumentFirst,
	// 	"messages", llmclients.PreviewMessages(in),
	// )
	if structuredExtractor, ok := p.Extractor.(LLMStructuredJSONExtractor); ok {
		var result *llmclients.StructuredOutputResult
		result, err = structuredExtractor.ExtractStructuredJSON(ctx, in, metricsExtractionContract())
		if err != nil {
			return nil, fmt.Errorf("(MID-26061701) failed extracting metrics, error:%v", err)
		}

		if result == nil {
			return nil, fmt.Errorf("(MID-26061702) no metrics extracted")
		}
		payload = result.Parsed
	} else {
		payload, err = p.Extractor.ExtractJSON(ctx, in)
		if err != nil {
			return nil, fmt.Errorf("(MID-26061703) failed extracting metrics, error:%v", err)
		}

		if payload == nil {
			return nil, fmt.Errorf("(MID-26061704) no metrics extracted")
		}
	}

	if _, ok := payload["metrics"]; ok {
		return payload, nil
	}

	if _, ok := payload["candidates"]; ok {
		return payload, nil
	}
	return nil, fmt.Errorf("(MID_26042491) llm output must contain 'metrics' or 'candidates'")
}

/*
func firstPromptLine(promptText string) string {
	promptText = strings.TrimSpace(promptText)
	if promptText == "" {
		return ""
	}
	if idx := strings.IndexByte(promptText, '\n'); idx >= 0 {
		return strings.TrimSpace(promptText[:idx])
	}
	return promptText
}
*/

func (p *MetricsProcessor) extractMetricCandidatePayloadWithFallback(ctx context.Context, inputText, taskPrompt string) (stepPayload map[string]any, _ string, stepErr error) {
	started := time.Now()
	defer func() {
		rows, _ := stepPayload["candidates"].([]any)
		observeProcessorStep(ctx, "2_extract_candidates", started, stepErr, map[string]int{"num_chunks": 1, "num_candidates": len(rows)})
	}()
	ctx, recovery := startLLMFallback(ctx)
	defer recovery.flush()
	payload, err := p.extractMetricPayload(ctx, inputText, taskPrompt, p.MentionModelName, p.MentionModelCfg, p.MentionPromptRef, "extract_metric_candidates", "MID-26052901", true)
	if err == nil {
		return payload, strings.TrimSpace(p.MentionModelName), nil
	}

	primaryModelName := strings.TrimSpace(p.MentionModelName)
	fallbackModelName := strings.TrimSpace(p.FallbackMentionModelName)
	if fallbackModelName == "" {
		return nil, primaryModelName, err
	}
	if p.FallbackMentionModelErr != nil {
		return nil, fallbackModelName, fmt.Errorf("(MID_26042492) primary metric candidate extraction failed and fallback model %q is unavailable: %w", p.FallbackMentionModelRef, err)
	}

	if isEmptyMetricExtractionError(err) {
		p.Logger.Info("primary metric candidate extraction returned empty JSON; retrying fallback model",
			"primary_model", primaryModelName,
			"fallback_model", fallbackModelName,
			"prompt_name", p.MentionPromptRef,
		)
	} else {
		recovery.warn(p.Logger, "primary metric candidate extraction failed; retrying fallback model",
			"primary_model", primaryModelName,
			"fallback_model", fallbackModelName,
			"error", err,
			"prompt_name", p.MentionPromptRef,
		)
	}

	payload, fallbackErr := p.extractMetricPayload(ctx, inputText, taskPrompt, fallbackModelName, p.FallbackMentionModelCfg, p.MentionPromptRef, "extract_metric_candidates", "MID-26052902", true)
	if fallbackErr != nil {
		if isEmptyMetricExtractionError(fallbackErr) {
			p.Logger.Info("fallback metric candidate extraction returned empty JSON; treating as empty result",
				"fallback_model", fallbackModelName,
				"prompt_name", p.MentionPromptRef,
			)
			recovery.record(p.Logger, "extract_metric_candidates", p.MentionPromptRef, primaryModelName, fallbackModelName, err)
			return map[string]any{"language": "unknown", "candidates": []any{}}, fallbackModelName, nil
		}
		return nil, fallbackModelName, fmt.Errorf("(MID_26042493) primary extraction failed: %w; fallback extraction failed: %v", err, fallbackErr)
	}
	recovery.record(p.Logger, "extract_metric_candidates", p.MentionPromptRef, primaryModelName, fallbackModelName, err)
	return payload, fallbackModelName, nil
}

func isEmptyMetricExtractionError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.TrimSpace(err.Error())
	return (strings.Contains(msg, "unexpected end of JSON input") && strings.Contains(msg, "json:{[]}")) ||
		strings.Contains(msg, "(MID_26042490)")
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

func loadMetricsPromptFromEnv() (promptText string, promptRef string, promptPath string, promptErr error) {
	for _, key := range []string{"EXTRACT_METRICS_PROMPT", "PROMPT_FILE_NAME"} {
		promptRef = strings.TrimSpace(os.Getenv(key))
		if promptRef != "" {
			break
		}
	}
	if promptRef == "" {
		promptRef = promptRefFromEnvKeys([]string{"EXTRACT_METRICS_PROMPT", "PROMPT_FILE_NAME"}, "prompt-enrich-metrics-v29.md")
	}

	paths := make([]string, 0, 8)
	addCandidate := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		for _, existing := range paths {
			if existing == p {
				return
			}
		}
		paths = append(paths, p)
	}

	if filepath.IsAbs(promptRef) {
		addCandidate(promptRef)
	} else {
		addCandidate(promptRef)
		if promptDir := strings.TrimSpace(os.Getenv("PROMPT_DIR")); promptDir != "" {
			addCandidate(filepath.Join(promptDir, promptRef))
		}
		addCandidate(filepath.Join("server", "cmd", "doc-processor", promptRef))
		addCandidate(filepath.Join("server", "cmd", "doc-processor", "prompts", promptRef))
		addCandidate(filepath.Join("python", "extract_metrics", "prompts", promptRef))
		addCandidate(filepath.Join("prompts", promptRef))
	}

	var lastErr error
	for _, candidate := range paths {
		bs, err := readPromptCandidate(candidate)
		if err != nil {
			lastErr = fmt.Errorf("(MID_26042465) failed reading file. Path:%s, error:%w", candidate, err)
			continue
		}
		text := strings.TrimSpace(string(bs))
		if text == "" {
			return "", promptRef, candidate, fmt.Errorf("(MID_26042453) prompt file is empty")
		}
		return text, promptRef, candidate, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("(MID_26042454) no candidate path available")
	}
	return "", promptRef, "", fmt.Errorf("(MID_26042455) prompt file not found: %w", lastErr)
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

// UpsertMetrics inserts-or-updates the given metrics for a record using the
// partial unique index on (input_record_id, metric_id) added in the Task 3
// migration. Unlike SaveMetrics, the caller (Task 8's merge logic) is
// responsible for deciding which metrics are new-or-changed and must supply
// "ext_info" per metric — this method does not skip or dedupe anything itself.
func (s MetricsSQLStore) UpsertMetrics(ctx context.Context, req SaveMetricsRequest) (int64, error) {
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
	event_id, input_record_id, metric_id, metric_name, metric_name_en, source_line_spans,
	metric_subject, metric_subject_en, metric_desc, metric_desc_en, metric_context, metric_context_en,
	metric_keywords, metric_keywords_en, model_name, prompt_name, location_type, metric_unit, metric_unit_en,
	metric_value, value_data_type, value_range_type, value_class, value_class_en, formula_or_definition,
	threshold_or_target, measurement_frequency, confidence, is_explicit_metric, table_name_or_section,
	reasoning_tags, metric_categories, metric_categories_en, category_paths, category_paths_en,
	search_document, ext_info, keyword_concept_id, metric_definition_term_id, subject_concept_id,
	source_table_rows, condition, condition_en, value_min, value_max, frame, provision_id, value_structure
) VALUES (
	$1,$2,$3,$4,$5,$6::jsonb,$7,$8,$9,$10,$11,$12,$13::jsonb,$14::jsonb,$15,$16,$17,$18,$19,$20,$21,$22,$23,
	$24,$25,$26,$27,$28,$29,$30,$31::jsonb,$32,$33,$34::jsonb,$35::jsonb,$36,$37::jsonb,$38,$39,$40,$41::jsonb,
	$42,$43,$44,$45,$46::jsonb,$47,$48::jsonb
)
ON CONFLICT (input_record_id, metric_id) WHERE metric_id IS NOT NULL DO UPDATE SET
	metric_name = EXCLUDED.metric_name, metric_name_en = EXCLUDED.metric_name_en,
	source_line_spans = EXCLUDED.source_line_spans, metric_subject = EXCLUDED.metric_subject,
	metric_subject_en = EXCLUDED.metric_subject_en, metric_desc = EXCLUDED.metric_desc,
	metric_desc_en = EXCLUDED.metric_desc_en, metric_context = EXCLUDED.metric_context,
	metric_context_en = EXCLUDED.metric_context_en, metric_keywords = EXCLUDED.metric_keywords,
	metric_keywords_en = EXCLUDED.metric_keywords_en, metric_unit = EXCLUDED.metric_unit,
	metric_unit_en = EXCLUDED.metric_unit_en, metric_value = EXCLUDED.metric_value,
	value_data_type = EXCLUDED.value_data_type, value_range_type = EXCLUDED.value_range_type,
	value_class = EXCLUDED.value_class, value_class_en = EXCLUDED.value_class_en,
	formula_or_definition = EXCLUDED.formula_or_definition, threshold_or_target = EXCLUDED.threshold_or_target,
	measurement_frequency = EXCLUDED.measurement_frequency, metric_categories = EXCLUDED.metric_categories,
	metric_categories_en = EXCLUDED.metric_categories_en, category_paths = EXCLUDED.category_paths,
	category_paths_en = EXCLUDED.category_paths_en, search_document = EXCLUDED.search_document,
	ext_info = EXCLUDED.ext_info, keyword_concept_id = EXCLUDED.keyword_concept_id,
	metric_definition_term_id = EXCLUDED.metric_definition_term_id,
	subject_concept_id = EXCLUDED.subject_concept_id,
	source_table_rows = EXCLUDED.source_table_rows,
	condition = EXCLUDED.condition, condition_en = EXCLUDED.condition_en,
	value_min = EXCLUDED.value_min, value_max = EXCLUDED.value_max,
	frame = EXCLUDED.frame, provision_id = EXCLUDED.provision_id, value_structure = EXCLUDED.value_structure`

	isEnglish := strings.EqualFold(strings.TrimSpace(req.Language), "en") ||
		strings.EqualFold(strings.TrimSpace(req.Language), "english")
	var eventIDVal any
	if id := strings.TrimSpace(req.EventID); id != "" {
		eventIDVal = id
	}

	var affected int64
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
		existingExt, _ := metric["ext_info"].(map[string]any)
		extInfo, _ := json.Marshal(buildMetricExtInfo(req.Language, existingExt, extInfoSeed))

		var metricNameEn, subjectEn, descEn, contextEn, keywordsEnVal, unitEn, valueClassEn, conditionEn any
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
		metricCategoriesJSON, _ := json.Marshal(metricCategoryKeysFromMetric(metric))
		metricCategoriesEnJSON, _ := json.Marshal(metricCategoryKeysFromValue(metric["metric_categories_en"]))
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
		var subjectConceptIDVal any
		if id := strings.TrimSpace(asString(metric["subject_concept_id"])); id != "" {
			subjectConceptIDVal = id
		}

		res, err := s.DB.ExecContext(ctx, stmt,
			eventIDVal, req.InputRecordID, strings.TrimSpace(asString(metric["metric_id"])),
			strings.TrimSpace(asString(metric["metric_name"])), metricNameEn, string(sourceSpansJSON),
			strings.TrimSpace(asString(metric["subject"])), subjectEn,
			strings.TrimSpace(asString(metric["desc"])), descEn,
			strings.TrimSpace(asString(metric["context"])), contextEn,
			string(keywordsJSON), keywordsEnVal, strings.TrimSpace(req.ModelName), strings.TrimSpace(req.PromptName),
			strings.TrimSpace(asString(metric["location_type"])),
			strings.TrimSpace(asString(metric["unit"])), unitEn,
			strings.TrimSpace(asString(metric["metric_value"])),
			strings.TrimSpace(asString(metric["value_data_type"])),
			strings.TrimSpace(asString(metric["value_range_type"])),
			strings.TrimSpace(asString(metric["value_class"])), valueClassEn,
			strings.TrimSpace(asString(metric["formula_or_definition"])),
			strings.TrimSpace(asString(metric["threshold_or_target"])),
			strings.TrimSpace(asString(metric["measurement_frequency"])),
			toFloat(metric["confidence"]), toBool(metric["is_explicit_metric"]),
			strings.TrimSpace(asString(metric["table_name_or_section"])), string(reasoningTagsJSON),
			string(metricCategoriesJSON), string(metricCategoriesEnJSON), string(categoryPathsJSON),
			string(categoryPathsEnJSON), searchDocument, string(extInfo),
			keywordConceptIDVal, metricDefTermIDVal, subjectConceptIDVal,
			sourceTableRowsSQLValue(metric["source_table_rows"]),
			strings.TrimSpace(asString(metric["condition"])), conditionEn,
			metricValueBoundSQLValue(metric["value_min"]), metricValueBoundSQLValue(metric["value_max"]),
			metricFrameSQLValue(metric), metricProvisionIDSQLValue(metric["provision_id"]), structureSQL,
		)
		if err != nil {
			return affected, err
		}
		n, _ := res.RowsAffected()
		affected += n
	}
	return affected, nil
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

// enrichMetricCandidates runs Pass 2 (concurrent enrichment) on the given
// candidates and returns the deduplicated enriched metric rows plus any
// uncertain metrics identified by the LLM. It is called from both
// extractMetricsFromChunksWithLLM (DRY) and FinalizeChunkBatch.
func (p *MetricsProcessor) enrichMetricCandidates(ctx context.Context, recordID int64, candidates []metricCandidate, chunks []Chunk, docCtx string) (_ []map[string]any, _ []map[string]any, _ []droppedMetricRow, stepErr error) {
	stepStart := time.Now()
	defer func() {
		recordProcessorStep(ctx, "3_enrich_candidates", stepStart, stepErr, map[string]int{"num_candidates": len(candidates)})
	}()
	type pass2Result struct {
		metrics     []map[string]any
		uncertain   []map[string]any
		tagged      []map[string]any   // rows carrying a drop-reason tag
		dropped     []droppedMetricRow // candidates listed in dropped_candidates
		language    string
		coverageErr error
	}

	maxTasks := p.MaxTasks
	if maxTasks <= 0 {
		maxTasks = 1
	}

	batches := groupCandidatesByChunk(candidates, p.MetricEnrichGroupSize)
	p.Logger.Info("enrich metric candidates (grouped)",
		"record_id", recordID,
		"model_name", p.RelationModelName,
		"prompt_name", p.RelationPromptRef,
		"total_batches", len(batches),
		"candidates", len(candidates),
	)

	// batch.chunkIdx is a metricCandidate.ChunkIndex value, which is stamped from
	// chunksToBlocks' Block.Index = Chunk.SeqNo — not necessarily chunks' array position
	// (SeqNo can start above 0 or have gaps, e.g. in tests). Look chunks up by SeqNo
	// rather than indexing the slice directly.
	chunksBySeq := make(map[int]Chunk, len(chunks))
	for _, c := range chunks {
		chunksBySeq[c.SeqNo] = c
	}

	pass2Results, pass2Err := runConcurrent(ctx, maxTasks, len(batches), func(concCtx context.Context, i int) (pass2Result, error) {
		batch := batches[i]
		if isCtxStopped(concCtx) {
			return pass2Result{}, ErrPipelineStopped
		}
		chunk, ok := chunksBySeq[batch.chunkIdx]
		if !ok {
			return pass2Result{}, fmt.Errorf("(MID_26081601) %s enrich batch: no chunk with seq %d (chunks=%d)", p.Name(), batch.chunkIdx, len(chunks))
		}
		batchStart := time.Now()
		p.Logger.Info("enrich metric start",
			"record_id", recordID,
			"batch", fmt.Sprintf("batch:%d/%d", i+1, len(batches)),
			"total_batches", len(batches),
		)
		enrichStart := p.Now()
		enrichCallID := fmt.Sprintf("%s_p2_b%d", eventIDFromContext(ctx), i+1)
		// Document is the same canonicalChunkInputText(chunk, docCtx) every chunk-based
		// processor sends for this chunk — byte-identical to what pass 1 (and the
		// coordinator's seed processor) already sent moments earlier in this run, so this
		// call rides their already-warm DeepSeek cache entry instead of paying for the
		// chunk again. The enrichment instructions + schema + this batch's candidates are
		// task-specific, so they go in the <TASK> suffix. See input_lines.go's
		// canonicalChunkInputText doc comment and ADR 2026062701 §Phase 2.3.
		inputText := canonicalChunkInputText(chunk.Lines, docCtx)
		taskText := p.RelationPromptText + "\n\n" + buildMetricRelationBatchPrompt(batch.candidates)
		payload, err := p.extractMetricPayload(concCtx, inputText,
			taskText, p.RelationModelName, p.RelationModelCfg, p.RelationPromptRef, "enrich_metrics", "MID-26052903", true)
		p.logEnrichMetricsChunk(ctx, recordID, enrichCallID, batch.chunkIdx, len(batches),
			[]string{strings.TrimSpace(p.RelationModelName)}, p.RelationPromptRef,
			payload, err, enrichStart, p.Now(), "")
		if err != nil {
			if isCtxStopped(concCtx) {
				return pass2Result{}, ErrPipelineStopped
			}
			return pass2Result{}, fmt.Errorf("(MID_26042452) enrich metrics via llm: %w, batch:%d", err, i)
		}
		payload, coverageErr := p.recoverMetricCandidateCoverage(concCtx, recordID, enrichCallID,
			batch.chunkIdx, len(batches), inputText, batch.candidates, payload)
		if isCtxStopped(concCtx) {
			return pass2Result{}, ErrPipelineStopped
		}
		lang := strings.TrimSpace(asString(payload["language"]))
		metricsRaw, _ := payload["metrics"].([]any)
		uncertainRaw, _ := payload["uncertain_metrics"].([]any)
		droppedRaw, _ := payload["dropped_candidates"].([]any)
		result := pass2Result{
			metrics:     normalizeMetricList(metricsRaw),
			uncertain:   normalizeMetricList(uncertainRaw),
			dropped:     enrichCandidateDropRows(droppedRaw, batch.candidates),
			language:    lang,
			coverageErr: coverageErr,
		}
		backfillMetricResultCandidateIDs(result.metrics, batch.candidates)
		result.metrics, result.tagged = dropRowsTaggedWithDropReason(result.metrics)
		for _, m := range result.tagged {
			p.Logger.Info("pass2: set aside row the LLM tagged with a drop reason",
				"record_id", recordID,
				"batch", fmt.Sprintf("batch:%d/%d", i+1, len(batches)),
				"candidate_id", m["candidate_id"],
				"metric_name", m["metric_name"],
				"reasoning_tags", m["reasoning_tags"],
			)
		}
		normalizeMetricValueNotation(result.metrics)
		result.metrics = p.recoverMultiValueMetricRows(concCtx, recordID, enrichCallID,
			batch.chunkIdx, len(batches), inputText, batch.candidates, result.metrics)
		if isCtxStopped(concCtx) {
			return pass2Result{}, ErrPipelineStopped
		}
		for j, m := range result.metrics {
			spans, _ := m["source_line_spans"].([]string)
			if len(spans) == 0 {
				p.Logger.Error("pass2: enriched metric has empty source_line_spans",
					"record_id", recordID,
					"batch", fmt.Sprintf("batch:%d/%d", i+1, len(batches)),
					"metric_index", j,
					"metric_name", m["metric_name"],
				)
			}
		}
		cacheHit, cacheMiss := cacheTokenCounts(p.Extractor)
		p.Logger.Info("enrich metric end  ",
			"record_id", recordID,
			"batch", fmt.Sprintf("batch:%d/%d", i+1, len(batches)),
			"metrics_in_batch", len(result.metrics),
			"ms_used", time.Since(batchStart).Milliseconds(),
			"cache_hit", cacheHit,
			"cache_miss", cacheMiss,
		)
		return result, nil
	})

	if pass2Err != nil {
		if isCtxStopped(ctx) {
			return nil, nil, nil, ErrPipelineStopped
		}
	}

	metrics := make([]map[string]any, 0, len(candidates))
	uncertain := make([]map[string]any, 0)
	var tagged []map[string]any
	var candidateDrops []droppedMetricRow
	detectedLanguage := "unknown"
	for _, r := range pass2Results {
		pass2Err = errors.Join(pass2Err, r.coverageErr)
		metrics = append(metrics, r.metrics...)
		uncertain = append(uncertain, r.uncertain...)
		tagged = append(tagged, r.tagged...)
		candidateDrops = append(candidateDrops, r.dropped...)
		if r.language != "" && detectedLanguage == "unknown" {
			detectedLanguage = r.language
		}
	}
	metrics, dropped := p.finishMetricRows(ctx, recordID, metrics, tagged, candidateDrops, chunks)
	if pass2Err != nil {
		return metrics, uncertain, dropped, pass2Err
	}
	return metrics, uncertain, dropped, nil
}

// finishMetricRows runs every deterministic step that follows the LLM calls: frames, condition
// inheritance, dedup, value notation and the set-aside stages, in that order. extract_metrics
// calls it after its enrich batches, extract_metrics_simple after its per-chunk calls. dropped
// holds the rows the LLM already set aside; tagged the rows it emitted with a drop-reason tag.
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
	if p.MentionPromptErr != nil {
		return fmt.Errorf("(MID_26062750) %s candidate prompt error: %w", p.Name(), p.MentionPromptErr)
	}
	if p.ModelErr != nil {
		p.Logger.Warn(p.Name()+" skipped: model config error", "record_id", recordID, "error", p.ModelErr)
		return nil
	}

	force, forceClear := docProcessorFlagsFromContext(ctx)
	p.batchForceClear = forceClear || p.simple
	p.batchSkip = false
	p.batchExistingMetrics = nil
	p.batchFailedChunks = 0
	p.simpleAccountErr = nil

	p.Logger.Info("metrics InitChunkBatch", "record_id", recordID,
		"force", force, "force_clear", forceClear, "record_stage", "init_batch")

	if !force && !p.simple {
		exists, err := p.Store.MetricsExist(ctx, recordID)
		if err != nil {
			return fmt.Errorf("(MID_26071110) %s check metrics exist: %w", p.Name(), err)
		}
		if exists {
			p.Logger.Info("metrics extraction skipped", "record_id", recordID, "reason", "metrics already exist and force=false")
			p.batchSkip = true
			return nil
		}
	}

	if !p.batchForceClear {
		existing, err := p.Store.GetMetricsByInputRecordID(ctx, recordID)
		if err != nil {
			return fmt.Errorf("(MID_26071111) %s load existing metrics: %w", p.Name(), err)
		}
		p.Logger.Info("metrics merge: loaded existing metrics", "record_id", recordID,
			"existing_count", len(existing), "record_stage", "init_batch")
		p.batchExistingMetrics = existing
	}

	p.batchStart = p.Now()
	p.batchRecordID = recordID
	p.batchChunks = chunks
	p.batchDocCtx = docCtx
	p.batchMentions = nil
	p.batchLang = "unknown"
	p.batchModelName = strings.TrimSpace(p.MentionModelName)
	if p.simple {
		p.batchSimple = metricSimpleResult{}
		p.simpleWarmup = newMetricWarmupGate(p.Now, p.simpleWarmupWait)
	}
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
	if p.simple {
		return p.processSimpleChunk(ctx, chunkIdx)
	}
	chunk := p.batchChunks[chunkIdx]
	block := chunksToBlocks([]Chunk{chunk})[0]
	inputText := canonicalChunkInputText(chunk.Lines, p.batchDocCtx)
	taskPrompt := metricCandidateTask(p.MentionPromptText)
	callStart := p.Now()
	callID := fmt.Sprintf("%d_p1_c%d", p.batchRecordID, chunkIdx)
	p.Logger.Info("extract metrics start (batch)",
		"record_id", p.batchRecordID,
		"chunk", chunkIdx,
		"total", len(p.batchChunks),
		// "model name", p.MentionModelName,
		// "prompt name", p.MentionPromptRef,
	)
	payload, modelName, err := p.extractMetricCandidatePayloadWithFallback(ctx, inputText, taskPrompt)
	annotateMetricCandidatePayload(payload, block.Index)
	p.logExtractMetricsChunk(ctx, p.batchRecordID, callID, block.Index, len(p.batchChunks),
		[]string{strings.TrimSpace(modelName)}, p.MentionPromptRef, payload, err, callStart, p.Now(), "")
	if err != nil {
		if isCtxStopped(ctx) {
			return ErrPipelineStopped
		}
		p.batchMu.Lock()
		p.batchFailedChunks++
		p.batchMu.Unlock()
		p.Logger.Warn(p.Name()+" chunk failed", "record_id", p.batchRecordID, "chunk", chunkIdx, "error", err)
		return nil
	}
	lang := ApiUtils.NormalizeLang(asString(payload["language"]))
	if lang == "chinese" || lang == "中文" || lang == "zh-cn" {
		lang = "zh"
	}
	raw, _ := payload["candidates"].([]any)
	cacheHit, cacheMiss := cacheTokenCounts(p.Extractor)
	outputTokens := outputTokenCount(p.Extractor)
	p.batchMu.Lock()
	if lang != "" && p.batchLang == "unknown" {
		p.batchLang = lang
	}
	if m := strings.TrimSpace(modelName); m != "" {
		p.batchModelName = m
	}
	p.batchMentions = append(p.batchMentions, normalizeMetricCandidateMentions(raw, block)...)
	p.batchMu.Unlock()

	p.Logger.Info("extract metrics end  (batch)",
		"record_id", p.batchRecordID,
		"extracted", len(raw),
		"chunk", chunkIdx,
		"hit", cacheHit,
		"miss", cacheMiss,
		"output", outputTokens,
		"total", len(p.batchMentions),
		"ms_used", time.Since(callStart).Milliseconds(),
	)

	return nil
}

func (p *MetricsProcessor) FinalizeChunkBatch(ctx context.Context) error {
	if p.batchSkip {
		return nil
	}
	candidates := mentionsAsCandidates(p.batchMentions)
	if (!p.simple && len(candidates) == 0) || (p.simple && p.batchSimple.empty()) {
		if p.batchFailedChunks > 0 {
			return fmt.Errorf("(MID-20261118-01) %s: %d of %d chunks failed and the rest found no metrics; existing metrics kept",
				p.Name(), p.batchFailedChunks, len(p.batchChunks))
		}
		if p.batchForceClear {
			deleted, err := p.Store.DeleteMetricsByInputRecordID(ctx, p.batchRecordID)
			if err != nil {
				return fmt.Errorf("%s delete previous metrics: %w", p.Name(), err)
			}
			p.Logger.Info("metrics wipe (force_clear=true)", "record_id", p.batchRecordID,
				"deleted_rows", deleted, "new_count", 0)
		}
		p.Logger.Info(p.Name()+" batch: no candidates", "record_id", p.batchRecordID)
		p.resolveIncomingReferences(ctx, p.batchRecordID)
		return nil
	}
	if isCtxStopped(ctx) {
		return ErrPipelineStopped
	}
	var (
		metrics []map[string]any
		dropped []droppedMetricRow
		err     error
	)
	if p.simple {
		metrics, dropped = p.finishMetricRows(ctx, p.batchRecordID, p.batchSimple.rows, p.batchSimple.tagged, p.batchSimple.dropped, p.batchChunks)
		if p.batchSimple.language != "" {
			p.batchLang = p.batchSimple.language
		}
	} else {
		metrics, _, dropped, err = p.enrichMetricCandidates(ctx, p.batchRecordID, candidates, p.batchChunks, p.batchDocCtx)
	}
	if err != nil {
		if errors.Is(err, ErrPipelineStopped) {
			return ErrPipelineStopped
		}
		if len(metrics) == 0 || errors.Is(err, errMetricCandidateCoverage) {
			return fmt.Errorf("(MID_26062752) %s enrich metrics: %w", p.Name(), err)
		}
		p.Logger.Warn("enrich metric batch failed; retaining successful batch results",
			"record_id", p.batchRecordID,
			"error", err,
			"successful_metrics", len(metrics),
			"record_stage", "partial_enrichment")
	}
	canonicalizeMetricValueRangeTypes(metrics)
	normalizeMetricValueNotation(metrics)
	rec, err := p.InputStore.GetInputRecord(ctx, p.batchRecordID)
	if err != nil {
		return fmt.Errorf("(MID_26062753) %s load record: %w", p.Name(), err)
	}

	if p.batchForceClear {
		for i, m := range metrics {
			m["metric_id"] = fmt.Sprintf("%d_mtc_%d", p.batchRecordID, i+1)
			metrics[i] = m
		}
		p.applyTableMetricContextsForRecord(rec, p.batchRecordID, metrics)
		deleted, err := p.Store.DeleteMetricsByInputRecordID(ctx, p.batchRecordID)
		if err != nil {
			return fmt.Errorf("%s delete previous metrics: %w", p.Name(), err)
		}
		p.Logger.Info("metrics wipe (force_clear=true)", "record_id", p.batchRecordID,
			"deleted_rows", deleted, "new_count", len(metrics))
		saveStepStart := time.Now()
		_, saveErr := p.Store.SaveMetrics(ctx, SaveMetricsRequest{
			InputRecordID: p.batchRecordID,
			EventID:       eventIDFromContext(ctx),
			Language:      firstNonEmptyTrimmed(p.batchLang, "unknown"),
			ModelName:     firstNonEmptyTrimmed(p.batchModelName, p.MentionModelName),
			PromptName:    p.RelationPromptRef,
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
			[]string{firstNonEmptyTrimmed(p.batchModelName, p.MentionModelName)}, p.RelationPromptRef,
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
	if identityResolver, ok := p.Store.(MetricIdentityResolver); ok {
		if err := identityResolver.ResolveMetricIdentities(ctx, metrics); err != nil {
			return fmt.Errorf("%s resolve metric identities before merge: %w", p.Name(), err)
		}
		p.Logger.Info("metrics merge: resolved metric identities before classification",
			"record_id", p.batchRecordID,
			"metrics", len(metrics),
			"concept_ids", countMetricIdentity(metrics, "keyword_concept_id"),
			"term_ids", countMetricIdentity(metrics, "metric_definition_term_id"),
		)
	}

	p.Logger.Info("metrics merge (force_clear=false)", "record_id", p.batchRecordID,
		"existing_count", len(p.batchExistingMetrics), "new_enriched_count", len(metrics),
		"record_stage", "merge_start")

	dirty, err := p.mergeAndCollectDirtyMetrics(ctx, metrics)
	if err != nil {
		return fmt.Errorf("(MID_26071112) %s merge metrics: %w", p.Name(), err)
	}
	if len(dirty) > 0 {
		p.applyTableMetricContextsForRecord(rec, p.batchRecordID, dirty)
		saveStepStart := time.Now()
		inserted, err := p.Store.UpsertMetrics(ctx, SaveMetricsRequest{
			InputRecordID: p.batchRecordID,
			EventID:       eventIDFromContext(ctx),
			Language:      firstNonEmptyTrimmed(p.batchLang, "unknown"),
			ModelName:     firstNonEmptyTrimmed(p.batchModelName, p.MentionModelName),
			PromptName:    p.RelationPromptRef,
			Metrics:       dirty,
		})
		recordProcessorStep(ctx, "5_save_artifacts", saveStepStart, err, nil)
		if err != nil {
			return fmt.Errorf("(MID_26071113) %s upsert metrics: %w", p.Name(), err)
		}
		p.Logger.Info("metrics upserted (merge mode)", "record_id", p.batchRecordID,
			"dirty_count", len(dirty), "rows_affected", inserted)
		if err := p.persistCurrentMetricObjects(ctx, p.batchRecordID); err != nil {
			return fmt.Errorf("(MID_26071114) %s persist metric objects: %w", p.Name(), err)
		}
	} else {
		p.Logger.Info("metrics merge: nothing dirty", "record_id", p.batchRecordID,
			"existing_count", len(p.batchExistingMetrics))
	}
	p.logFinalMetricsSaved(ctx, p.batchRecordID, firstNonEmptyTrimmed(p.batchLang, "unknown"),
		[]string{firstNonEmptyTrimmed(p.batchModelName, p.MentionModelName)}, p.RelationPromptRef,
		dirty, p.batchStart, p.Now())
	p.linkMetricProvisions(ctx, p.batchRecordID)
	p.saveDroppedMetricRows(ctx, p.batchRecordID, dropped)
	if fileErr := p.saveMetricsToFile(p.batchRecordID, rec, dirty); fileErr != nil {
		p.Logger.Warn("save metrics to file failed", "record_id", p.batchRecordID, "error", fileErr)
	}
	if err := p.harvestMetricDefinitionCandidates(ctx, p.batchRecordID, dirty); err != nil {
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

// mergeResolveDecidedFields lists the fields the Merge Resolution LLM call's
// winning_metrics response actually returns (prompt-merge-resolve-metrics-v4.md).
// Everything else on a Rule-4 winner must come from the full source row, not
// this sparse LLM output, or those columns get silently blanked on write.
var mergeResolveDecidedFields = []string{
	"metric_name", "metric_subject", "metric_unit", "metric_value",
	"value_data_type", "value_range_type", "value_class",
	"threshold_or_target", "condition", "value_structure", "metric_categories", "source_line_spans",
}

// metricFieldAliasPairs lists the (raw, canonical) field-name pairs that
// differ between the two shapes a metric map can arrive in:
//   - "raw" names (subject/unit/desc/context, ...) as produced by
//     enrichMetricCandidates (pass-2 LLM output, normalizeMetricList) and
//     required by SaveMetrics/UpsertMetrics when writing a row.
//   - "canonical" DB-column-style names (metric_subject/metric_unit/
//     metric_desc/metric_context, ...) as produced by
//     MetricsStore.GetMetricsByInputRecordID and required by mergeMetrics/
//     metricsIdentical/metricContentEqual/resolveMergeAmbiguities for
//     comparison and for the Merge Resolution LLM call's candidate payload.
//
// Every other field mergeMetrics/metricContentEqual compares (metric_name,
// metric_value, value_data_type, value_range_type, value_class,
// threshold_or_target, source_line_spans) already uses the same key name in
// both shapes.
var metricFieldAliasPairs = [][2]string{
	{"subject", "metric_subject"},
	{"subject_en", "metric_subject_en"},
	{"unit", "metric_unit"},
	{"unit_en", "metric_unit_en"},
	{"desc", "metric_desc"},
	{"desc_en", "metric_desc_en"},
	{"context", "metric_context"},
	{"context_en", "metric_context_en"},
	{"keywords", "metric_keywords"},
	{"keywords_en", "metric_keywords_en"},
}

// canonicalizeMetricFieldAliases returns a copy of m with both the raw and
// canonical spellings of subject/unit/desc/context/keywords populated from whichever
// one is present. Without this bridge, Rule-2's exact-duplicate check would
// never fire for freshly-enriched candidates (their "metric_subject" key is
// always empty, so they'd never match an existing row's real subject), and
// any previously-existing row that must be re-written by UpsertMetrics after
// a merge would have its subject/desc/context/unit/keywords silently blanked out
// (UpsertMetrics reads the raw names only).
func canonicalizeMetricFieldAliases(m map[string]any) map[string]any {
	out := cloneMetricMap(m)
	for _, pair := range metricFieldAliasPairs {
		rawKey, canonKey := pair[0], pair[1]
		rawVal := strings.TrimSpace(asString(out[rawKey]))
		canonVal := strings.TrimSpace(asString(out[canonKey]))
		if rawVal == "" && canonVal != "" {
			out[rawKey] = out[canonKey]
		} else if canonVal == "" && rawVal != "" {
			out[canonKey] = out[rawKey]
		}
	}
	return out
}

// mergeAndCollectDirtyMetrics runs DR2 (Rule-2/3/4) against this run's newly
// enriched metrics and the existing metrics loaded in InitChunkBatch, resolves
// any ambiguous groups via the Merge Resolution LLM call (DR4), and returns
// only the metrics that are new or actually changed content — each already
// carrying an ext_info.merge_log entry.
func (p *MetricsProcessor) mergeAndCollectDirtyMetrics(ctx context.Context, newMetrics []map[string]any) ([]map[string]any, error) {
	existing := make([]map[string]any, 0, len(p.batchExistingMetrics))
	for _, ex := range p.batchExistingMetrics {
		existing = append(existing, canonicalizeMetricFieldAliases(ex))
	}
	candidates := make([]map[string]any, 0, len(newMetrics))
	for _, m := range newMetrics {
		candidates = append(candidates, canonicalizeMetricFieldAliases(m))
	}

	seqno := newMetricSeqnoCounter(existing)
	merged := mergeMetrics(existing, candidates, seqno, p.batchRecordID)
	/*
		for _, decision := range merged.Decisions {
			p.Logger.Info("metrics merge decision", "record_id", p.batchRecordID,
				"metric_name", decision.MetricName,
				"candidate_metric_id", decision.CandidateMetricID,
				"decision", decision.Decision,
				"reason", decision.Reason,
				"overlapping_existing_ids", decision.OverlappingMetricIDs,
				"static_match_ids", decision.StaticMatchIDs,
				"candidate_fields", decision.CandidateFields,
				"static_comparisons", decision.Comparisons,
			)
		}
	*/
	p.Logger.Info("metrics merge classification summary", "record_id", p.batchRecordID,
		"existing_count", len(existing),
		"new_count", len(candidates),
		"added_count", len(merged.Added),
		"static_merge_count", len(merged.StaticMerges),
		"llm_pending_group_count", len(merged.PendingGroups),
		"llm_pending_metric_count", countPendingMetrics(merged.PendingGroups),
	)

	var dirty []map[string]any
	now := p.Now()

	for _, added := range merged.Added {
		added["ext_info"] = map[string]any{"merge_log": []map[string]any{
			{"run_time": now.Format(time.RFC3339), "action": "added"},
		}}
		dirty = append(dirty, added)
	}
	for _, static := range merged.StaticMerges {
		static["ext_info"] = map[string]any{"merge_log": []map[string]any{
			{"run_time": now.Format(time.RFC3339), "action": "merged", "resolution": "static"},
		}}
		dirty = append(dirty, static)
	}

	existingByID := map[string]map[string]any{}
	for _, ex := range existing {
		existingByID[asString(ex["metric_id"])] = ex
	}

	maxTasks := p.MaxTasks
	if maxTasks <= 0 {
		maxTasks = 1
	}

	groupResults, err := runConcurrent(ctx, maxTasks, len(merged.PendingGroups), func(concCtx context.Context, groupIdx int) ([]map[string]any, error) {
		group := merged.PendingGroups[groupIdx]
		callID := fmt.Sprintf("%d_merge_g%d", p.batchRecordID, groupIdx)
		for _, metric := range group {
			if asString(metric["_merge_source"]) == "new" {
				p.logResolveMetric(ctx, p.batchRecordID, callID, groupIdx, len(merged.PendingGroups), metric, group)
			}
		}
		p.Logger.Info("merge resolve: sending pending group to LLM", "record_id", p.batchRecordID,
			"group", fmt.Sprintf("group:%d/%d", groupIdx+1, len(merged.PendingGroups)),
			"candidates_in_group", len(group))
		p.Logger.Info("merge resolve: pending group composition", "record_id", p.batchRecordID,
			"group", fmt.Sprintf("group:%d/%d", groupIdx+1, len(merged.PendingGroups)),
			"metric_ids", metricIDs(group),
			"metric_names", metricNames(group),
			"existing_count", countMergeSource(group, "existing"),
			"new_count", countMergeSource(group, "new"),
		)
		callStart := p.Now()
		winners, sentCandidates, modelUsed, callErr := p.resolveMergeAmbiguities(concCtx, p.batchRecordID, group)
		callEnd := p.Now()
		p.logMergeResolve(ctx, p.batchRecordID, callID, groupIdx, len(merged.PendingGroups),
			modelUsed, p.MergeResolvePromptRef, sentCandidates, winners, callErr, callStart, callEnd)
		if callErr != nil {
			return nil, callErr
		}
		cacheHit, cacheMiss := cacheTokenCounts(p.Extractor)
		p.Logger.Info("merge resolve: LLM returned winners", "record_id", p.batchRecordID,
			"group", fmt.Sprintf("group:%d/%d", groupIdx+1, len(merged.PendingGroups)),
			"winners_count", len(winners),
			"cache_hit", cacheHit,
			"cache_miss", cacheMiss,
			"ms_used", callEnd.Sub(callStart).Milliseconds(),
		)
		groupByID := map[string]map[string]any{}
		for _, g := range group {
			groupByID[asString(g["metric_id"])] = g
		}
		groupDirty := make([]map[string]any, 0, len(winners))
		for _, w := range winners {
			w = canonicalizeMetricFieldAliases(w)
			absorbed, _ := w["absorbed_metric_ids"].([]any)
			id := asString(w["metric_id"])
			existingRow, wasExisting := existingByID[id]
			if len(absorbed) == 0 && wasExisting && metricContentEqual(existingRow, w) {
				continue // DR4 dirty-check: unchanged existing row, skip entirely.
			}
			if full, ok := groupByID[id]; ok {
				reconstructed := cloneMetricMap(full)
				for _, f := range mergeResolveDecidedFields {
					if v, ok := w[f]; ok {
						reconstructed[f] = v
					}
				}
				reconstructed["metric_id"] = id
				w = reconstructed
			}
			assignMergedMetricCandidateID(w, groupByID, absorbed)
			unionAbsorbedTableRows(w, groupByID, absorbed)
			action := "added"
			if wasExisting {
				action = "merged"
			}
			absorbedIDs := make([]string, 0, len(absorbed))
			for _, a := range absorbed {
				absorbedIDs = append(absorbedIDs, asString(a))
			}
			logEntry := map[string]any{"run_time": now.Format(time.RFC3339), "action": action}
			if len(absorbedIDs) > 0 {
				logEntry["absorbed_metric_ids"] = absorbedIDs
			}
			w["ext_info"] = map[string]any{"merge_log": []map[string]any{logEntry}}
			groupDirty = append(groupDirty, w)
		}
		return groupDirty, nil
	})
	if err != nil {
		if isCtxStopped(ctx) {
			return nil, ErrPipelineStopped
		}
		return nil, err
	}
	for _, gd := range groupResults {
		dirty = append(dirty, gd...)
	}

	p.Logger.Info("metrics merge complete", "record_id", p.batchRecordID,
		"existing_loaded", len(existing), "new_enriched", len(newMetrics),
		"rule3_added", len(merged.Added), "static_merges", len(merged.StaticMerges),
		"rule4_pending_groups", len(merged.PendingGroups),
		"dirty_result", len(dirty), "record_stage", "merge_complete")
	return dirty, nil
}

func countMetricIdentity(metrics []map[string]any, field string) int {
	count := 0
	for _, metric := range metrics {
		if strings.TrimSpace(asString(metric[field])) != "" {
			count++
		}
	}
	return count
}

func countPendingMetrics(groups [][]map[string]any) int {
	count := 0
	for _, group := range groups {
		count += len(group)
	}
	return count
}

func countMergeSource(group []map[string]any, source string) int {
	count := 0
	for _, metric := range group {
		if asString(metric["_merge_source"]) == source {
			count++
		}
	}
	return count
}

func metricNames(metrics []map[string]any) []string {
	names := make([]string, 0, len(metrics))
	for _, metric := range metrics {
		names = append(names, asString(metric["metric_name"]))
	}
	return names
}

// metricContentEqual compares the fields the merge pipeline actually produces
// (DR4 dirty-check) — deliberately excludes metric_id, ext_info, and any
// internal "_merge_source" tag.
func metricContentEqual(existing, candidate map[string]any) bool {
	if !metricValueStructuresEqual(existing, candidate) {
		return false
	}
	fields := []string{"metric_name", "metric_subject", "metric_unit", "metric_value",
		"value_data_type", "value_range_type", "value_class", "threshold_or_target"}
	for _, f := range fields {
		if strings.TrimSpace(asString(existing[f])) != strings.TrimSpace(asString(candidate[f])) {
			return false
		}
	}
	existingSpans := strings.Join(normalizeSourceLineSpans(existing["source_line_spans"]), ",")
	candidateSpans := strings.Join(normalizeSourceLineSpans(candidate["source_line_spans"]), ",")
	if existingSpans != candidateSpans {
		return false
	}
	existingCats := strings.Join(metricCategoryKeysFromValue(existing["metric_categories"]), ",")
	candidateCats := strings.Join(metricCategoryKeysFromValue(candidate["metric_categories"]), ",")
	return existingCats == candidateCats
}

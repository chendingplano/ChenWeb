package docprocessing

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/chendingplano/deepdoc/server/api/ontology/policyaudit"
	appconfig "github.com/chendingplano/deepdoc/server/cmd/config"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	llmclients "github.com/chendingplano/shared/go/api/llm"
	"github.com/spf13/viper"
)

// ProductionRuntime is the fully initialized processor graph used by the
// command and by embedders such as benchmark workers.
type ProductionRuntime struct {
	Control    *ControlService
	Processors []Processor
	services   map[string]any
	config     ResolvedConfigSnapshot
	plan       ProductionProcessorPlan
}

// ResolvedConfigSnapshot is a deterministic, secret-free description of the
// effective production runtime configuration.
type ResolvedConfigSnapshot struct {
	Values        map[string]any `json:"values"`
	CanonicalJSON []byte         `json:"-"`
	Hash          string         `json:"hash"`
}

// ProductionRuntimeOptions lets embedders select the processors they intend
// to run without depending on command-global Viper state.
type ProductionRuntimeOptions struct {
	Logger             ApiTypes.JimoLogger
	Overrides          map[string]string
	RequiredProcessors []string
	DefaultProcessors  []string
	PlanFacts          ProductionPlanFacts
}

type productionRuntimeComponents struct {
	inputStore DocMetadataStore
	fixed      *FixedSizeChunkingService
	processors []Processor
	blocking   Processor
}

var buildProductionRuntimeComponents = defaultProductionRuntimeComponents

func defaultProductionRuntimeComponents(logger ApiTypes.JimoLogger) productionRuntimeComponents {
	newClient := func() *llmclients.OpenAIJSONClient {
		return &llmclients.OpenAIJSONClient{HTTPClient: &http.Client{Timeout: 100 * time.Second}}
	}
	inputStore := DocMetadataSQLStore{DB: ApiTypes.ProjectDBHandle}
	fixed := NewFixedSizeChunkingService(SQLStore{DB: ApiTypes.ProjectDBHandle}, newClient(), logger)
	phase := []Processor{NewChunkingProcessor(inputStore, fixed, logger), NewGenerateSummariesProcessor(inputStore, fixed, logger), NewGenerateTopicsProcessor(inputStore, fixed, logger)}
	all := []Processor{
		NewStaticAnalyzerProcessor(inputStore, newClient(), logger), phase[0], phase[1], phase[2],
		NewExtractSummariesProcessor(inputStore, ApiTypes.ProjectDBHandle, logger),
		NewExtractDocMetadataProcessor(inputStore, newClient(), logger),
		NewSemanticProjectionsProcessor(inputStore, SemanticProjectionsSQLStore{DB: ApiTypes.ProjectDBHandle}, newClient(), logger),
		NewStructuredKnowledgeProcessor(inputStore, StructuredKnowledgeSQLStore{DB: ApiTypes.ProjectDBHandle}, newClient(), logger),
		NewEntityProcessor(inputStore, EntityRelationSQLStore{DB: ApiTypes.ProjectDBHandle}, newClient(), logger),
		NewRelationProcessor(inputStore, EntityRelationSQLStore{DB: ApiTypes.ProjectDBHandle}, newClient(), logger),
		NewInventoryItemsProcessor(inputStore, InventoryItemsSQLStore{DB: ApiTypes.ProjectDBHandle}, newClient(), logger),
		NewMetricsProcessor(inputStore, newResolvingMetricsStore(ApiTypes.ProjectDBHandle), newClient(), logger),
		NewMetricsSimpleProcessor(inputStore, newResolvingMetricsStore(ApiTypes.ProjectDBHandle), newClient(), logger),
		NewProductsProcessor(inputStore, ProductsSQLStore{DB: ApiTypes.ProjectDBHandle}, newClient(), logger),
		NewMetricDefinitionsProcessor(newClient(), logger),
		NewProductStructureProcessor(),
		NewTestMethodsProcessor(newClient()),
		NewProvisionsProcessor(inputStore, ProvisionsSQLStore{DB: ApiTypes.ProjectDBHandle}, newClient(), logger),
		NewReferencesProcessor(inputStore, ApiTypes.ProjectDBHandle, newClient(), logger),
		NewSceneBlocksProcessor(inputStore, SceneObjectsSQLStore{DB: ApiTypes.ProjectDBHandle}, newClient(), logger),
		NewAnalyzeImagesProcessor(inputStore, ApiTypes.ProjectDBHandle, logger),
		NewNormalizeAssertionsProcessor(),
		NewAssociateSemanticsProcessor(),
		NewProjectSemanticsProcessor(logger),
	}
	return productionRuntimeComponents{inputStore: inputStore, fixed: fixed, processors: all, blocking: NewBlockingProcessor(inputStore, logger)}
}

// loadProductionPipelinePolicyState loads the authored pipeline registry,
// canonical policy bindings, and processor gates into the process.
// Registry-load failure keeps its documented legacy-equivalent fallback (a
// warning, not an error) -- it predates P5 and preserves P1's "no active
// policy means legacy behavior" invariant without a database dependency. A
// binding or gate load failure is different: it would leave the process
// running with "no policy binding/gate will apply" while behaving as though
// no active policy existed, which spec 2026080102 section 11 forbids. That
// failure is returned instead of warned, so NewProductionRuntime fails
// construction rather than starting in a silently degraded state (P5
// review 2026080302 finding P5-11).
// buildProductionResolver constructs the tier-3 applicability resolver from
// production dependencies (spec 2026080102 section 7). It is nil-safe: a
// configuration failure (missing model config, missing prompt) logs an error
// and returns nil, so routing degrades to today's behaviour instead of failing
// the whole runtime -- the same graceful-degrade convention newMetricCategoryResolver
// uses for the LLM category creator. This is now logged at Error (not Warn):
// since tier-3 runs by default (ClassifyDocumentEnabledFromEnv,
// classify-document.go), a nil resolver here silently disables the whole
// facet_tier3 feature server-wide, which is worth surfacing loudly rather
// than only in a warning an operator may filter out. The governing
// document-authority release id is resolved lazily per record via
// VocabularyReleases, not at construction.
func buildProductionResolver(db *sql.DB, logger ApiTypes.JimoLogger) *ApplicabilityResolver {
	classifier, err := newProductionDocumentClassifier(SQLStore{DB: db}, policyaudit.SQLStore{DB: db})
	if err != nil {
		if logger != nil {
			logger.Error("classify_document: tier-3 classifier unavailable; routing proceeds without classification",
				"env", "CLASSIFY_DOCUMENT_MODEL_NAME/MODEL_DEF_FILE",
				"error", err.Error())
		}
		return nil
	}
	return &ApplicabilityResolver{
		Classifier:         classifier,
		Facets:             SQLStore{DB: db},
		VocabularyReleases: VocabularyReleaseSQLStore{DB: db},
	}
}

func loadProductionPipelinePolicyState(ctx context.Context, logger ApiTypes.JimoLogger, registry PipelineRegistryStore, bindings PipelineBindingStore, gates PipelineGateStore, processorRegistry ProcessorRegistryStore) error {
	if err := LoadProductionPipelineRegistry(ctx, registry); err != nil && logger != nil {
		logger.Warn("failed to load authored pipeline registry, using legacy-equivalent fallback", "error", err)
	}
	// ADR 2026081001 DR7: kb.processor_registry is expected to be empty for
	// a long time (incremental adoption); a load failure just means every
	// processor still resolves from productionProcessorSpecs, same warn-not-
	// fail convention as the pipeline registry above.
	if err := LoadProcessorRegistry(ctx, processorRegistry); err != nil && logger != nil {
		logger.Warn("failed to load processor dependency registry, using hardcoded specs only", "error", err)
	}
	if err := LoadProductionPipelineBindings(ctx, bindings); err != nil {
		return fmt.Errorf("load canonical pipeline bindings: %w", err)
	}
	if err := LoadProductionPipelineGates(ctx, gates); err != nil {
		return fmt.Errorf("load processor gates: %w", err)
	}
	return nil
}

// NewProductionRuntime builds the same dependency-ordered graph as the
// doc-processor command. The optional logger argument is accepted as an any
// value to keep this seam convenient for command and worker callers.
func NewProductionRuntime(args ...any) (*ProductionRuntime, error) {
	var logger ApiTypes.JimoLogger
	var overrides map[string]string
	var required []string
	var defaults []string
	var planFacts ProductionPlanFacts
	explicitSelection := false
	for _, arg := range args {
		if l, ok := arg.(ApiTypes.JimoLogger); ok {
			logger = l
		}
		if m, ok := arg.(map[string]string); ok {
			overrides = m
		}
		if names, ok := arg.([]string); ok {
			required, explicitSelection = names, true
		}
		if opts, ok := arg.(ProductionRuntimeOptions); ok {
			logger, overrides, required, defaults, planFacts, explicitSelection = opts.Logger, opts.Overrides, opts.RequiredProcessors, opts.DefaultProcessors, opts.PlanFacts, true
		}
	}
	if !explicitSelection {
		required = configuredNames()
		defaults = configuredDefaultNames()
		if len(defaults) == 0 {
			defaults = append([]string(nil), required...)
		}
		required = append(required, "extract_doc_metadata")
	}
	if err := validateRequiredProcessors(required); err != nil {
		return nil, err
	}
	if len(defaults) > 0 {
		if err := validateRequiredProcessors(defaults); err != nil {
			return nil, fmt.Errorf("invalid default processors: %w", err)
		}
	}
	if len(planFacts.RequestedProcessors) == 0 {
		planFacts.RequestedProcessors = append([]string(nil), required...)
	}
	// Keep configuration overrides private to this runtime's graph factory.
	// Each event gets new processors, mutexes, accumulators and LLM clients;
	// database pools and the ControlService's pipeline admission stay shared.
	required = append([]string(nil), required...)
	overrides = cloneStringMap(overrides)
	buildComponents := buildProductionRuntimeComponents
	newComponents := func() (productionRuntimeComponents, error) {
		components := buildComponents(logger)
		if components.fixed == nil {
			return components, fmt.Errorf("production runtime: missing chunking service")
		}
		if err := applyRuntimeOverrides(components.fixed, overrides); err != nil {
			return components, err
		}
		if err := validateFixedRuntimeConfig(components.fixed, required, explicitSelection); err != nil {
			return components, err
		}
		components.processors = filterProcessors(components.processors, required)
		for _, p := range components.processors {
			if err := processorInitError(p); err != nil {
				return components, err
			}
			if m, ok := p.(*MetricsProcessor); ok {
				if err := applyMetricsRuntimeOverrides(m, overrides); err != nil {
					return components, err
				}
				if err := processorInitError(m); err != nil {
					return components, err
				}
			}
		}
		return components, nil
	}
	components, err := newComponents()
	if err != nil {
		return nil, err
	}
	fixed := components.fixed
	if _, err := DocPipelineModeFromEnv(); err != nil {
		return nil, err
	}
	// A nil ProjectDBHandle is the established "running without persistence"
	// mode this function otherwise tolerates throughout (InputStore,
	// EventStore, etc. are wired unconditionally below and simply no-op
	// when never called against a real DB). Only fail construction when a
	// database is actually configured and a genuine load failure occurs;
	// skipping entirely here preserves that mode instead of turning every
	// DB-less runtime construction into a hard failure.
	if ApiTypes.ProjectDBHandle != nil {
		if err := loadProductionPipelinePolicyState(context.Background(), logger,
			PipelineRegistrySQLStore{DB: ApiTypes.ProjectDBHandle},
			PipelineBindingSQLStore{DB: ApiTypes.ProjectDBHandle},
			PipelineGateSQLStore{DB: ApiTypes.ProjectDBHandle},
			ProcessorRegistrySQLStore{DB: ApiTypes.ProjectDBHandle},
		); err != nil {
			return nil, err
		}
	}
	// Run IDs come from shared.id_mgr; register the sequence above the existing run IDs.
	if ApiTypes.ProjectDBHandle != nil && ApiTypes.SharedDBHandle != nil {
		if err := ProvisionDocProcessRunSequence(context.Background(), ApiTypes.ProjectDBHandle, ApiTypes.SharedDBHandle); err != nil {
			return nil, err
		}
	}
	control := &ControlService{LeaseDB: ApiTypes.ProjectDBHandle, Logger: logger, InputStore: components.inputStore, EventStore: SQLStore{DB: ApiTypes.ProjectDBHandle}, RunStore: SQLStore{DB: ApiTypes.ProjectDBHandle}, PlanStore: SQLStore{DB: ApiTypes.ProjectDBHandle}, FacetStore: SQLStore{DB: ApiTypes.ProjectDBHandle}, Facets: SQLStore{DB: ApiTypes.ProjectDBHandle}, StopStore: StopRequestSQLStore{DB: ApiTypes.ProjectDBHandle}, RoutingClearances: RoutingClearanceStore{DB: ApiTypes.ProjectDBHandle}, RoutingAlarms: RoutingAlarmSQLWriter{DB: ApiTypes.ProjectDBHandle}, PolicyAudit: policyaudit.SQLStore{DB: ApiTypes.ProjectDBHandle}, Now: time.Now, MaxDocProcessPipelines: MaxDocProcessPipelinesFromEnv(), BlockingProcessor: components.blocking, Processors: filterProcessors(components.processors, required), DefaultProcessors: defaults}
	control.newRunProcessors = func() ([]Processor, Processor, error) {
		run, err := newComponents()
		return run.processors, run.blocking, err
	}
	// The tier-3 applicability resolver is always constructed; classify_document
	// itself is a routed processor (processor_plan.go) gated per-document via
	// an authored kb.pipeline_rules row, not an env var.
	// buildProductionResolver degrades to nil on config failure (missing
	// model config/prompt) rather than failing construction, so an
	// environment with no classifier model configured behaves exactly as
	// before -- ControlService simply carries no Resolver.
	control.Resolver = buildProductionResolver(ApiTypes.ProjectDBHandle, logger)
	engineConfig, err := appconfig.GetDocProcessorTaskEngine()
	if err != nil {
		return nil, err
	}
	// The window is built even for default_mode none: an auto_offpeak upload
	// still gives its task its own mode.
	control.TaskPolicy = taskEnginePolicy{
		DefaultMode: engineConfig.DefaultMode,
		CrossPeak:   engineConfig.CrossPeakMode,
		Window:      NewPeakWindowFromEnv(ApiTypes.ProjectDBHandle, logger),
		Logger:      logger,
		Events:      llmclients.DefaultUsageCaptureSink,
	}
	if logger != nil {
		logger.Info("doc-processor peak-hour control",
			"default_mode", engineConfig.DefaultMode,
			"cross_peak_mode", engineConfig.CrossPeakMode,
			"peak_hours_name", control.TaskPolicy.Window.Name)
	}
	plan, err := BuildProductionProcessorPlanFromFacts(planFacts)
	if err != nil {
		return nil, err
	}
	r := &ProductionRuntime{Control: control, Processors: control.Processors, services: map[string]any{"chunking": fixed.RuntimeConfig()}, plan: plan}
	for _, p := range control.Processors {
		if m, ok := p.(*MetricsProcessor); ok {
			r.services[m.Name()] = m.RuntimeConfig()
		}
		if p, ok := p.(*ExtractSummariesProcessor); ok {
			r.services[p.Name()] = map[string]any{"algorithm": p.Config.Algorithm, "sentence_count": p.Config.SentenceCount, "timeout": p.Config.Timeout.String()}
		}
	}
	r.config = makeResolvedConfig(control, r.services, r.plan)
	return r, nil
}

func (r *ProductionRuntime) Plan() ProductionProcessorPlan {
	if r == nil {
		return ProductionProcessorPlan{}
	}
	return r.plan
}

func validateFixedRuntimeConfig(fixed *FixedSizeChunkingService, required []string, explicit bool) error {
	if fixed == nil {
		return fmt.Errorf("production runtime: missing chunking service")
	}
	var checks []error
	if !explicit {
		checks = []error{fixed.PromptErr, fixed.ModelErr, fixed.SummaryPromptErr, fixed.SummaryModelErr, fixed.TranslationModelErr, fixed.FallbackModelErr}
	} else {
		enabled := map[string]bool{}
		for _, name := range resolveRequiredProcessors(required) {
			enabled[name] = true
		}
		if enabled["generate_topics"] {
			checks = append(checks, fixed.PromptErr, fixed.ModelErr, fixed.TranslationModelErr, fixed.FallbackModelErr)
		}
		if enabled["generate_summaries"] {
			checks = append(checks, fixed.SummaryPromptErr, fixed.SummaryModelErr, fixed.TranslationModelErr)
		}
	}
	for _, err := range checks {
		if err != nil {
			return err
		}
	}
	return nil
}

func processorInitError(p Processor) error {
	switch x := p.(type) {
	case *MetricsProcessor:
		for _, e := range []error{x.MentionPromptErr, x.RelationPromptErr, x.MergeResolvePromptErr, x.MentionModelErr, x.RelationModelErr, x.MergeResolveModelErr, x.FallbackMentionModelErr, x.FallbackMergeResolveModelErr} {
			if e != nil {
				return e
			}
		}
	}
	return nil
}

// metricsTwoPassOverrides are extract_metrics' own keys; extract_metrics_simple ignores them, and
// extract_metrics ignores the EXTRACT_METRICS_SIMPLE_* keys. Merge-resolve and task keys apply to both.
var metricsTwoPassOverrides = map[string]bool{
	"EXTRACT_METRIC_CANDIDATES_PROMPT": true, "ENRICH_METRICS_PROMPT": true, "EXTRACT_METRICS_PROMPT": true,
	"EXTRACT_METRIC_CANDIDATES_MODEL_NAME": true, "ENRICH_METRICS_MODEL_NAME": true, "EXTRACT_METRICS_MODEL_NAME": true,
	"EXTRACT_METRIC_CANDIDATES_MODEL_FALLBACK": true, "METRIC_ENRICH_GROUP_SIZE": true,
}

func applyMetricsRuntimeOverrides(p *MetricsProcessor, o map[string]string) error {
	for k, v := range o {
		key := strings.ToUpper(k)
		if (p.simple && metricsTwoPassOverrides[key]) || (!p.simple && strings.HasPrefix(key, "EXTRACT_METRICS_SIMPLE_")) {
			continue
		}
		switch key {
		case "EXTRACT_METRICS_SIMPLE_PROMPT":
			p.setSimplePrompt(loadPromptByRef(v))
		case "EXTRACT_METRICS_SIMPLE_MODEL_NAME":
			p.setSimpleModel(loadModelConfigByRef(v, "MODEL_DEF_FILE"))
		case "EXTRACT_METRIC_CANDIDATES_PROMPT":
			p.MentionPromptText, p.MentionPromptRef, p.MentionPromptPath, p.MentionPromptErr = loadPromptByRef(v)
		case "ENRICH_METRICS_PROMPT", "EXTRACT_METRICS_PROMPT":
			p.RelationPromptText, p.RelationPromptRef, p.RelationPromptPath, p.RelationPromptErr = loadPromptByRef(v)
			p.PromptText, p.PromptRef, p.PromptPath, p.PromptErr = p.RelationPromptText, p.RelationPromptRef, p.RelationPromptPath, p.RelationPromptErr
		case "METRIC_MERGE_RESOLVE_PROMPT":
			p.MergeResolvePromptText, p.MergeResolvePromptRef, p.MergeResolvePromptPath, p.MergeResolvePromptErr = loadPromptByRef(v)
		case "EXTRACT_METRIC_CANDIDATES_MODEL_NAME":
			p.MentionModelRef, p.MentionModelCfgPath, p.MentionModelCfg, p.MentionModelErr = loadModelConfigByRef(v, "MODEL_DEF_FILE")
			p.MentionModelName = p.MentionModelCfg.ModelName
		case "ENRICH_METRICS_MODEL_NAME", "EXTRACT_METRICS_MODEL_NAME":
			p.RelationModelRef, p.RelationModelCfgPath, p.RelationModelCfg, p.RelationModelErr = loadModelConfigByRef(v, "MODEL_DEF_FILE")
			p.RelationModelName = p.RelationModelCfg.ModelName
			p.ModelRef, p.ModelCfgPath, p.ModelName, p.ModelErr = p.RelationModelRef, p.RelationModelCfgPath, p.RelationModelName, p.RelationModelErr
		case "METRIC_MERGE_RESOLVE_MODEL_NAME":
			p.MergeResolveModelRef, p.MergeResolveModelCfgPath, p.MergeResolveModelCfg, p.MergeResolveModelErr = loadModelConfigByRef(v, "MODEL_DEF_FILE")
			p.MergeResolveModelName = p.MergeResolveModelCfg.ModelName
		case "EXTRACT_METRIC_CANDIDATES_MODEL_FALLBACK":
			p.FallbackMentionModelRef, p.FallbackMentionModelCfgPath, p.FallbackMentionModelCfg, p.FallbackMentionModelErr = loadModelConfigByRef(v, "MODEL_DEF_FILE")
			p.FallbackMentionModelName = p.FallbackMentionModelCfg.ModelName
		case "METRIC_MERGE_RESOLVE_MODEL_FALLBACK":
			p.FallbackMergeResolveModelRef, p.FallbackMergeResolveModelCfgPath, p.FallbackMergeResolveModelCfg, p.FallbackMergeResolveModelErr = loadModelConfigByRef(v, "MODEL_DEF_FILE")
			p.FallbackMergeResolveModelName = p.FallbackMergeResolveModelCfg.ModelName
		case "METRIC_ENRICH_GROUP_SIZE":
			n, e := strconv.Atoi(v)
			if e != nil || n < 1 {
				return fmt.Errorf("invalid METRIC_ENRICH_GROUP_SIZE")
			}
			p.MetricEnrichGroupSize = n
		case "EXTRACT_METRICS_MAX_TASKS":
			n, e := strconv.Atoi(v)
			if e != nil || n < 1 {
				return fmt.Errorf("invalid EXTRACT_METRICS_MAX_TASKS")
			}
			p.MaxTasks = n
		case "CHUNK_SIZE", "CHUNK_OVERLAP_PERCENT":
		default:
			continue
		}
	}
	return nil
}

func applyRuntimeOverrides(f *FixedSizeChunkingService, o map[string]string) error {
	for k, v := range o {
		switch strings.ToUpper(k) {
		case "CHUNK_SIZE":
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 {
				return fmt.Errorf("invalid CHUNK_SIZE")
			}
			f.ChunkSize = n
		case "CHUNK_OVERLAP_PERCENT":
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 {
				return fmt.Errorf("invalid CHUNK_OVERLAP_PERCENT")
			}
			f.OverlapPercent = n
		case "EXTRACT_METRIC_CANDIDATES_PROMPT", "ENRICH_METRICS_PROMPT", "EXTRACT_METRICS_PROMPT", "METRIC_MERGE_RESOLVE_PROMPT", "EXTRACT_METRIC_CANDIDATES_MODEL_NAME", "ENRICH_METRICS_MODEL_NAME", "EXTRACT_METRICS_MODEL_NAME", "METRIC_MERGE_RESOLVE_MODEL_NAME", "EXTRACT_METRIC_CANDIDATES_MODEL_FALLBACK", "METRIC_MERGE_RESOLVE_MODEL_FALLBACK", "METRIC_ENRICH_GROUP_SIZE", "EXTRACT_METRICS_MAX_TASKS":
			// Applied after the metrics processor is initialized.
		default:
			return fmt.Errorf("unsupported runtime override %q", k)
		}
	}
	return nil
}

func configuredNames() []string {
	if defaults, err := LoadPipelineDefaults(PipelineDefaultsPath()); err == nil && defaults.RequiredProcessors != nil {
		return append([]string(nil), (*defaults.RequiredProcessors)...)
	}
	if names := viper.GetStringSlice("doc-processing.required_processors"); len(names) > 0 {
		return names
	}
	required, _ := appconfig.GetDocProcessingProcessors()
	return required
}

// configuredDefaultNames returns the system default processors: the operator
// override in doc-pipeline-defaults.json when present, otherwise the Default
// package of [doc-processing-packages], falling back to
// [doc-processing].default_processors.
func configuredDefaultNames() []string {
	if defaults, err := LoadPipelineDefaults(PipelineDefaultsPath()); err == nil && defaults.DefaultProcessors != nil {
		return append([]string(nil), (*defaults.DefaultProcessors)...)
	}
	if names := viper.GetStringSlice("doc-processing-packages.default"); len(names) > 0 {
		return names
	}
	if names := appconfig.GetDocProcessingDefaultPackage(); len(names) > 0 {
		return names
	}
	if names := viper.GetStringSlice("doc-processing.default_processors"); len(names) > 0 {
		return names
	}
	_, defaults := appconfig.GetDocProcessingProcessors()
	return defaults
}

func resolveRequiredProcessors(requested []string) []string {
	wanted := map[string]bool{"static_analyzer": true, "chunking": true}
	for _, name := range requested {
		wanted[normalizeRuntimeName(name)] = true
	}
	productionOrder := append([]string{"static_analyzer", "chunking"}, optionalProductionProcessorOrder...)
	out := make([]string, 0, len(productionOrder))
	for _, name := range productionOrder {
		if wanted[name] {
			out = append(out, name)
		}
	}
	return out
}

func validateRequiredProcessors(requested []string) error {
	for _, raw := range requested {
		name := normalizeRuntimeName(raw)
		if name == "static_analyzer" || name == "chunking" {
			continue
		}
		if _, ok := CanonicalOptionalProductionProcessor(raw); !ok {
			return fmt.Errorf("unknown required processor %q", raw)
		}
	}
	return nil
}

func filterProcessors(processors []Processor, required []string) []Processor {
	plan, err := BuildProductionProcessorPlan(required)
	if err != nil {
		return nil
	}
	byName := map[string]Processor{}
	for _, p := range processors {
		if p == nil {
			continue
		}
		byName[normalizeRuntimeName(p.Name())] = p
	}
	out := make([]Processor, 0, len(processors))
	for _, name := range plan.ExecutionOrder() {
		if p, ok := byName[normalizeRuntimeName(name)]; ok && p != nil {
			out = append(out, p)
		}
	}
	return out
}

func normalizeRuntimeName(s string) string {
	s = strings.ToLower(strings.TrimSpace(strings.ReplaceAll(s, "-", "_")))
	if s == "extract_metadata" {
		return "extract_doc_metadata"
	}
	return s
}

func (r *ProductionRuntime) AllowedOverrides() map[string][]string {
	return map[string][]string{
		"chunking":               {"CHUNK_SIZE", "CHUNK_OVERLAP_PERCENT"},
		"extract_metrics":        {"EXTRACT_METRIC_CANDIDATES_PROMPT", "EXTRACT_METRIC_CANDIDATES_MODEL_NAME", "EXTRACT_METRIC_CANDIDATES_MODEL_FALLBACK", "ENRICH_METRICS_PROMPT", "ENRICH_METRICS_MODEL_NAME", "EXTRACT_METRICS_MODEL_NAME", "METRIC_MERGE_RESOLVE_PROMPT", "METRIC_MERGE_RESOLVE_MODEL_NAME", "METRIC_MERGE_RESOLVE_MODEL_FALLBACK", "METRIC_ENRICH_GROUP_SIZE", "EXTRACT_METRICS_MAX_TASKS"},
		"extract_metrics_simple": {"EXTRACT_METRICS_SIMPLE_PROMPT", "EXTRACT_METRICS_SIMPLE_MODEL_NAME", "METRIC_MERGE_RESOLVE_PROMPT", "METRIC_MERGE_RESOLVE_MODEL_NAME", "METRIC_MERGE_RESOLVE_MODEL_FALLBACK", "EXTRACT_METRICS_MAX_TASKS"},
	}
}

func (r *ProductionRuntime) ResolvedConfig() ResolvedConfigSnapshot {
	if r == nil || r.Control == nil {
		return ResolvedConfigSnapshot{}
	}
	if r.config.Hash == "" {
		r.config = makeResolvedConfig(r.Control, r.services, r.plan)
	}
	return r.config
}
func makeResolvedConfig(c *ControlService, services map[string]any, plan ProductionProcessorPlan) ResolvedConfigSnapshot {
	names := []string{}
	defaults := []string{}
	if c != nil {
		for _, p := range c.Processors {
			names = append(names, p.Name())
		}
		defaults = append(defaults, c.DefaultProcessors...)
	}
	sort.Strings(names)
	pipelineMode, pipelineModeErr := DocPipelineModeFromEnv()
	if pipelineModeErr != nil {
		pipelineMode = ""
	}
	v := map[string]any{"processors": names, "default_processors": defaults, "max_doc_process_pipelines": 0, "run_doc_processor_concurrent": RunDocProcessorConcurrentFromEnv(), "chunk_size": envInt("CHUNK_SIZE", DefaultChunkSize, 1), "chunk_overlap_percent": envInt("CHUNK_OVERLAP_PERCENT", DefaultOverlapPercent, 0), "processor_plan_steps": plan.Steps(), "processor_plan_facts": plan.Facts(), "processor_pipeline_binding": plan.PipelineBinding(), "processor_pipeline_selection": plan.PipelineSelection(), "processor_pipeline_spec": plan.PipelineSpec(), "processor_pipeline_mode": pipelineMode}
	v["processor_routing_snapshot"] = plan.RoutingSnapshot()
	v["prompt_hashes"] = map[string]string{}
	v["model_references"] = map[string]any{}
	v["concurrency"] = map[string]any{"run_doc_processor_concurrent": RunDocProcessorConcurrentFromEnv()}
	v["seed_support"] = false
	if services != nil {
		v["services"] = services
		for name, raw := range services {
			if cfg, ok := raw.(map[string]any); ok {
				if name == "chunking" {
					if n, ok := cfg["chunk_size"].(int); ok {
						v["chunk_size"] = n
					}
					if n, ok := cfg["overlap_percent"].(int); ok {
						v["chunk_overlap_percent"] = n
					}
				}
				for k, x := range cfg {
					if strings.Contains(k, "model") {
						v["model_references"].(map[string]any)[name+"."+k] = x
					}
					if strings.Contains(k, "prompt") {
						if m, ok := x.(map[string]any); ok {
							if h, ok := m["content_sha256"].(string); ok && h != "" {
								v["prompt_hashes"].(map[string]string)[name+"."+k] = h
							}
						}
					}
				}
			}
		}
	}
	if c != nil {
		v["max_doc_process_pipelines"] = c.MaxDocProcessPipelines
	}
	b, _ := json.Marshal(v)
	h := sha256.Sum256(b)
	return ResolvedConfigSnapshot{Values: v, CanonicalJSON: b, Hash: hex.EncodeToString(h[:])}
}

package docreviews

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	docprocessing "github.com/chendingplano/deepdoc/server/api/doc-processing"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/lib/pq"
)

// metricsReviewer is the cross-document metric consistency reviewer (P5, aspect
// "metrics"; ADR 2026063002). Unlike text reviewers it does not read the document
// body: it loads the document's extracted metrics and compares each against
// semantically-related metrics in OTHER documents. Semantic similarity is discovered
// LIVE at review time via the hybrid search engine (searchengine.Similar, Branch A) rather
// than from precomputed hybrid_search/semantically_related edges — on-the-fly search is
// always fresh and needs no inbound/outbound edge bookkeeping. Branch B adds metrics
// sharing a category key; Branch C adds object-anchored metrics retrieved before the
// LLM/tool loop.
//
// It uses ReviewStrategy StrategyDocument and Input="artifact", so the prompt-cache
// scheduler routes it to runReviewersLegacy, which calls ReviewDocument directly.
//
// Per ADR 2026070201 AR2/AR3 (amended 2026-11-10) each per-metric call carries
// the extraction chunk containing the metric as its source passage, and units
// are executed chunk-grouped (seed → stagger → remainder). With
// max_tool_turns > 0 the call runs the DR10b tool loop (AR4) instead of the
// one-shot JSON extraction.
type metricsReviewer struct {
	client       LLMJSONExtractor
	toolClient   LLMChatClient
	toolRegistry map[string]ReviewTool
	logger       ApiTypes.JimoLogger
	db           *sql.DB
	runID        int64
	logStore     ReviewLogsStore
	maxTasks     int
	maxMatches   int // cap on matching metrics per doc metric (METRIC_REVIEW_MAX_MATCHES)
	maxMetrics   int // cap on doc metrics reviewed; 0 = no cap (METRIC_REVIEW_MAX_METRICS)
}

func (r *metricsReviewer) Name() string             { return "metrics" }
func (r *metricsReviewer) Group() string            { return "P5" }
func (r *metricsReviewer) Strategy() ReviewStrategy { return StrategyDocument }

// metricView is the JSON-serializable subset of a metric sent to the LLM.
type metricView struct {
	MetricID          string   `json:"metric_id,omitempty"`
	MetricName        string   `json:"metric_name,omitempty"`
	MetricNameEn      string   `json:"metric_name_en,omitempty"`
	Subject           string   `json:"metric_subject,omitempty"`
	SubjectEn         string   `json:"metric_subject_en,omitempty"`
	Description       string   `json:"metric_desc,omitempty"`
	DescriptionEn     string   `json:"metric_desc_en,omitempty"`
	Context           string   `json:"metric_context,omitempty"`
	ContextEn         string   `json:"metric_context_en,omitempty"`
	Value             string   `json:"metric_value,omitempty"`
	Unit              string   `json:"metric_unit,omitempty"`
	UnitEn            string   `json:"metric_unit_en,omitempty"`
	ValueDataType     string   `json:"value_data_type,omitempty"`
	ValueRangeType    string   `json:"value_range_type,omitempty"`
	ValueClass        string   `json:"value_class,omitempty"`
	ValueClassEn      string   `json:"value_class_en,omitempty"`
	FormulaDefinition string   `json:"formula_or_definition,omitempty"`
	ThresholdTarget   string   `json:"threshold_or_target,omitempty"`
	Frequency         string   `json:"measurement_frequency,omitempty"`
	LocationType      string   `json:"location_type,omitempty"`
	TableSection      string   `json:"table_name_or_section,omitempty"`
	Categories        []string `json:"metric_categories,omitempty"`
	SourceLineSpans   []string `json:"source_line_spans,omitempty"`
}

// docMetric is one metric extracted from the document under review.
type docMetric struct {
	id    int64
	view  metricView
	spans []string
}

// matchedMetric is a candidate match from another document, with provenance.
type matchedMetric struct {
	view       metricView
	recordID   int64
	filename   string
	title      string // source document title (authority classification, AR5 §3)
	docNo      string // source document number from kb.inputs.doc_metadata
	via        string // "hybrid_search" | "metric_category" | "object_anchor"
	confidence float64
	context    []map[string]any
}

func (r *metricsReviewer) ReviewDocument(
	ctx context.Context,
	recordID int64,
	cfg ReviewerConfig,
) ([]ReviewFinding, error) {
	if r.db == nil {
		return nil, fmt.Errorf("(MID_26063002) metrics reviewer: nil db handle")
	}

	docMetrics, err := r.loadRecordMetrics(ctx, recordID)
	if err != nil {
		return nil, fmt.Errorf("(MID_26063003) load metrics for record %d: %w", recordID, err)
	}
	if len(docMetrics) == 0 {
		r.logger.Info("metrics review skipped: no metrics", "record_id", recordID)
		return nil, nil
	}
	if r.maxMetrics > 0 && len(docMetrics) > r.maxMetrics {
		docMetrics = docMetrics[:r.maxMetrics]
	}

	matches, err := r.buildMatches(ctx, recordID, docMetrics)
	if err != nil {
		return nil, fmt.Errorf("(MID_26063004) build metric matches for record %d: %w", recordID, err)
	}
	if err := r.hydrateMatchedMetricContexts(ctx, matches); err != nil {
		return nil, err
	}

	// Only review metrics that have at least one cross-document match.
	type reviewUnit struct {
		dm      docMetric
		matches []matchedMetric
	}
	var units []reviewUnit
	for i, dm := range docMetrics {
		if ms := matches[i]; len(ms) > 0 {
			units = append(units, reviewUnit{dm: dm, matches: ms})
		}
	}
	if len(units) == 0 {
		r.logger.Info("metrics review: no cross-document matches", "record_id", recordID, "metrics", len(docMetrics))
		return nil, nil
	}

	// Each call carries the metric's extraction chunk as its source passage.
	// Loading source evidence is required; a failure aborts the reviewer.
	chunks, err := loadArtifactReviewChunks(ctx, recordID, r.logger)
	if err != nil {
		r.logger.Warn("metrics review: extraction chunks unavailable; aborting reviewer",
			"record_id", recordID, "error", err)
		return nil, fmt.Errorf("load review source chunks: %w", err)
	}

	r.logger.Info("metrics review running",
		"record_id", recordID,
		"metrics", len(docMetrics),
		"reviewed_metrics", len(units),
		"chunks", len(chunks),
	)

	// Group units by source chunk and run seed → stagger → remainder.
	execUnits := make([]artifactReviewUnit, len(units))
	for i := range units {
		i := i
		u := units[i]
		cIdx, passage, truncated := sourceChunkFor(u.dm.spans, chunks)
		execUnits[i] = artifactReviewUnit{
			chunkIdx: cIdx,
			run: func(workerCtx context.Context) ([]ReviewFinding, error) {
				return r.reviewMetric(workerCtx, recordID, i, cfg, u.dm, u.matches, passage, truncated)
			},
		}
	}
	return runArtifactUnitsChunkGrouped(ctx, r.maxTasks, execUnits, cfg, r.Name(), r.logger, recordID, cfg.OnProgress)
}

// reviewMetric runs one LLM comparison for a single doc metric and its matches.
// passage is the compact extraction chunk containing the metric; empty when
// no chunk resolved.
func (r *metricsReviewer) reviewMetric(
	ctx context.Context,
	recordID int64,
	index int,
	cfg ReviewerConfig,
	dm docMetric,
	ms []matchedMetric,
	passage string,
	truncated bool,
) ([]ReviewFinding, error) {
	if cfg.MaxToolTurns > 0 && r.toolClient == nil {
		return nil, fmt.Errorf("tool review requested but tool client is unavailable")
	}
	start := time.Now()
	logEntry := ReviewLogEntry{
		InputRecordID: recordID,
		RunID:         r.runID,
		Pass:          "P5",
		Aspect:        "metrics",
		UnitType:      "metric",
		UnitKey:       metricLogUnitKey(dm),
		UnitLocation:  map[string]any{"line_spans": append([]string(nil), dm.spans...)},
		MatchedUnits:  matchedMetricsPayload(ms),
		Detail: map[string]any{
			"metric_index": index,
			"match_count":  len(ms),
			"model_name":   cfg.ModelName,
			"prompt_ref":   cfg.PromptRef,
		},
	}

	matchesSentToLLM := limitMatchesToLLM(ms)
	payloadObj := map[string]any{
		"metric_under_review": dm.view,
		"artifact_line_spans": dm.spans,
		"matching_metrics":    matchedMetricsPayload(matchesSentToLLM),
	}
	if truncated {
		// The metric's spans run past its source chunk; tell the model so it
		// does not misread the cut-off as an extraction error.
		payloadObj["context_truncated"] = true
	}
	payloadJSON := marshalArtifactPayload(payloadObj)
	if payloadJSON == "" {
		r.logger.Warn("metrics review: marshal payload failed", "record_id", recordID, "metric_index", index)
		logEntry.Outcome = "error"
		logEntry.Detail["error"] = "marshal payload failed"
		_ = r.saveReviewLog(ctx, logEntry)
		return nil, fmt.Errorf("marshal review payload failed")
	}

	var findings []ReviewFinding
	var payload map[string]any
	var cacheHitTokens, cacheMissTokens int
	var llmEventIDs []string
	if cfg.MaxToolTurns > 0 && r.toolClient != nil {
		tools := selectTools(r.toolRegistry, cfg.Tools)
		// r.logger.Info("prompt", "promptName", cfg.PromptRef)
		userCtx := artifactReviewToolUserContext(passage, artifactReviewTaskText(cfg.PromptText, payloadJSON))
		callInfo := docReviewCallInfo(ctx, map[string]any{"metric_id": dm.view.MetricID})
		loopFindings, loopPayload, loopUsage, loopErr := runToolUseReviewWithPayload(
			ctx, r.toolClient, cfg.ModelName, cfg, cfg.PromptText,
			userCtx, tools, recordID, r.logger, "review_metrics", callInfo, "MID-20260706-011",
		)
		if loopUsage != nil {
			cacheHitTokens = loopUsage.PromptCacheHitTokens
			cacheMissTokens = loopUsage.PromptCacheMissTokens
			llmEventIDs = loopUsage.EventIDs
		}
		if loopErr != nil {
			r.logger.Warn("metrics review tool-use loop failed; aborting reviewer at metric",
				"record_id", recordID, "metric_index", index, "error", loopErr)
			logEntry.Detail["error"] = loopErr.Error()
			return loopFindings, loopErr
		}
		findings = loopFindings
		payload = loopPayload
	} else {
		// Source-first layout: the chunk is the document input; the rubric plus
		// the per-metric payload form the task tail. Without a chunk the payload
		// itself is the document input.
		promptText, inputText := cfg.PromptText, payloadJSON
		if passage != "" {
			promptText, inputText = artifactReviewTaskText(cfg.PromptText, payloadJSON), passage
		}
		out, err := r.client.ExtractJSON(ctx, newDocReviewLLMJSONInput(
			ctx, cfg.PromptRef, promptText, cfg.ModelName, inputText,
			"review_metrics", "MID-20260920-02"))
		if err != nil {
			r.logger.Warn("metrics review metric failed; aborting reviewer",
				"record_id", recordID, "metric_index", index, "error", err)
			logEntry.Outcome = "error"
			logEntry.Detail["error"] = err.Error()
			_ = r.saveReviewLog(ctx, logEntry)
			return nil, err
		}
		findings, err = validatedFindingsJSON(out, cfg.ModelName)
		if err != nil {
			return nil, err
		}
		payload = out
		cacheHitTokens = reviewLLMCacheHitTokens(r.client)
		cacheMissTokens = reviewLLMCacheMissTokens(r.client)
		if usage := lastReviewJSONUsage(r.client); usage != nil && usage.EventID != "" {
			llmEventIDs = []string{usage.EventID}
		}
	}

	if analyses := parseMetricAnalysesJSON(payload); len(analyses) > 0 {
		metricSummary := parseMetricSummaryJSON(payload)
		if af := metricAnalysesAsFinding(dm, metricSummary, analyses); af != nil {
			findings = append(findings, *af)
		}
	}

	loc := strings.Join(dm.spans, ",")
	artifactFields, _ := json.Marshal(dm.view)
	matchedByID := make(map[string]metricView, len(ms))
	for _, m := range ms {
		if m.view.MetricID != "" {
			matchedByID[m.view.MetricID] = m.view
		}
	}
	for i := range findings {
		findings[i].Pass = "P5"
		findings[i].Aspect = "metrics"
		findings[i].ArtifactID = dm.view.MetricID
		findings[i].ArtifactFields = artifactFields
		if matched, ok := matchedByID[findings[i].RelatedArtifactID]; ok {
			if relatedFields, err := json.Marshal(matched); err == nil {
				findings[i].RelatedArtifactFields = relatedFields
			}
		}
		if findings[i].FindingType == "" {
			findings[i].FindingType = "issue"
		}
		if findings[i].Severity == "" {
			findings[i].Severity = "low"
		}
		if findings[i].Location == "" {
			findings[i].Location = loc
		}
	}
	logEntry.Findings = append([]ReviewFinding(nil), findings...)
	logEntry.Detail["cache_hit_tokens"] = cacheHitTokens
	logEntry.Detail["cache_miss_tokens"] = cacheMissTokens
	logEntry.Detail["ms_used"] = time.Since(start).Milliseconds()
	if len(llmEventIDs) > 0 {
		logEntry.Detail["llm_usage_event_ids"] = llmEventIDs
	}
	if truncated {
		logEntry.Detail["context_truncated"] = true
	}
	if len(findings) > 0 {
		logEntry.Outcome = "findings_emitted"
	} else if logEntry.Outcome == "" {
		logEntry.Outcome = "no_issue"
	}
	if err := r.saveReviewLog(ctx, logEntry); err != nil {
		return nil, err
	}

	r.logger.Info("metrics review metric done",
		"record_id", recordID,
		"metric_index", index,
		"metric_id", dm.view.MetricID,
		"matches", len(ms),
		"matches_sent_to_llm", len(matchesSentToLLM),
		"findings", len(findings),
		"ms_used", time.Since(start).Milliseconds(),
		"cache_hit_tokens", cacheHitTokens,
		"cache_miss_tokens", cacheMissTokens,
		"llm_usage_event_ids", llmEventIDs,
	)
	return findings, nil
}

// MetricAnalysis is one entry of the metrics reviewer's mandatory per-candidate
// classification record (prompt-review-metrics-v4 `analyses`), folded into the
// RelatedArtifacts array of a single per-metric analysis row in
// kb.doc_review_findings (one row per metric-under-review, not one per
// candidate). Relationship is one of the five classifications the prompt
// emits: "same_consistent", "same_conflict", "related_distinct", "unrelated",
// "undetermined" (ADR 2026063002). The Go pipeline treats it as opaque
// provenance — it is stored and rendered verbatim, never branched on — so
// new/changed prompt vocabulary needs no code change here, only in the prompt
// and this comment.
type MetricAnalysis struct {
	RelatedArtifactID string
	RelatedRecordID   int64
	Relationship      string
	Summary           string
}

// parseMetricAnalysesJSON extracts []MetricAnalysis from the raw JSON payload
// returned by the LLM. Expected shape: {"analyses": [...]}.
func parseMetricAnalysesJSON(payload map[string]any) []MetricAnalysis {
	if payload == nil {
		return nil
	}
	raw, ok := payload["analyses"]
	if !ok {
		return nil
	}
	arr, ok := raw.([]any)
	if !ok {
		return nil
	}
	out := make([]MetricAnalysis, 0, len(arr))
	for _, item := range arr {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		summary := strings.TrimSpace(asString(m["summary"]))
		if summary == "" {
			continue
		}
		out = append(out, MetricAnalysis{
			RelatedArtifactID: strings.TrimSpace(asString(m["related_artifact_id"])),
			RelatedRecordID:   int64(asFloat64(m["related_record_id"])),
			Relationship:      strings.TrimSpace(asString(m["relationship"])),
			Summary:           summary,
		})
	}
	return out
}

// parseMetricSummaryJSON extracts the one-time "metric_summary" string from
// the raw JSON payload returned by the LLM (prompt-review-metrics-v6). Empty
// when absent.
func parseMetricSummaryJSON(payload map[string]any) string {
	if payload == nil {
		return ""
	}
	return strings.TrimSpace(asString(payload["metric_summary"]))
}

// metricAnalysesAsFinding folds every candidate's MetricAnalysis into a single
// ReviewFinding for the metric under review (one kb.doc_review_findings row
// per metric, not one per candidate). metricSummary becomes the row's
// Description; per-candidate detail lives in RelatedArtifacts. Returns nil
// when analyses is empty — a metric with no candidate analyses gets no row.
func metricAnalysesAsFinding(dm docMetric, metricSummary string, analyses []MetricAnalysis) *ReviewFinding {
	related := make([]RelatedArtifactAnalysis, 0, len(analyses))
	for _, a := range analyses {
		summary := strings.TrimSpace(a.Summary)
		if summary == "" {
			continue
		}
		related = append(related, RelatedArtifactAnalysis{
			RelatedArtifactID: strings.TrimSpace(a.RelatedArtifactID),
			RelatedRecordID:   a.RelatedRecordID,
			Relationship:      strings.TrimSpace(a.Relationship),
			Summary:           summary,
		})
	}
	if len(related) == 0 {
		return nil
	}
	return &ReviewFinding{
		Pass:             "P5",
		Aspect:           "metrics",
		Severity:         "info",
		FindingType:      "analysis",
		Title:            fmt.Sprintf("Metric comparison: %s (%d candidates)", dm.view.MetricID, len(related)),
		Description:      metricSummary,
		Evidence:         fmt.Sprintf("metric_under_review=%s; candidates=%d", dm.view.MetricID, len(related)),
		Location:         strings.Join(dm.spans, ","),
		Confidence:       1.0,
		ArtifactID:       dm.view.MetricID,
		ResultKind:       "metric_analysis",
		RelatedArtifacts: related,
	}
}

func (r *metricsReviewer) saveReviewLog(ctx context.Context, entry ReviewLogEntry) error {
	if r.logStore == nil || r.runID == 0 {
		return nil
	}
	if _, err := r.logStore.SaveLogs(ctx, []ReviewLogEntry{entry}); err != nil {
		if r.logger != nil {
			r.logger.Error("metrics review: save review log failed", "run_id", r.runID, "unit_key", entry.UnitKey, "error", err)
		}
		return fmt.Errorf("persist metric review log: %w", err)
	}
	return nil
}

func metricLogUnitKey(dm docMetric) string {
	if id := strings.TrimSpace(dm.view.MetricID); id != "" {
		if dm.id > 0 {
			return fmt.Sprintf("%s#%d", id, dm.id)
		}
		return id
	}
	return fmt.Sprintf("%d", dm.id)
}

// matchedMetricsPayload serializes the matched candidates. Raw RRF scores are
// replaced by 1-based rank (AR5 §4: tiny hybrid-search scores read as
// "unrelated"), and each match carries its source document's authority class
// (AR5 §3) so severity can weight conflicts with governing standards.
func matchedMetricsPayload(ms []matchedMetric) []map[string]any {
	out := make([]map[string]any, 0, len(ms))
	for i, m := range ms {
		out = append(out, map[string]any{
			"metric":               m.view,
			"source_record_id":     m.recordID,
			"source_filename":      m.filename,
			"source_doc_authority": docAuthorityClass(m.docNo, m.title, m.filename),
			"match_via":            m.via,
			"match_rank":           i + 1,
			"source_context":       m.context,
		})
	}
	return out
}

// buildMatches loads the artifact-graph inputs and assembles, per doc-metric index,
// the deduped & capped list of matching metrics across the three branches (ADR DR1).
// IO is isolated here; the pure assembly lives in assembleMatches.
func (r *metricsReviewer) buildMatches(
	ctx context.Context,
	recordID int64,
	docMetrics []docMetric,
) (map[int][]matchedMetric, error) {
	catKeySet := make(map[string]struct{})
	for _, dm := range docMetrics {
		for _, c := range dm.view.Categories {
			if c = strings.TrimSpace(c); c != "" {
				catKeySet[c] = struct{}{}
			}
		}
	}

	// Branch A: semantically-similar metrics discovered LIVE (no materialized edges). A
	// single hybrid search per doc metric finds close metrics regardless of when the other
	// document was indexed, so no inbound/outbound edge bookkeeping is needed.
	hybridMatches := make(map[int][]docprocessing.OnTheFlySemanticMatch, len(docMetrics))
	for i, dm := range docMetrics {
		if dm.view.MetricID == "" {
			continue
		}
		hits, err := findSimilarMatches(ctx, r.db, "metric", dm.view.MetricID, recordID, r.maxMatches)
		if err != nil {
			return nil, err
		}
		if len(hits) > 0 {
			hybridMatches[i] = hits
		}
	}

	artifactIDs := make([]string, len(docMetrics))
	for i, dm := range docMetrics {
		artifactIDs[i] = dm.view.MetricID
	}
	objectPeerIDs, err := loadObjectAnchoredPeerIDs(ctx, r.db, recordID, "metric", artifactIDs)
	if err != nil {
		return nil, err
	}

	// Collect every match-side metric_id needing resolution from kb.metrics.
	idSet := make(map[string]struct{})
	for _, hits := range hybridMatches {
		for _, h := range hits {
			if h.ArtifactID != "" {
				idSet[h.ArtifactID] = struct{}{}
			}
		}
	}
	for _, ids := range objectPeerIDs {
		for _, id := range ids {
			if id != "" {
				idSet[id] = struct{}{}
			}
		}
	}
	resolved, err := r.loadMetricsByMetricID(ctx, idSet)
	if err != nil {
		return nil, err
	}

	var siblings []resolvedMetric
	if len(catKeySet) > 0 {
		cats := make([]string, 0, len(catKeySet))
		for c := range catKeySet {
			cats = append(cats, c)
		}
		if siblings, err = r.loadCategorySiblings(ctx, recordID, cats); err != nil {
			return nil, err
		}
	}

	objectMatches := make(map[int][]resolvedMetric, len(objectPeerIDs))
	for docIdx, ids := range objectPeerIDs {
		for _, id := range ids {
			if rm, ok := resolved[id]; ok {
				objectMatches[docIdx] = append(objectMatches[docIdx], rm)
			}
		}
	}

	return assembleMatches(recordID, docMetrics, hybridMatches, objectMatches, resolved, siblings, r.maxMatches), nil
}

// assembleMatches is the pure (DB-free) match-assembly used by buildMatches. It maps
// each doc-metric index to its deduped, cross-document, capped matches.
func assembleMatches(
	recordID int64,
	docMetrics []docMetric,
	hybridMatches map[int][]docprocessing.OnTheFlySemanticMatch,
	objectMatches map[int][]resolvedMetric,
	resolved map[string]resolvedMetric,
	siblings []resolvedMetric,
	maxMatches int,
) map[int][]matchedMetric {
	matches := make(map[int][]matchedMetric)
	dedup := make(map[int]map[string]struct{}) // docIdx -> set of matched metric_ids
	add := func(docIdx int, m matchedMetric) {
		if m.view.MetricID == "" || m.recordID == recordID {
			return // strictly cross-document
		}
		if dedup[docIdx] == nil {
			dedup[docIdx] = make(map[string]struct{})
		}
		if _, seen := dedup[docIdx][m.view.MetricID]; seen {
			return
		}
		dedup[docIdx][m.view.MetricID] = struct{}{}
		matches[docIdx] = append(matches[docIdx], m)
	}

	// Branches are added in match-source priority order (object_anchor >
	// metric_category > hybrid_search), so a metric reachable from several
	// branches keeps the strongest provenance in its `via`.

	// Branch C: object-anchored metrics, keyed directly by the metric-under-review
	// index. Sharing the measured object is the strongest relevance signal.
	for docIdx, peers := range objectMatches {
		for _, tm := range peers {
			add(docIdx, matchedMetric{view: tm.view, recordID: tm.recordID, filename: tm.filename, title: tm.title, docNo: tm.docNo, via: "object_anchor"})
		}
	}

	// Branch B: metrics sharing a category key (corpus-wide).
	for _, sib := range siblings {
		sibCats := make(map[string]struct{}, len(sib.view.Categories))
		for _, c := range sib.view.Categories {
			sibCats[strings.TrimSpace(c)] = struct{}{}
		}
		for i, dm := range docMetrics {
			shared := false
			for _, c := range dm.view.Categories {
				if _, ok := sibCats[strings.TrimSpace(c)]; ok {
					shared = true
					break
				}
			}
			if shared {
				add(i, matchedMetric{view: sib.view, recordID: sib.recordID, filename: sib.filename, title: sib.title, docNo: sib.docNo, via: "metric_category"})
			}
		}
	}

	// Branch A: semantically-similar metrics from the live hybrid search, keyed by doc
	// metric index. The add() filter drops same-document and duplicate hits.
	for docIdx, hits := range hybridMatches {
		for _, h := range hits {
			tm, ok := resolved[h.ArtifactID]
			if !ok {
				continue
			}
			add(docIdx, matchedMetric{view: tm.view, recordID: tm.recordID, filename: tm.filename, title: tm.title, docNo: tm.docNo, via: "hybrid_search", confidence: h.RRFScore})
		}
	}

	// Sort each list by match-source priority, then confidence, and cap to
	// maxMatches. limitMatchesToLLM later keeps a prefix of this order, so the
	// strongest sources reach the LLM first and match_rank reflects it.
	for idx, list := range matches {
		sort.SliceStable(list, func(a, b int) bool {
			pa, pb := matchViaPriority(list[a].via), matchViaPriority(list[b].via)
			if pa != pb {
				return pa < pb
			}
			return list[a].confidence > list[b].confidence
		})
		if maxMatches > 0 && len(list) > maxMatches {
			list = list[:maxMatches]
		}
		matches[idx] = list
	}
	return matches
}

// matchViaPriority ranks match sources for payload ordering: shared measured
// object first, shared metric category second, live hybrid-search similarity
// last (ADR 2026063002).
func matchViaPriority(via string) int {
	switch via {
	case "object_anchor":
		return 0
	case "metric_category":
		return 1
	case "hybrid_search":
		return 2
	default:
		return 3
	}
}

func (r *metricsReviewer) loadRecordMetrics(ctx context.Context, recordID int64) ([]docMetric, error) {
	const q = `
SELECT id, COALESCE(metric_id, ''), COALESCE(metric_name, ''), COALESCE(metric_subject, ''),
       COALESCE(metric_name_en, ''), COALESCE(metric_subject_en, ''), COALESCE(metric_desc, ''),
       COALESCE(metric_desc_en, ''), COALESCE(metric_context, ''), COALESCE(metric_context_en, ''),
       COALESCE(metric_value, ''), COALESCE(metric_unit, ''), COALESCE(metric_unit_en, ''),
       COALESCE(value_data_type, ''), COALESCE(value_range_type, ''), COALESCE(value_class, ''),
       COALESCE(value_class_en, ''), COALESCE(formula_or_definition, ''), COALESCE(threshold_or_target, ''),
       COALESCE(measurement_frequency, ''), COALESCE(location_type, ''), COALESCE(table_name_or_section, ''),
       COALESCE(metric_categories, ''), COALESCE(source_line_spans, '[]'::jsonb)
FROM kb.metrics
WHERE ref_mention_id IS NULL AND input_record_id = $1
ORDER BY id`
	rows, err := r.db.QueryContext(ctx, q, recordID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []docMetric
	for rows.Next() {
		var (
			dm        docMetric
			catsText  string
			spansJSON []byte
		)
		if err := rows.Scan(&dm.id, &dm.view.MetricID, &dm.view.MetricName, &dm.view.Subject,
			&dm.view.MetricNameEn, &dm.view.SubjectEn, &dm.view.Description, &dm.view.DescriptionEn,
			&dm.view.Context, &dm.view.ContextEn, &dm.view.Value, &dm.view.Unit, &dm.view.UnitEn,
			&dm.view.ValueDataType, &dm.view.ValueRangeType, &dm.view.ValueClass, &dm.view.ValueClassEn,
			&dm.view.FormulaDefinition, &dm.view.ThresholdTarget, &dm.view.Frequency, &dm.view.LocationType,
			&dm.view.TableSection, &catsText, &spansJSON); err != nil {
			return nil, err
		}
		dm.view.Categories = parseJSONStringArray([]byte(catsText))
		dm.spans = parseJSONStringArray(spansJSON)
		dm.view.SourceLineSpans = append([]string(nil), dm.spans...)
		out = append(out, dm)
	}
	return out, rows.Err()
}

// resolvedMetric is a metric loaded for match resolution.
type resolvedMetric struct {
	view     metricView
	recordID int64
	filename string
	title    string
	docNo    string
}

func (r *metricsReviewer) loadMetricsByMetricID(ctx context.Context, idSet map[string]struct{}) (map[string]resolvedMetric, error) {
	out := make(map[string]resolvedMetric)
	if len(idSet) == 0 {
		return out, nil
	}
	ids := make([]string, 0, len(idSet))
	for id := range idSet {
		ids = append(ids, id)
	}
	const q = `
SELECT COALESCE(m.metric_id, ''), m.input_record_id, COALESCE(m.metric_name, ''),
       COALESCE(m.metric_subject, ''), COALESCE(m.metric_name_en, ''), COALESCE(m.metric_subject_en, ''),
       COALESCE(m.metric_desc, ''), COALESCE(m.metric_desc_en, ''), COALESCE(m.metric_context, ''),
       COALESCE(m.metric_context_en, ''), COALESCE(m.metric_value, ''), COALESCE(m.metric_unit, ''),
       COALESCE(m.metric_unit_en, ''), COALESCE(m.value_data_type, ''), COALESCE(m.value_range_type, ''),
       COALESCE(m.value_class, ''), COALESCE(m.value_class_en, ''), COALESCE(m.formula_or_definition, ''),
       COALESCE(m.threshold_or_target, ''), COALESCE(m.measurement_frequency, ''), COALESCE(m.location_type, ''),
       COALESCE(m.table_name_or_section, ''), COALESCE(m.metric_categories, ''), COALESCE(m.source_line_spans, '[]'::jsonb),
       COALESCE(i.staging_filename, ''),
       COALESCE(i.title, ''), COALESCE(i.doc_metadata->>'doc_no', '')
FROM kb.metrics m
LEFT JOIN kb.inputs i ON i.id = m.input_record_id
WHERE m.ref_mention_id IS NULL AND m.metric_id = ANY($1)`
	rows, err := r.db.QueryContext(ctx, q, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var (
			rm        resolvedMetric
			catsText  string
			spansJSON []byte
		)
		if err := rows.Scan(&rm.view.MetricID, &rm.recordID, &rm.view.MetricName, &rm.view.Subject,
			&rm.view.MetricNameEn, &rm.view.SubjectEn, &rm.view.Description, &rm.view.DescriptionEn,
			&rm.view.Context, &rm.view.ContextEn, &rm.view.Value, &rm.view.Unit, &rm.view.UnitEn,
			&rm.view.ValueDataType, &rm.view.ValueRangeType, &rm.view.ValueClass, &rm.view.ValueClassEn,
			&rm.view.FormulaDefinition, &rm.view.ThresholdTarget, &rm.view.Frequency, &rm.view.LocationType,
			&rm.view.TableSection, &catsText, &spansJSON, &rm.filename, &rm.title, &rm.docNo); err != nil {
			return nil, err
		}
		rm.view.Categories = parseJSONStringArray([]byte(catsText))
		rm.view.SourceLineSpans = parseJSONStringArray(spansJSON)
		out[rm.view.MetricID] = rm
	}
	return out, rows.Err()
}

// metricCategorySiblingLimit bounds the corpus-wide category-sibling scan.
const metricCategorySiblingLimit = 500

func (r *metricsReviewer) loadCategorySiblings(ctx context.Context, recordID int64, cats []string) ([]resolvedMetric, error) {
	scope, stores, err := reviewPeerScope(ctx, r.db, recordID, "m.input_record_id", 4)
	if err != nil {
		return nil, err
	}
	q := `
SELECT COALESCE(m.metric_id, ''), m.input_record_id, COALESCE(m.metric_name, ''),
       COALESCE(m.metric_subject, ''), COALESCE(m.metric_name_en, ''), COALESCE(m.metric_subject_en, ''),
       COALESCE(m.metric_desc, ''), COALESCE(m.metric_desc_en, ''), COALESCE(m.metric_context, ''),
       COALESCE(m.metric_context_en, ''), COALESCE(m.metric_value, ''), COALESCE(m.metric_unit, ''),
       COALESCE(m.metric_unit_en, ''), COALESCE(m.value_data_type, ''), COALESCE(m.value_range_type, ''),
       COALESCE(m.value_class, ''), COALESCE(m.value_class_en, ''), COALESCE(m.formula_or_definition, ''),
       COALESCE(m.threshold_or_target, ''), COALESCE(m.measurement_frequency, ''), COALESCE(m.location_type, ''),
       COALESCE(m.table_name_or_section, ''), COALESCE(m.metric_categories, ''), COALESCE(m.source_line_spans, '[]'::jsonb),
       COALESCE(i.staging_filename, ''),
       COALESCE(i.title, ''), COALESCE(i.doc_metadata->>'doc_no', '')
FROM kb.metrics m
LEFT JOIN kb.inputs i ON i.id = m.input_record_id
WHERE m.ref_mention_id IS NULL AND m.input_record_id <> $1
  AND COALESCE(NULLIF(m.metric_categories, '')::jsonb, '[]'::jsonb) ?| $2
` + scope + `
ORDER BY m.id
LIMIT $3`
	rows, err := r.db.QueryContext(ctx, q, recordID, pq.Array(cats), metricCategorySiblingLimit, pq.Array(stores))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []resolvedMetric
	for rows.Next() {
		var (
			rm        resolvedMetric
			catsText  string
			spansJSON []byte
		)
		if err := rows.Scan(&rm.view.MetricID, &rm.recordID, &rm.view.MetricName, &rm.view.Subject,
			&rm.view.MetricNameEn, &rm.view.SubjectEn, &rm.view.Description, &rm.view.DescriptionEn,
			&rm.view.Context, &rm.view.ContextEn, &rm.view.Value, &rm.view.Unit, &rm.view.UnitEn,
			&rm.view.ValueDataType, &rm.view.ValueRangeType, &rm.view.ValueClass, &rm.view.ValueClassEn,
			&rm.view.FormulaDefinition, &rm.view.ThresholdTarget, &rm.view.Frequency, &rm.view.LocationType,
			&rm.view.TableSection, &catsText, &spansJSON, &rm.filename, &rm.title, &rm.docNo); err != nil {
			return nil, err
		}
		rm.view.Categories = parseJSONStringArray([]byte(catsText))
		rm.view.SourceLineSpans = parseJSONStringArray(spansJSON)
		out = append(out, rm)
	}
	return out, rows.Err()
}

// artifactSourceContextRadius is the prompt payload context requested for each
// matched artifact: 10 lines before source_line_spans[0], the artifact's actual
// span lines, and 10 lines after source_line_spans[0].
const artifactSourceContextRadius = 10

func (r *metricsReviewer) hydrateMatchedMetricContexts(ctx context.Context, matches map[int][]matchedMetric) error {
	if len(matches) == 0 {
		return nil
	}
	tableRows, err := r.loadMatchedMetricTableRows(ctx, matches)
	if err != nil {
		return err
	}
	linesByRecord := make(map[int64][]Line)
	for idx, list := range matches {
		for i := range list {
			spans := list[i].view.SourceLineSpans
			if len(spans) == 0 || list[i].recordID <= 0 {
				continue
			}
			lines, ok := linesByRecord[list[i].recordID]
			if !ok {
				var err error
				lines, err = loadRecordLines(ctx, list[i].recordID)
				if err != nil {
					r.logger.Error("metrics review: matched source unavailable", "source_record_id", list[i].recordID, "artifact_id", list[i].view.MetricID, "error", err)
					return fmt.Errorf("load matched source record %d: %w", list[i].recordID, err)
				}
				linesByRecord[list[i].recordID] = lines
			}
			list[i].context = artifactSourceContextLinesWithRows(lines, spans, tableRows[list[i].view.MetricID])
		}
		matches[idx] = list
	}
	return nil
}

// loadMatchedMetricTableRows fetches kb.metrics.source_table_rows for the matched
// metrics in one query. Query and row errors abort the reviewer.
func (r *metricsReviewer) loadMatchedMetricTableRows(ctx context.Context, matches map[int][]matchedMetric) (map[string][]docprocessing.TableRowRef, error) {
	out := map[string][]docprocessing.TableRowRef{}
	if r.db == nil {
		return out, nil
	}
	var ids []string
	for _, list := range matches {
		for _, m := range list {
			if m.view.MetricID != "" {
				ids = append(ids, m.view.MetricID)
			}
		}
	}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT metric_id, source_table_rows::text
FROM kb.metrics
WHERE ref_mention_id IS NULL AND metric_id = ANY($1) AND source_table_rows IS NOT NULL`, pq.Array(ids))
	if err != nil {
		if r.logger != nil {
			r.logger.Warn("metrics review: table row refs unavailable", "error", err)
		}
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id, raw string
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		if refs := docprocessing.ParseTableRowRefs(raw); len(refs) > 0 {
			out[id] = refs
		}
	}
	return out, rows.Err()
}

func artifactSourceContextLines(lines []Line, spans []string) []map[string]any {
	return artifactSourceContextLinesWithRows(lines, spans, nil)
}

// artifactSourceContextLinesWithRows is artifactSourceContextLines with table lines
// rendered for the LLM: when refs cite rows of a table line, that line becomes the
// header + cited rows + ±1 neighbor rows (openspec change table-row-context);
// otherwise the whole table is shown as numbered rows instead of raw HTML.
func artifactSourceContextLinesWithRows(lines []Line, spans []string, refs []docprocessing.TableRowRef) []map[string]any {
	if len(lines) == 0 || len(spans) == 0 {
		return nil
	}
	anchorStart := 0
	for _, s := range spans {
		start, _ := parseArtifactSpan(s)
		if start > 0 {
			anchorStart = start
			break
		}
	}
	if anchorStart == 0 {
		return nil
	}
	include := make(map[int]bool)
	for n := anchorStart - artifactSourceContextRadius; n <= anchorStart+artifactSourceContextRadius; n++ {
		if n > 0 {
			include[n] = true
		}
	}
	for _, s := range spans {
		start, end := parseArtifactSpan(s)
		if start == 0 {
			continue
		}
		for n := start; n <= end; n++ {
			include[n] = true
		}
	}
	out := make([]map[string]any, 0, len(include))
	for _, ln := range lines {
		if include[ln.LineNo] {
			content := ln.Content
			if ln.LineType == "table" {
				if w, ok := docprocessing.BuildTableContextWindow(ln.LineNo, ln.Content, "", refs, docprocessing.TableContextRadius); ok {
					content = w.RenderNumbered()
				} else {
					content = docprocessing.LLMLineContent(ln.LineType, ln.LineNo, ln.Content)
				}
			}
			out = append(out, map[string]any{
				"line_number": ln.LineNo,
				"content":     content,
			})
		}
	}
	return out
}

// parseJSONStringArray parses a JSON array of strings; returns nil for empty/invalid.
func parseJSONStringArray(raw []byte) []string {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "[]" || s == "null" {
		return nil
	}
	var arr []string
	if err := json.Unmarshal([]byte(s), &arr); err != nil {
		return nil
	}
	out := arr[:0]
	for _, v := range arr {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

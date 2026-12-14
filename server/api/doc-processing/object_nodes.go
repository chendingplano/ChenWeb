package docprocessing

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/lib/pq"
)

// objectMethodNameTypeReview marks a name match whose types differ while at
// least one of them is not approved. It is linked, but routed to review.
const objectMethodNameTypeReview = "name_type_review"

type ObjectNodeSQLStore struct {
	DB *sql.DB
}

func (s ObjectNodeSQLStore) FindCandidates(ctx context.Context, obj ArtifactObject, opts ObjectReconcileOptions) ([]ObjectNodeCandidate, error) {
	if s.DB == nil {
		return nil, fmt.Errorf("db is nil")
	}
	names := uniqueStrings(obj.NormalizedNames)
	if len(names) == 0 {
		return nil, nil
	}
	maxCandidates := opts.MaxCandidates
	if maxCandidates <= 0 {
		maxCandidates = 10
	}
	rows, err := s.DB.QueryContext(ctx, `
SELECT id,
       object_id,
       COALESCE(canonical_object_id, ''),
       COALESCE(canonical_name, ''),
       COALESCE(canonical_name_en, ''),
       COALESCE(canonical_name_zh, ''),
       COALESCE(primary_language, ''),
       COALESCE(object_type, ''),
       COALESCE(aliases, '[]'::jsonb),
       COALESCE(acronyms, '[]'::jsonb),
       COALESCE(normalized_names, '[]'::jsonb),
       COALESCE(description, ''),
       COALESCE(search_document, ''),
       COALESCE(reconcile_status, ''),
       COALESCE(ext_info, '{}'::jsonb)
FROM kb.object_nodes
WHERE reconcile_status NOT IN ('rejected', 'merged')
  AND (normalized_names ?| $1 OR canonical_name = $2 OR canonical_name_en = $2 OR canonical_name_zh = $2)
ORDER BY CASE WHEN object_type = $3 AND EXISTS (
    SELECT 1 FROM kb.object_types WHERE name = $3 AND status = 'approved'
) THEN 0 ELSE 1 END, id
LIMIT $4`, pq.Array(names), obj.ObjectName, obj.ObjectType, maxCandidates)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	nodes, err := scanObjectNodes(rows)
	if err != nil {
		return nil, err
	}
	// Release the result before querying the registry, including on pools with
	// a single connection. Approval changes take effect without a worker restart.
	if err := rows.Close(); err != nil {
		return nil, err
	}
	types := []string{normalizeObjectToken(obj.ObjectType)}
	for _, node := range nodes {
		types = append(types, normalizeObjectToken(node.ObjectType))
	}
	approved, err := (ObjectTypeSQLStore{DB: s.DB}).approvedNames(ctx, types)
	if err != nil {
		return nil, fmt.Errorf("load approved object types: %w", err)
	}

	out := make([]ObjectNodeCandidate, 0, len(nodes))
	for _, node := range nodes {
		score := 0.85
		method := "lexical_name"
		if objectNameBundlesOverlap(obj.NormalizedNames, node.NormalizedNames) {
			if approvedObjectTypesCompatible(obj.ObjectType, node.ObjectType, approved) {
				score = 1
				method = "exact_name"
			} else if typesNeedReview(obj.ObjectType, node.ObjectType, approved) {
				method = objectMethodNameTypeReview
			}
		}
		out = append(out, ObjectNodeCandidate{Node: node, Score: score, Method: method})
	}
	return out, nil
}

// FindByCanonicalName returns every kb.object_nodes row whose canonical_name
// exactly matches name. Used by the "Create New" action on the Resolve
// Ambiguous Objects admin page to avoid creating a duplicate node for a name
// that already exists.
func (s ObjectNodeSQLStore) FindByCanonicalName(ctx context.Context, name string) ([]ObjectNode, error) {
	if s.DB == nil {
		return nil, fmt.Errorf("db is nil")
	}
	rows, err := s.DB.QueryContext(ctx, `
SELECT id,
       object_id,
       COALESCE(canonical_object_id, ''),
       COALESCE(canonical_name, ''),
       COALESCE(canonical_name_en, ''),
       COALESCE(canonical_name_zh, ''),
       COALESCE(primary_language, ''),
       COALESCE(object_type, ''),
       COALESCE(aliases, '[]'::jsonb),
       COALESCE(acronyms, '[]'::jsonb),
       COALESCE(normalized_names, '[]'::jsonb),
       COALESCE(description, ''),
       COALESCE(search_document, ''),
       COALESCE(reconcile_status, ''),
       COALESCE(ext_info, '{}'::jsonb)
FROM kb.object_nodes
WHERE canonical_name = $1
ORDER BY object_id`, name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	return scanObjectNodes(rows)
}

// scanObjectNodes scans the shared column set used by FindCandidates and
// FindByCanonicalName into ObjectNode rows.
func scanObjectNodes(rows *sql.Rows) ([]ObjectNode, error) {
	var out []ObjectNode
	for rows.Next() {
		var (
			node                    ObjectNode
			aliasesRaw, acronymsRaw []byte
			namesRaw, extRaw        []byte
		)
		if err := rows.Scan(
			&node.ID,
			&node.ObjectID,
			&node.CanonicalObjectID,
			&node.CanonicalName,
			&node.CanonicalNameEn,
			&node.CanonicalNameZh,
			&node.PrimaryLanguage,
			&node.ObjectType,
			&aliasesRaw,
			&acronymsRaw,
			&namesRaw,
			&node.Description,
			&node.SearchDocument,
			&node.ReconcileStatus,
			&extRaw,
		); err != nil {
			return nil, err
		}
		node.Aliases = jsonStringArray(aliasesRaw)
		node.Acronyms = jsonStringArray(acronymsRaw)
		node.NormalizedNames = jsonStringArray(namesRaw)
		_ = json.Unmarshal(extRaw, &node.ExtInfo)
		out = append(out, node)
	}
	return out, rows.Err()
}

func (s ObjectNodeSQLStore) CreateNode(ctx context.Context, obj ArtifactObject) (ObjectNode, error) {
	if s.DB == nil {
		return ObjectNode{}, fmt.Errorf("db is nil")
	}
	node, err := createObjectNode(ctx, s.DB, obj)
	if err == nil {
		EmbedObjectNode(ctx, s.DB, node.ObjectID)
	}
	return node, err
}

// CreateNodeInTx lets a caller create an object and its first link atomically.
// It does not embed the object (the transaction is still open): the caller calls
// EmbedObjectNode after commit.
func (s ObjectNodeSQLStore) CreateNodeInTx(ctx context.Context, tx *sql.Tx, obj ArtifactObject) (ObjectNode, error) {
	return createObjectNode(ctx, tx, obj)
}

func createObjectNode(ctx context.Context, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, obj ArtifactObject) (ObjectNode, error) {
	sourceRecordID := obj.SourceRecordID
	if sourceRecordID <= 0 {
		sourceRecordID = obj.InputRecordID
	}
	node := ObjectNode{
		ObjectID:        buildObjectID(obj.InputRecordID, firstNonEmptyTrimmed(obj.ObjectName, obj.ObjectNameEn, obj.ObjectNameZh), 1),
		CanonicalName:   firstNonEmptyTrimmed(obj.ObjectName, obj.ObjectNameEn, obj.ObjectNameZh),
		CanonicalNameEn: obj.ObjectNameEn,
		CanonicalNameZh: obj.ObjectNameZh,
		PrimaryLanguage: obj.Language,
		ObjectType:      firstNonEmptyTrimmed(obj.ObjectType, "other"),
		Aliases:         obj.Aliases,
		Acronyms:        obj.Acronyms,
		NormalizedNames: obj.NormalizedNames,
		Description:     obj.Description,
		SearchDocument:  buildObjectNodeSearchDocument(obj),
		ReconcileStatus: "active",
		ExtInfo: map[string]any{
			"source": "object_reconciliation", "object_type_raw": firstNonEmptyTrimmed(asString(obj.ExtInfo["object_type_raw"]), obj.ObjectType),
			"source_record_id": sourceRecordID, "source_run_id": llmRunIDFromContext(ctx),
			"source_processor": obj.ArtifactType, "source_line_spans": orEmptySlice(obj.SourceLineSpans),
		},
		CanonicalObjectID: "",
	}
	aliases, _ := json.Marshal(orEmptySlice(node.Aliases))
	acronyms, _ := json.Marshal(orEmptySlice(node.Acronyms))
	names, _ := json.Marshal(orEmptySlice(node.NormalizedNames))
	ext, _ := json.Marshal(node.ExtInfo)
	err := db.QueryRowContext(ctx, `
INSERT INTO kb.object_nodes (
	object_id, canonical_name, canonical_name_en, canonical_name_zh,
	primary_language, object_type, aliases, acronyms, normalized_names,
	description, search_document, reconcile_status, ext_info
) VALUES (
	$1,$2,$3,$4,$5,$6,$7::jsonb,$8::jsonb,$9::jsonb,$10,$11,$12,$13::jsonb
)
ON CONFLICT (object_id) DO UPDATE SET
	normalized_names = (
		COALESCE(
			(
				SELECT jsonb_agg(DISTINCT value)
				FROM jsonb_array_elements_text(kb.object_nodes.normalized_names || EXCLUDED.normalized_names) AS t(value)
			),
			'[]'::jsonb
		)
	),
	aliases = (
		COALESCE(
			(
				SELECT jsonb_agg(DISTINCT value)
				FROM jsonb_array_elements_text(kb.object_nodes.aliases || EXCLUDED.aliases) AS t(value)
			),
			'[]'::jsonb
		)
	),
	acronyms = (
		COALESCE(
			(
				SELECT jsonb_agg(DISTINCT value)
				FROM jsonb_array_elements_text(kb.object_nodes.acronyms || EXCLUDED.acronyms) AS t(value)
			),
			'[]'::jsonb
		)
	),
	search_document = EXCLUDED.search_document
RETURNING object_id`,
		node.ObjectID,
		node.CanonicalName,
		nullEmpty(node.CanonicalNameEn),
		nullEmpty(node.CanonicalNameZh),
		nullEmpty(node.PrimaryLanguage),
		node.ObjectType,
		string(aliases),
		string(acronyms),
		string(names),
		nullEmpty(node.Description),
		node.SearchDocument,
		node.ReconcileStatus,
		string(ext),
	).Scan(&node.ObjectID)
	if err != nil {
		return ObjectNode{}, err
	}
	return node, nil
}

type AmbiguousObjectLLMResolver interface {
	ResolveAmbiguousObject(ctx context.Context, obj ArtifactObject, candidates []ObjectNodeCandidate) (AmbiguousObjectLLMDecision, error)
}

func reconcileArtifactObjects(ctx context.Context, objects []ArtifactObject, reconciler ObjectReconciler, logger ApiTypes.JimoLogger) ([]ArtifactObject, error) {
	return reconcileArtifactObjectsWithLLM(ctx, objects, reconciler, logger, nil, defaultResolveAmbiguousMinConf, objectReconcileLogSink{})
}

// resolveAmbiguousObjectConcurrency bounds the number of parallel LLM
// adjudication calls made during object reconciliation.
func resolveAmbiguousObjectConcurrency() int {
	// return envInt("RESOLVE_AMBIGUOUS_OBJECT_CONCURRENCY", 5, 1)
	return envInt("MAX_DOC_PROCESSOR_TASKS", 5, 1)
}

// reconcileObjectItem carries per-object reconcile state across the three phases.
type reconcileObjectItem struct {
	obj        ArtifactObject
	result     ObjectReconcileResult
	candidates []ObjectNodeCandidate // sorted by score, highest first
	ambiguous  bool                  // needs LLM adjudication (ambiguous AND a resolver is configured)
	llmOutcome string                // for a tie the LLM did not resolve: unresolved or failed
}

// ambiguousResolveResult is one ambiguous object's LLM adjudication outcome.
type ambiguousResolveResult struct {
	decision AmbiguousObjectLLMDecision
	err      error
	ms       int64
}

// objectReconcileProviderRetryDelays are the waits before asking the model again when its
// provider was temporarily unavailable while choosing among tied entries (ChenWeb#148).
var objectReconcileProviderRetryDelays = []time.Duration{20 * time.Second, 60 * time.Second}

// reconcileArtifactObjectsWithLLM reconciles artifact objects against
// kb.object_nodes in four phases:
//
//  1. Sequential reconcile — ReconcileOne creates nodes on the no-match path, so
//     it must stay ordered (parallel runs would race same-named objects into
//     duplicate nodes).
//  2. Parallel LLM adjudication — ResolveAmbiguousObject is a pure, network-bound
//     call with no DB writes; this is the latency-dominant step, so it runs with
//     bounded concurrency.
//  3. Sequential apply + logging — decision application performs DB merges/updates
//     (kept ordered) and records every LLM outcome
//     (resolved, unresolved, failed) to kb.doc_proc_logs via logSink.
//  4. Refresh unresolved candidates after those writes, then emit final warnings.
func reconcileArtifactObjectsWithLLM(ctx context.Context, objects []ArtifactObject, reconciler ObjectReconciler, logger ApiTypes.JimoLogger, llmResolver AmbiguousObjectLLMResolver, minConfidence float64, logSink objectReconcileLogSink) (_ []ArtifactObject, stepErr error) {
	stepStart := time.Now()
	defer func() {
		recordProcessorStep(ctx, "6_reconcile_objects", stepStart, stepErr, map[string]int{"num_objects": len(objects)})
	}()
	out := make([]ArtifactObject, len(objects))
	items := make([]reconcileObjectItem, len(objects))

	// Phase 1 (sequential): reconcile every object and collect the ambiguous ones.
	var ambiguousIdx []int
	for i, obj := range objects {
		result, err := reconciler.ReconcileOne(ctx, obj)
		if err != nil {
			return nil, err
		}
		it := reconcileObjectItem{obj: obj, result: result}
		if result.Status == ObjectReconcileAmbiguous {
			candidates, candErr := fetchSortedCandidates(ctx, reconciler, obj)
			if candErr != nil {
				return nil, candErr
			}
			it.candidates = candidates
			if llmResolver != nil {
				it.ambiguous = true
				ambiguousIdx = append(ambiguousIdx, i)
			}
		}
		items[i] = it
	}

	// Phase 2 (parallel): adjudicate the ambiguous objects via the LLM.
	resolved := make([]ambiguousResolveResult, len(ambiguousIdx))
	if len(ambiguousIdx) > 0 {
		concurrency := resolveAmbiguousObjectConcurrency()
		if logger != nil {
			logger.Info("object reconciliation: resolving ambiguous objects",
				"count", len(ambiguousIdx), "concurrency", concurrency)
		}
		res, err := runConcurrent(ctx, concurrency, len(ambiguousIdx),
			func(ctx context.Context, k int) (ambiguousResolveResult, error) {
				it := items[ambiguousIdx[k]]
				start := time.Now()
				decision, attempts, resolveErr := retryLLMTransient(ctx, objectReconcileProviderRetryDelays, func(attemptCtx context.Context) (AmbiguousObjectLLMDecision, error) {
					return llmResolver.ResolveAmbiguousObject(attemptCtx, it.obj, it.candidates)
				})
				if resolveErr != nil && attempts > 1 {
					resolveErr = fmt.Errorf("the model provider was still unavailable after %d attempts (ChenWeb#148) (MID-20261214-73): %w", attempts, resolveErr)
				}
				ms := time.Since(start).Milliseconds()
				if logger != nil {
					if resolveErr != nil {
						logger.Warn("object reconciliation: LLM call failed",
							"artifact_id", it.obj.ArtifactID, "ms_used", ms, "err", resolveErr)
					} else {
						logger.Info("object reconciliation: LLM call done",
							"artifact_id", it.obj.ArtifactID, "ms_used", ms,
							"confidence", decision.ResolutionConfidence)
					}
				}
				return ambiguousResolveResult{decision: decision, err: resolveErr, ms: ms}, nil
			})
		if err != nil {
			return nil, err
		}
		resolved = res
	}
	resolvedByIdx := make(map[int]ambiguousResolveResult, len(ambiguousIdx))
	for k, idx := range ambiguousIdx {
		resolvedByIdx[idx] = resolved[k]
	}

	// Phase 3 (sequential): apply decisions and log every LLM outcome.
	nodesChanged := false
	for i := range items {
		it := items[i]
		obj := it.obj

		if it.ambiguous {
			rr := resolvedByIdx[i]
			items[i].llmOutcome = tieLLMUnresolved
			if rr.err != nil {
				items[i].llmOutcome = tieLLMFailed
				if logger != nil {
					logger.Warn("LLM ambiguous object resolution failed (ChenWeb#18)",
						"artifact_id", obj.ArtifactID,
						"err", rr.err,
						"llm_response", structuredOutputRawResponse(rr.err),
					)
				}
				logSink.logReconcileOutcome(ctx, logger, objectReconcileOutcome{
					Status: reconcileOutcomeLLMFailed, Object: obj, Candidates: it.candidates,
					CandidateDisplay: objectReconcileCandidateDisplay(it.candidates),
					Err:              rr.err, MSUsed: rr.ms,
				})
			} else {
				var applyStore AmbiguousObjectLLMApplyStore
				if s, ok := reconciler.Store.(AmbiguousObjectLLMApplyStore); ok {
					applyStore = s
				}
				resolvedObj, applied, applyErr := ApplyAmbiguousObjectLLMDecision(ctx, obj, it.candidates, rr.decision, applyStore, minConfidence)
				if applyErr != nil {
					items[i].llmOutcome = tieLLMFailed
					if logger != nil {
						logger.Warn("apply LLM ambiguous object resolution failed (ChenWeb#18)", "artifact_id", obj.ArtifactID, "err", applyErr)
					}
					logSink.logReconcileOutcome(ctx, logger, objectReconcileOutcome{
						Status: reconcileOutcomeApplyFailed, Object: obj, Candidates: it.candidates,
						CandidateDisplay: objectReconcileCandidateDisplay(it.candidates),
						Decision:         rr.decision, Err: applyErr, MSUsed: rr.ms,
					})
				} else if applied {
					if applyStore != nil && (len(rr.decision.NodeUpdates) > 0 || len(rr.decision.Merges) > 0) {
						nodesChanged = true
					}
					logSink.logReconcileOutcome(ctx, logger, objectReconcileOutcome{
						Status: reconcileOutcomeResolved, Object: resolvedObj, Candidates: it.candidates,
						CandidateDisplay: objectReconcileCandidateDisplay(it.candidates),
						Decision:         rr.decision, ResolvedID: resolvedObj.ObjectID, MSUsed: rr.ms,
					})
					out[i] = resolvedObj
					continue
				} else {
					// LLM answered but confidence below threshold → left ambiguous.
					logSink.logReconcileOutcome(ctx, logger, objectReconcileOutcome{
						Status: reconcileOutcomeUnresolved, Object: obj, Candidates: it.candidates,
						CandidateDisplay: objectReconcileCandidateDisplay(it.candidates),
						Decision:         rr.decision, MSUsed: rr.ms,
					})
				}
			}
		}
	}

	// A later decision can merge an earlier object's tied candidates. The DB
	// merge cannot repoint these objects yet: the caller persists this snapshot
	// only after we return. Recheck against the final node state before saving.
	for i, it := range items {
		if out[i].ReconcileStatus != "" {
			continue // already resolved by the LLM
		}
		obj := it.obj
		if nodesChanged && it.result.Status == ObjectReconcileAmbiguous {
			candidates, err := fetchSortedCandidates(ctx, reconciler, obj)
			if err != nil {
				return nil, err
			}
			it.candidates = candidates
			if len(candidates) > 0 && candidates[0].Score >= 0.95 && (len(candidates) == 1 || candidates[0].Score > candidates[1].Score) {
				best := candidates[0]
				it.result = ObjectReconcileResult{ObjectID: best.Node.ObjectID, Status: ObjectReconcileMatched, Confidence: best.Score, Method: best.Method}
				logSink.logReconcileOutcome(ctx, logger, objectReconcileOutcome{
					Status: reconcileOutcomeResolved, Object: obj, Candidates: candidates,
					CandidateDisplay: objectReconcileCandidateDisplay(candidates), ResolvedID: best.Node.ObjectID,
					Decision: AmbiguousObjectLLMDecision{ResolutionConfidence: best.Score},
				})
			}
		}

		if it.result.Status == ObjectReconcileAmbiguous {
			llmOutcome := it.llmOutcome
			if !it.ambiguous {
				llmOutcome = tieLLMNotConfigured
				logSink.logReconcileOutcome(ctx, logger, objectReconcileOutcome{
					Status: reconcileOutcomeUnresolved, Object: obj, Candidates: it.candidates,
					CandidateDisplay: objectReconcileCandidateDisplay(it.candidates),
				})
			}
			// Link every tie (openspec attention-items-ambiguous-objects): the
			// tie-break pick, plus an attention item for a person to review.
			switch tied := topTiedCandidates(it.candidates); len(tied) {
			case 0:
				// LLM merges removed every candidate, so no tie is left.
				node, err := reconciler.Store.CreateNode(ctx, obj)
				if err != nil {
					return nil, err
				}
				it.result = ObjectReconcileResult{ObjectID: node.ObjectID, Status: ObjectReconcileNew, Confidence: 1, Method: "new_node"}
			case 1:
				if tied[0].Method == objectMethodNameTypeReview {
					// Cross-type name match: link, and record it for review.
					it.result = breakObjectTie(ctx, reconciler, logger, obj, tied, llmOutcome)
					break
				}
				// LLM merges collapsed the tie into one node.
				it.result = ObjectReconcileResult{ObjectID: tied[0].Node.ObjectID, Status: ObjectReconcileMatched, Confidence: tied[0].Score, Method: tied[0].Method}
			default:
				it.result = breakObjectTie(ctx, reconciler, logger, obj, tied, llmOutcome)
			}
		}
		obj.ObjectID = it.result.ObjectID
		obj.ReconcileStatus = it.result.Status
		obj.ReconcileConfidence = it.result.Confidence
		if obj.ExtInfo == nil {
			obj.ExtInfo = map[string]any{}
		}
		obj.ExtInfo["reconcile_method"] = it.result.Method
		out[i] = obj
	}
	return out, nil
}

func objectReconcileCandidateDisplay(candidates []ObjectNodeCandidate) []string {
	names := make([]string, 0, len(candidates))
	for _, c := range candidates {
		names = append(names, c.Node.ObjectID+":"+c.Node.CanonicalName)
	}
	return names
}

func buildObjectNodeSearchDocument(obj ArtifactObject) string {
	return joinUniqueSearchParts(
		obj.ObjectName,
		obj.ObjectNameEn,
		obj.ObjectNameZh,
		searchDocumentArrayText(obj.Aliases),
		searchDocumentArrayText(obj.Acronyms),
		obj.ObjectType,
		obj.ObjectRole,
		obj.Description,
		obj.EvidenceQuote,
	)
}

func jsonStringArray(raw []byte) []string {
	var out []string
	_ = json.Unmarshal(raw, &out)
	return uniqueStrings(out)
}

func ObjectReconcileOptionsFromEnv() ObjectReconcileOptions {
	return ObjectReconcileOptions{
		EmbeddingEnabled: strings.EqualFold(strings.TrimSpace(envString("OBJECT_RECONCILE_EMBEDDING_ENABLED", "false")), "true"),
		MaxCandidates:    envInt("OBJECT_RECONCILE_MAX_CANDIDATES", 10, 1),
	}
}

func envString(name, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		return v
	}
	return fallback
}

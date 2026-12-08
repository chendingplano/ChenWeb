package docprocessing

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/chendingplano/shared/go/api/ApiTypes"
)

// Run scopes decide which processors run on each record of a manual launch.
//
//   - failed: the requested processors whose latest status is failed.
//   - unfinished: the requested processors that have not succeeded and have not
//     failed (pending, in progress, or never run).
//   - unfinished_failed: both of the above.
//   - force: the requested processors run whether or not they succeeded. Their
//     existing rows for the record are cleared before they run.
//
// The scope is set by run_scope in the start event. failed-proc-only=true is
// the older spelling of the failed scope.
const (
	RunScopeFailed           = "failed"
	RunScopeUnfinished       = "unfinished"
	RunScopeUnfinishedFailed = "unfinished_failed"
	RunScopeForce            = "force"
)

// failedProcStatuses are the processor statuses treated as failed. They match
// the dashboard, which also counts "stopped" as failed.
var failedProcStatuses = map[string]bool{"failed": true, "fail": true, "error": true, "stopped": true}

// runScopeFromRaw reads the run scope from a decoded event payload. It returns
// "" when the payload asks for no scope.
func runScopeFromRaw(raw map[string]any) (string, error) {
	if v, ok := raw["run_scope"]; ok && v != nil {
		scope := strings.ToLower(strings.TrimSpace(asString(v)))
		switch scope {
		case "", RunScopeFailed, RunScopeUnfinished, RunScopeUnfinishedFailed, RunScopeForce:
			return scope, nil
		}
		return "", fmt.Errorf("invalid run_scope %q (MID-20261128-01)", scope)
	}
	if v, ok := firstPresent(raw, "failed-proc-only", "failed_proc_only"); ok {
		b, err := asBool(v, false)
		if err != nil {
			return "", fmt.Errorf("invalid failed-proc-only: %w", err)
		}
		if b {
			return RunScopeFailed, nil
		}
	}
	return "", nil
}

// explicitRunScope returns the run scope a payload asks for, or "" when it
// asks for none. It does not apply the processor-list defaults that
// ParseStartDocProcessingEvent applies.
func explicitRunScope(payload []byte) (string, error) {
	raw, err := decodeEventPayload(payload)
	if err != nil {
		return "", err
	}
	return runScopeFromRaw(raw)
}

// scopedRunProcessorNames returns the processors to run on one record for a
// failed, unfinished or unfinished_failed scope. With no processors requested,
// the failed scope falls back to every failed processor on the record, and the
// other scopes use every configured processor.
func scopedRunProcessorNames(requested, configured []string, statusRaw, scope string) []string {
	if len(requested) == 0 {
		if scope == RunScopeFailed {
			return failedDocProcessorNames(statusRaw)
		}
		requested = configured
	}
	latest := map[string]string{}
	for _, entry := range decodeDocMetaStatus(statusRaw) {
		op := canonicalOperationName(asString(entry["operation"]))
		if op == "" {
			continue
		}
		latest[op] = statusValue(entry)
	}
	out := make([]string, 0, len(requested))
	seen := map[string]bool{}
	for _, name := range requested {
		key := canonicalOperationName(name)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		status, hasStatus := latest[key]
		failed := failedProcStatuses[status]
		unfinished := !hasStatus || (status != "success" && !failed)
		keep := false
		switch scope {
		case RunScopeFailed:
			keep = failed
		case RunScopeUnfinished:
			keep = unfinished
		case RunScopeUnfinishedFailed:
			keep = failed || unfinished
		}
		if keep {
			out = append(out, key)
		}
	}
	return out
}

// configuredProcessorNames lists the processors this service can run.
func (s *ControlService) configuredProcessorNames() []string {
	names := make([]string, 0, len(s.Processors))
	for _, p := range s.Processors {
		if p != nil {
			names = append(names, p.Name())
		}
	}
	return names
}

// forceClearers removes one processor's existing rows for a record. Forced runs
// call the clearer before the processor runs. A processor without an entry has
// no clear rule, so a forced run leaves it out.
var forceClearers = map[string]func(ctx context.Context, db *sql.DB, recordID int64) error{
	"extract_metrics": func(ctx context.Context, db *sql.DB, recordID int64) error {
		_, err := MetricsSQLStore{DB: db}.DeleteMetricsByInputRecordID(ctx, recordID)
		return err
	},
	"extract_metrics_simple": func(ctx context.Context, db *sql.DB, recordID int64) error {
		_, err := MetricsSQLStore{DB: db}.DeleteMetricsByInputRecordID(ctx, recordID)
		return err
	},
	"extract_products": func(ctx context.Context, db *sql.DB, recordID int64) error {
		_, err := ProductsSQLStore{DB: db}.DeleteProductsByInputRecordID(ctx, recordID)
		return err
	},
	"extract_provisions": func(ctx context.Context, db *sql.DB, recordID int64) error {
		_, err := ProvisionsSQLStore{DB: db}.DeleteProvisionsByInputRecordID(ctx, recordID)
		return err
	},
	"generate_scene_blocks": func(ctx context.Context, db *sql.DB, recordID int64) error {
		_, err := SceneObjectsSQLStore{DB: db}.DeleteSceneObjectsByInputRecordID(ctx, recordID)
		return err
	},
	"extract_inventory_items": func(ctx context.Context, db *sql.DB, recordID int64) error {
		store := InventoryItemsSQLStore{DB: db}
		if _, err := store.DeleteInventoryItemDuplicatesByInputRecordID(ctx, recordID); err != nil {
			return err
		}
		_, err := store.DeleteInventoryItemsByInputRecordID(ctx, recordID)
		return err
	},
	"extract_entity": func(ctx context.Context, db *sql.DB, recordID int64) error {
		_, err := EntityRelationSQLStore{DB: db}.DeleteEntitiesByInputRecordID(ctx, recordID)
		return err
	},
	"extract_relation": func(ctx context.Context, db *sql.DB, recordID int64) error {
		_, err := EntityRelationSQLStore{DB: db}.DeleteRelationsByInputRecordID(ctx, recordID)
		return err
	},
	"extract_structured_knowledge": func(ctx context.Context, db *sql.DB, recordID int64) error {
		_, err := StructuredKnowledgeSQLStore{DB: db}.DeleteStructuredKnowledgesByInputRecordID(ctx, recordID)
		return err
	},
	"extract_semantic_projections": func(ctx context.Context, db *sql.DB, recordID int64) error {
		_, err := SemanticProjectionsSQLStore{DB: db}.DeleteSemanticProjectionsByInputRecordID(ctx, recordID)
		return err
	},
	// Document metadata lives in one JSON column on the input record. The rerun
	// rewrites it, so the clear sets it back to NULL.
	"extract_doc_metadata": func(ctx context.Context, db *sql.DB, recordID int64) error {
		_, err := db.ExecContext(ctx, `UPDATE kb.inputs SET doc_metadata = NULL WHERE id = $1`, recordID)
		return err
	},
	// Classification and the two facet tiers share the record's facet rows, so
	// a forced run of any of them clears all of the record's facets.
	"classify_document":  clearDocFacets,
	"facet_tier1":        clearDocFacets,
	"facet_tier2":        clearDocFacets,
	"generate_summaries": deleteByInputRecord("kb.summaries"),
	"generate_topics":    deleteByInputRecord("kb.topics"),
	"extract_summaries":  deleteByInputRecord("kb.ex_summaries"),
	"extract_references": deleteByInputRecord("kb.ref_mentions"),
	"analyze_images":     deleteByInputRecord("kb.doc_images"),

	// Ontology rows are shared across documents and are never deleted by a
	// forced run. These processors rerun as they are: their writers dedupe on
	// fingerprint, so a rerun adds nothing twice.
	"extract_metric_definitions": keepSharedOutputs,
	"extract_test_methods":       keepSharedOutputs,
	"extract_product_structure":  keepSharedOutputs,
	"project_semantics":          keepSharedOutputs,
	// This record's assertion evidence is soft-deleted, so it can be written
	// again. The assertions themselves are shared and stay.
	"normalize_assertions": func(ctx context.Context, db *sql.DB, recordID int64) error {
		_, err := db.ExecContext(ctx,
			`UPDATE kb.assertion_evidence SET deleted = TRUE, deleted_reason = 'forced rerun', deleted_time = now()
			 WHERE input_record_id = $1 AND NOT deleted`, recordID)
		return err
	},
	// This record's processing outcomes and their findings are per-run status.
	// Decision candidates and unresolved occurrences are curation data, so they stay.
	"associate_semantics": func(ctx context.Context, db *sql.DB, recordID int64) error {
		if _, err := db.ExecContext(ctx,
			`DELETE FROM kb.semantic_processing_findings WHERE outcome_id IN
			 (SELECT id FROM kb.semantic_processing_outcomes WHERE input_record_id = $1)`, recordID); err != nil {
			return err
		}
		_, err := db.ExecContext(ctx, `DELETE FROM kb.semantic_processing_outcomes WHERE input_record_id = $1`, recordID)
		return err
	},
}

// keepSharedOutputs is the clear for processors whose outputs are shared
// ontology data. It deletes nothing.
func keepSharedOutputs(ctx context.Context, db *sql.DB, recordID int64) error {
	return nil
}

// clearDocFacets removes the facet rows of one record.
func clearDocFacets(ctx context.Context, db *sql.DB, recordID int64) error {
	if _, err := db.ExecContext(ctx, `DELETE FROM kb.doc_facet_values WHERE record_id = $1`, recordID); err != nil {
		return err
	}
	_, err := db.ExecContext(ctx, `DELETE FROM kb.doc_facets WHERE record_id = $1`, recordID)
	return err
}

// deleteByInputRecord builds a clearer that deletes every row of table for the record.
func deleteByInputRecord(table string) func(ctx context.Context, db *sql.DB, recordID int64) error {
	return func(ctx context.Context, db *sql.DB, recordID int64) error {
		_, err := db.ExecContext(ctx, "DELETE FROM "+table+" WHERE input_record_id = $1", recordID)
		return err
	}
}

// clearForcedOutputs clears one processor's rows for a record. It reports
// false, without touching the database, when the processor has no clear rule.
func clearForcedOutputs(ctx context.Context, db *sql.DB, recordID int64, processorName string) (bool, error) {
	clearer, ok := forceClearers[canonicalOperationName(processorName)]
	if !ok {
		return false, nil
	}
	if db == nil {
		return false, fmt.Errorf("database unavailable (MID-20261128-02)")
	}
	if err := clearer(ctx, db, recordID); err != nil {
		return false, err
	}
	return true, nil
}

// clearForcedProcessorOutputs clears the rows of every processor that a forced
// run will execute, then returns the processors that have a clear rule. A
// processor without a rule is dropped from the run and logged.
func (s *ControlService) clearForcedProcessorOutputs(ctx context.Context, recordID int64, processors []Processor, regenerateSource ...bool) ([]Processor, error) {
	db := ApiTypes.ProjectDBHandle
	kept := make([]Processor, 0, len(processors))
	for _, p := range processors {
		if p == nil {
			continue
		}
		name := canonicalOperationName(p.Name())
		if len(regenerateSource) > 0 && regenerateSource[0] && (name == "chunking" || name == "static_analyzer") {
			// A fetched source has a new immutable input file. These preparatory
			// steps must precede extraction. Chunking only inserts a new run row,
			// so earlier runs, whose line ranges describe the replaced file, go first.
			if name == "chunking" {
				if db == nil {
					return nil, fmt.Errorf("database unavailable (MID-20261208-74)")
				}
				if _, err := db.ExecContext(ctx, `DELETE FROM kb.chunks WHERE source_record_id = $1`, recordID); err != nil {
					return nil, fmt.Errorf("force run: clear chunk runs for record %d: %w (MID-20261208-77)", recordID, err)
				}
			}
			kept = append(kept, p)
			if s.Logger != nil {
				s.Logger.Info("retained source preparation for forced web processing (MID-20261208-82)", "loc", "MID-20261208-82", "record_id", recordID, "processor", name)
			}
			continue
		}
		cleared, err := clearForcedOutputs(ctx, db, recordID, name)
		if err != nil {
			return nil, fmt.Errorf("force run: clear %s rows for record %d: %w (MID-20261128-03)", name, recordID, err)
		}
		if !cleared {
			if s.Logger != nil {
				s.Logger.Warn("force run skipped processor: no clear rule", "record_id", recordID, "processor", name)
			}
			continue
		}
		kept = append(kept, p)
	}
	return kept, nil
}

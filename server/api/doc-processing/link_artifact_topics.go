package docprocessing

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"strings"

	ontologytopics "github.com/chendingplano/deepdoc/server/api/ontology/topics"
	"github.com/chendingplano/shared/go/api/ApiTypes"
)

type artifactSpanSource struct {
	ArtifactType string
	Query        string
}

// artifactSpanSources lists the Phase C line-span inheritance queries for each
// document-derived artifact table. Each query takes the record and tenant IDs and returns:
// (artifact_id, canonical_topic_id, source_kb_topic_id, overlap_lines, artifact_lines).
var artifactSpanSources = []artifactSpanSource{
	{
		ArtifactType: "metric",
		Query:        buildMultirangeOverlapSQL("kb.metrics", "a.metric_id::text", "a.line_range"),
	},
	{
		ArtifactType: "provision",
		Query:        buildMultirangeOverlapSQL("kb.provisions", "a.id::text", "a.line_range"),
	},
	{
		ArtifactType: "inventory_item",
		Query:        buildMultirangeOverlapSQL("kb.inventory_items", "a.id::text", "a.line_range"),
	},
	{
		ArtifactType: "entity",
		Query:        buildMultirangeOverlapSQL("kb.entities", "a.entity_id::text", "a.line_range"),
	},
	{
		ArtifactType: "relation",
		Query:        buildMultirangeOverlapSQL("kb.relations", "a.relation_id::text", "a.line_range"),
	},
	{
		ArtifactType: "summary",
		Query:        buildMultirangeOverlapSQL("kb.summaries", "a.summary_id::text", "a.line_range"),
	},
	{
		ArtifactType: "semantic_projection",
		Query:        buildMultirangeOverlapSQL("kb.semantic_projections", "a.id::text", "a.line_range"),
	},
	{
		ArtifactType: "reference",
		Query:        buildMultirangeOverlapSQL("kb.ref_mentions", "a.id::text", "kb.line_spans_to_int8multirange(a.source_line_spans)"),
	},
	{
		ArtifactType: "doc_image",
		Query: `
			SELECT a.image_id::text AS artifact_id,
			       tp.canonical_topic_id,
			       tp.id AS source_kb_topic_id,
			       1::bigint AS overlap_lines,
			       1::bigint AS artifact_lines
			FROM kb.doc_images a
			JOIN kb.topics tp
			  ON tp.input_record_id = a.input_record_id
			 AND tp.tenant_id=$2 AND tp.canonical_topic_id IS NOT NULL
			 AND tp.line_range IS NOT NULL
			 AND a.source_line_number IS NOT NULL
			 AND tp.line_range @> a.source_line_number::bigint
			WHERE a.input_record_id = $1
		`,
	},
}

func buildMultirangeOverlapSQL(tableName, idExpr, rangeExpr string) string {
	return fmt.Sprintf(`
		WITH arts AS (
			SELECT %s AS artifact_id, (%s) AS arange
			FROM %s a
			WHERE a.input_record_id = $1
			  AND (%s) IS NOT NULL
			  AND NOT isempty(%s)
		),
		art_lens AS (
			SELECT artifact_id, arange,
			       COALESCE((SELECT SUM(upper(r) - lower(r)) FROM unnest(arange) AS r), 0)::bigint AS art_lines
			FROM arts
		)
		SELECT a.artifact_id,
		       tp.canonical_topic_id,
		       tp.id AS source_kb_topic_id,
		       COALESCE((SELECT SUM(upper(r) - lower(r)) FROM unnest(a.arange * tp.line_range) AS r), 0)::bigint AS overlap_lines,
		       a.art_lines
		FROM art_lens a
		JOIN kb.topics tp
		  ON tp.input_record_id = $1
		 AND tp.tenant_id=$2 AND tp.canonical_topic_id IS NOT NULL
		 AND tp.line_range IS NOT NULL
		 AND a.arange && tp.line_range
		WHERE a.art_lines > 0
	`, idExpr, rangeExpr, tableName, rangeExpr, rangeExpr)
}

// LinkArtifactsToTopicsForRecord runs Phase C deterministic line-span inheritance
// (Confirmed Decision #1: Option B) to bind all extracted artifacts for recordID
// to Canonical Topics in kb.topic_artifact_links.
func LinkArtifactsToTopicsForRecord(
	ctx context.Context,
	db *sql.DB,
	tenantID string,
	recordID int64,
	logger ApiTypes.JimoLogger,
) (int, error) {
	if db == nil || recordID <= 0 {
		return 0, nil
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	written, err := RefreshTopicLinksTx(ctx, tx, tenantID, recordID)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	if logger != nil {
		logger.Info("phase-c topic-artifact links refreshed",
			"loc", "MID-20261211-20", "record_id", recordID, "tenant_id", tenantID, "links_written", written)
	}
	return written, nil
}

// RefreshTopicLinksTx keeps curator edits and derived counts in the same transaction.
func RefreshTopicLinksTx(ctx context.Context, tx *sql.Tx, tenantID string, recordID int64) (int, error) {
	effectiveTenant, err := topicRecordTenant(ctx, tx, recordID, true)
	if err != nil {
		return 0, err
	}
	if tenantID != "" && strings.TrimSpace(tenantID) != effectiveTenant {
		return 0, ontologytopics.ErrTenantMismatch
	}
	if _, err := tx.ExecContext(ctx, `SELECT id FROM kb.topics WHERE input_record_id=$1 ORDER BY id FOR SHARE`, recordID); err != nil {
		return 0, err
	}
	var links []ontologytopics.AutoArtifactLinkInput
	artifactTypes := make([]string, 0, len(artifactSpanSources)+1)

	for _, src := range artifactSpanSources {
		artifactTypes = append(artifactTypes, src.ArtifactType)
		rows, err := tx.QueryContext(ctx, src.Query, recordID, effectiveTenant)
		if err != nil {
			return 0, fmt.Errorf("Read %s evidence: %w (MID-20261212-56)", src.ArtifactType, err)
		}
		for rows.Next() {
			var artID, topicID string
			var kbTopicID, overlapLines, artLines int64
			if scanErr := rows.Scan(&artID, &topicID, &kbTopicID, &overlapLines, &artLines); scanErr != nil {
				rows.Close()
				return 0, scanErr
			}
			if artLines <= 0 || overlapLines <= 0 {
				continue
			}
			ratio := float64(overlapLines) / float64(artLines)
			if ratio > 1.0 {
				ratio = 1.0
			}
			role, ok := ontologytopics.RoleFromOverlapRatio(ratio, artLines <= 1)
			if !ok {
				continue
			}
			links = append(links, ontologytopics.AutoArtifactLinkInput{
				CanonicalTopicID: topicID,
				ArtifactType:     src.ArtifactType,
				ArtifactID:       artID,
				InputRecordID:    recordID,
				Role:             role,
				RelevanceScore:   math.Round(ratio*10000) / 10000,
				AssignmentMethod: ontologytopics.AssignMethodLineSpanInheritance,
				Evidence: map[string]any{
					"source_kb_topic_id": kbTopicID,
					"overlap_lines":      overlapLines,
					"artifact_lines":     artLines,
					"overlap_ratio":      math.Round(ratio*10000) / 10000,
				},
			})
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return 0, err
		}
	}

	// Whole-document rollup: bind artifact_type='document' to each distinct canonical topic on the document.
	artifactTypes = append(artifactTypes, "document")
	docRows, err := tx.QueryContext(ctx, `
		SELECT canonical_topic_id, COUNT(*)::int AS occurrences
		FROM kb.topics
		WHERE input_record_id = $1 AND tenant_id=$2 AND canonical_topic_id IS NOT NULL
		GROUP BY canonical_topic_id
	`, recordID, effectiveTenant)
	if err != nil {
		return 0, err
	}
	{
		for docRows.Next() {
			var topicID string
			var occ int
			if err := docRows.Scan(&topicID, &occ); err != nil {
				docRows.Close()
				return 0, err
			}
			if topicID != "" {
				role := ontologytopics.BindingRoleSecondary
				if occ >= 2 {
					role = ontologytopics.BindingRolePrimary
				}
				links = append(links, ontologytopics.AutoArtifactLinkInput{
					CanonicalTopicID: topicID,
					ArtifactType:     "document",
					ArtifactID:       fmt.Sprintf("%d", recordID),
					InputRecordID:    recordID,
					Role:             role,
					RelevanceScore:   1.0,
					AssignmentMethod: ontologytopics.AssignMethodLineSpanInheritance,
					Evidence: map[string]any{
						"document_topic_occurrences": occ,
					},
				})
			}
		}
		docRows.Close()
		if err := docRows.Err(); err != nil {
			return 0, err
		}
	}

	store := ontologytopics.NewStore(nil, nil)
	written, err := store.ReplaceAutoArtifactLinksTx(ctx, tx, effectiveTenant, recordID, artifactTypes, links)
	if err != nil {
		return 0, fmt.Errorf("replace auto topic-artifact links for record %d: %w (MID-20261211-16)", recordID, err)
	}
	return written, nil
}

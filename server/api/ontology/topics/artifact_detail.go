package topics

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// ArtifactField is one displayed field of an artifact. Name is the source
// column; the page turns it into a translated label.
type ArtifactField struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// ArtifactDetail is what the Canonical Topics page shows for one linked artifact.
type ArtifactDetail struct {
	ArtifactType  string          `json:"artifact_type"`
	ArtifactID    string          `json:"artifact_id"`
	Title         string          `json:"title"`
	InputRecordID *int64          `json:"input_record_id,omitempty"`
	Fields        []ArtifactField `json:"fields"`
}

// artifactSource says where an artifact type is stored and which columns to
// show. The first column is the title. Types not listed here are read from
// kb.search_artifacts.
type artifactSource struct {
	table   string
	idExpr  string
	columns []string
}

var artifactSources = map[string]artifactSource{
	"agent_doc": {"research.agent_docs", "id::text",
		[]string{"title", "diary_type", "status", "summary", "content", "updated_at"}},
	"document": {"kb.inputs", "id::text",
		[]string{"title", "doc_no", "type", "source", "file_name", "publish_date"}},
	"summary": {"kb.summaries", "summary_id",
		[]string{"summary_id", "summary_level", "language", "summary_text", "summary_text_en"}},
	"inventory_item": {"kb.inventory_items", "id::text",
		[]string{"item_name", "canonical_name", "manufacturer", "brand", "model_number", "part_number", "evidence_quote", "confidence"}},
	"semantic_projection": {"kb.semantic_projections", "id::text",
		[]string{"descriptive_name", "descriptive_name_en", "semantic_projection", "semantic_projection_en"}},
}

var searchIndexColumns = []string{"primary_label", "secondary_label", "source_title", "snippet_basis"}

// GetArtifactDetail loads one artifact for display. Only artifacts linked to a
// topic of the tenant are returned, so the page cannot be used to read other
// agent docs or documents.
func (s *Store) GetArtifactDetail(ctx context.Context, tenantID, artifactType, artifactID string) (ArtifactDetail, error) {
	if s.DB == nil {
		return ArtifactDetail{}, fmt.Errorf("db is nil (MID-20261215-57)")
	}
	tenant := normalizeTenant(tenantID)
	artType, err := validateArtifactType(artifactType)
	if err != nil {
		return ArtifactDetail{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	artID := strings.TrimSpace(artifactID)

	var inputRecordID sql.NullInt64
	err = s.DB.QueryRowContext(ctx, `
		SELECT MAX(input_record_id) FROM kb.topic_artifact_links
		WHERE tenant_id = $1 AND artifact_type = $2 AND artifact_id = $3
		HAVING COUNT(*) > 0`, tenant, artType, artID).Scan(&inputRecordID)
	if errors.Is(err, sql.ErrNoRows) {
		return ArtifactDetail{}, fmt.Errorf("%w: artifact %s %s is not linked to a topic (MID-20261215-72)", ErrInvalidInput, artType, artID)
	}
	if err != nil {
		return ArtifactDetail{}, err
	}

	var query string
	var args []any
	var columns []string
	if src, ok := artifactSources[artType]; ok {
		columns = src.columns
		query = fmt.Sprintf(`SELECT row_to_json(x)::text FROM (SELECT %s FROM %s WHERE %s = $1 LIMIT 1) x`,
			strings.Join(columns, ", "), src.table, src.idExpr)
		args = []any{artID}
	} else {
		columns = searchIndexColumns
		query = fmt.Sprintf(`SELECT row_to_json(x)::text FROM (SELECT %s FROM kb.search_artifacts WHERE artifact_type = $1 AND artifact_id = $2) x`,
			strings.Join(columns, ", "))
		args = []any{artType, artID}
	}

	detail := ArtifactDetail{ArtifactType: artType, ArtifactID: artID, Fields: []ArtifactField{}}
	if inputRecordID.Valid {
		v := inputRecordID.Int64
		detail.InputRecordID = &v
	}
	var rowJSON string
	err = s.DB.QueryRowContext(ctx, query, args...).Scan(&rowJSON)
	if errors.Is(err, sql.ErrNoRows) {
		// Linked but the source row is gone: show what the link knows.
		return detail, nil
	}
	if err != nil {
		return ArtifactDetail{}, err
	}
	detail.Fields, err = artifactFieldsFromJSON(rowJSON, columns)
	if err != nil {
		return ArtifactDetail{}, err
	}
	if len(detail.Fields) > 0 && detail.Fields[0].Name == columns[0] {
		detail.Title = detail.Fields[0].Value
		detail.Fields = detail.Fields[1:]
	}
	return detail, nil
}

// artifactFieldsFromJSON turns a row_to_json object into fields in column
// order, dropping empty values. Strings are shown as is; other JSON (numbers,
// arrays, objects) is shown in its compact JSON form.
func artifactFieldsFromJSON(rowJSON string, columns []string) ([]ArtifactField, error) {
	var row map[string]json.RawMessage
	if err := json.Unmarshal([]byte(rowJSON), &row); err != nil {
		return nil, fmt.Errorf("decode artifact row: %w (MID-20261215-124)", err)
	}
	fields := make([]ArtifactField, 0, len(columns))
	for _, col := range columns {
		raw, ok := row[col]
		if !ok || len(raw) == 0 || string(raw) == "null" {
			continue
		}
		var value string
		if err := json.Unmarshal(raw, &value); err != nil {
			value = string(raw)
		}
		if strings.TrimSpace(value) == "" || value == "[]" || value == "{}" {
			continue
		}
		fields = append(fields, ArtifactField{Name: col, Value: value})
	}
	return fields, nil
}

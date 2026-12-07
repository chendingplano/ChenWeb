package docprocessing

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
)

// DocImageRecord represents a row in kb.doc_images.
type DocImageRecord struct {
	ID               int64
	ImageID          string
	InputRecordID    int64
	ImageSeqNo       int
	RelativePath     string
	FileSHA256       string
	MIMEType         string
	FileSizeBytes    int64
	Width            *int
	Height           *int
	SourceLineType   string
	SourceLineNumber *int
	PageNumber       *int
	PageBBoxJSON     *string
	Caption          string
	Footnote         string
	ImageType        string
	Title            string
	Description      string
	DescriptionEN    string
	VisibleText      string
	DominantColors   []string
	Keywords         []string
	UncertaintyNotes string
	Language         string
	VisionModel      string
	PromptRef        string
	AnalysisStatus   string
	AnalysisError    string
	RawResponseJSON  *string
}

// DocImageObjectRecord represents a row in kb.doc_image_objects.
type DocImageObjectRecord struct {
	ID            int64
	DocImageID    int64
	InputRecordID int64
	LocalID       string
	ObjectSeqNo   int
	ObjectName    string
	ObjectType    string
	Description   string
	Color         string
	Attributes    map[string]any
	ImageBBoxJSON *string
	Confidence    *float64
}

// DocImageObjectRelationRecord represents a row in kb.doc_image_object_relations.
type DocImageObjectRelationRecord struct {
	ID             int64
	DocImageID     int64
	InputRecordID  int64
	SourceLocalID  string
	TargetLocalID  string
	SourceObjectID int64
	TargetObjectID int64
	RelationType   string
	Description    string
	Confidence     *float64
}

// DocImageBundle groups one image row with its recognized objects and relations.
type DocImageBundle struct {
	Image     DocImageRecord
	Objects   []DocImageObjectRecord
	Relations []DocImageObjectRelationRecord
}

// DocImageStore abstracts persistence for analyze_images.
type DocImageStore interface {
	LoadExistingByRecord(ctx context.Context, recordID int64) (map[string]DocImageBundle, error)
	Replace(ctx context.Context, recordID int64, bundles []DocImageBundle) error
}

// DocImageSQLStore persists image analysis rows in PostgreSQL.
type DocImageSQLStore struct {
	DB *sql.DB
}

func (s DocImageSQLStore) LoadExistingByRecord(ctx context.Context, recordID int64) (map[string]DocImageBundle, error) {
	if s.DB == nil {
		return nil, fmt.Errorf("doc image store DB is nil (MID-20261207-94)")
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT id, image_id, input_record_id, image_seq_no, relative_path, file_sha256,
		       mime_type, file_size_bytes, width, height, source_line_type, source_line_number,
		       page_number, page_bbox::text, caption, footnote, image_type, title, description,
		       description_en, visible_text, dominant_colors::text, keywords::text,
		       uncertainty_notes, language, vision_model, prompt_ref, analysis_status,
		       analysis_error, raw_response::text
		FROM kb.doc_images
		WHERE input_record_id = $1
		ORDER BY image_seq_no ASC`, recordID)
	if err != nil {
		return nil, fmt.Errorf("query existing doc images: %w (MID-20261207-07)", err)
	}
	defer rows.Close()

	byID := make(map[int64]*DocImageBundle)
	byPath := make(map[string]DocImageBundle)
	var orderedIDs []int64

	for rows.Next() {
		var rec DocImageRecord
		var width, height, srcLineNo, pageNo sql.NullInt64
		var pageBBox, rawResp sql.NullString
		var colorsJSON, keywordsJSON string
		if err := rows.Scan(
			&rec.ID, &rec.ImageID, &rec.InputRecordID, &rec.ImageSeqNo, &rec.RelativePath, &rec.FileSHA256,
			&rec.MIMEType, &rec.FileSizeBytes, &width, &height, &rec.SourceLineType, &srcLineNo,
			&pageNo, &pageBBox, &rec.Caption, &rec.Footnote, &rec.ImageType, &rec.Title, &rec.Description,
			&rec.DescriptionEN, &rec.VisibleText, &colorsJSON, &keywordsJSON,
			&rec.UncertaintyNotes, &rec.Language, &rec.VisionModel, &rec.PromptRef, &rec.AnalysisStatus,
			&rec.AnalysisError, &rawResp,
		); err != nil {
			return nil, fmt.Errorf("scan existing doc image: %w (MID-20261207-28)", err)
		}
		if width.Valid {
			v := int(width.Int64)
			rec.Width = &v
		}
		if height.Valid {
			v := int(height.Int64)
			rec.Height = &v
		}
		if srcLineNo.Valid {
			v := int(srcLineNo.Int64)
			rec.SourceLineNumber = &v
		}
		if pageNo.Valid {
			v := int(pageNo.Int64)
			rec.PageNumber = &v
		}
		if pageBBox.Valid {
			v := pageBBox.String
			rec.PageBBoxJSON = &v
		}
		if rawResp.Valid {
			v := rawResp.String
			rec.RawResponseJSON = &v
		}
		_ = json.Unmarshal([]byte(colorsJSON), &rec.DominantColors)
		_ = json.Unmarshal([]byte(keywordsJSON), &rec.Keywords)

		bundle := &DocImageBundle{Image: rec}
		byID[rec.ID] = bundle
		orderedIDs = append(orderedIDs, rec.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate existing doc images: %w (MID-20261207-62)", err)
	}
	if len(orderedIDs) == 0 {
		return byPath, nil
	}

	objLocalByID := make(map[int64]string)
	objRows, err := s.DB.QueryContext(ctx, `
		SELECT id, doc_image_id, input_record_id, local_id, object_seq_no, object_name,
		       object_type, description, color, attributes::text, image_bbox::text, confidence
		FROM kb.doc_image_objects
		WHERE input_record_id = $1
		ORDER BY doc_image_id ASC, object_seq_no ASC`, recordID)
	if err != nil {
		return nil, fmt.Errorf("query existing doc image objects: %w (MID-20261207-76)", err)
	}
	defer objRows.Close()

	for objRows.Next() {
		var obj DocImageObjectRecord
		var attrsJSON string
		var imgBBox sql.NullString
		var conf sql.NullFloat64
		if err := objRows.Scan(
			&obj.ID, &obj.DocImageID, &obj.InputRecordID, &obj.LocalID, &obj.ObjectSeqNo, &obj.ObjectName,
			&obj.ObjectType, &obj.Description, &obj.Color, &attrsJSON, &imgBBox, &conf,
		); err != nil {
			return nil, fmt.Errorf("scan existing doc image object: %w (MID-20261207-89)", err)
		}
		if imgBBox.Valid {
			v := imgBBox.String
			obj.ImageBBoxJSON = &v
		}
		if conf.Valid {
			v := conf.Float64
			obj.Confidence = &v
		}
		_ = json.Unmarshal([]byte(attrsJSON), &obj.Attributes)
		objLocalByID[obj.ID] = obj.LocalID
		if bundle, ok := byID[obj.DocImageID]; ok {
			bundle.Objects = append(bundle.Objects, obj)
		}
	}
	if err := objRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate existing doc image objects: %w (MID-20261207-06)", err)
	}

	relRows, err := s.DB.QueryContext(ctx, `
		SELECT id, doc_image_id, input_record_id, source_object_id, target_object_id,
		       relation_type, description, confidence
		FROM kb.doc_image_object_relations
		WHERE input_record_id = $1
		ORDER BY id ASC`, recordID)
	if err != nil {
		return nil, fmt.Errorf("query existing doc image relations: %w (MID-20261207-16)", err)
	}
	defer relRows.Close()

	for relRows.Next() {
		var rel DocImageObjectRelationRecord
		var conf sql.NullFloat64
		if err := relRows.Scan(
			&rel.ID, &rel.DocImageID, &rel.InputRecordID, &rel.SourceObjectID, &rel.TargetObjectID,
			&rel.RelationType, &rel.Description, &conf,
		); err != nil {
			return nil, fmt.Errorf("scan existing doc image relation: %w (MID-20261207-27)", err)
		}
		if conf.Valid {
			v := conf.Float64
			rel.Confidence = &v
		}
		rel.SourceLocalID = objLocalByID[rel.SourceObjectID]
		rel.TargetLocalID = objLocalByID[rel.TargetObjectID]
		if bundle, ok := byID[rel.DocImageID]; ok {
			bundle.Relations = append(bundle.Relations, rel)
		}
	}
	if err := relRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate existing doc image relations: %w (MID-20261207-40)", err)
	}

	for _, id := range orderedIDs {
		b := byID[id]
		if b != nil && b.Image.RelativePath != "" {
			byPath[b.Image.RelativePath] = *b
		}
	}
	return byPath, nil
}

func (s DocImageSQLStore) Replace(ctx context.Context, recordID int64, bundles []DocImageBundle) error {
	if s.DB == nil {
		return fmt.Errorf("doc image store DB is nil (MID-20261207-54)")
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin doc images transaction: %w (MID-20261207-58)", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `SELECT id FROM kb.inputs WHERE id = $1 FOR UPDATE`, recordID); err != nil {
		return fmt.Errorf("lock input record %d: %w (MID-20261207-63)", recordID, err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM kb.doc_images WHERE input_record_id = $1`, recordID); err != nil {
		return fmt.Errorf("delete existing doc images for record %d: %w (MID-20261207-66)", recordID, err)
	}

	for i := range bundles {
		img := bundles[i].Image
		colorsJSON := mustJSONArrayString(img.DominantColors)
		keywordsJSON := mustJSONArrayString(img.Keywords)

		var docImageID int64
		err := tx.QueryRowContext(ctx, `
			INSERT INTO kb.doc_images (
				image_id, input_record_id, image_seq_no, relative_path, file_sha256,
				mime_type, file_size_bytes, width, height, source_line_type, source_line_number,
				page_number, page_bbox, caption, footnote, image_type, title, description,
				description_en, visible_text, dominant_colors, keywords, uncertainty_notes,
				language, vision_model, prompt_ref, analysis_status, analysis_error, raw_response
			) VALUES (
				$1, $2, $3, $4, $5,
				$6, $7, $8, $9, $10, $11,
				$12, $13::jsonb, $14, $15, $16, $17, $18,
				$19, $20, $21::jsonb, $22::jsonb, $23,
				$24, $25, $26, $27, $28, $29::jsonb
			) RETURNING id`,
			img.ImageID, recordID, img.ImageSeqNo, img.RelativePath, img.FileSHA256,
			img.MIMEType, img.FileSizeBytes, img.Width, img.Height, img.SourceLineType, img.SourceLineNumber,
			img.PageNumber, img.PageBBoxJSON, img.Caption, img.Footnote, img.ImageType, img.Title, img.Description,
			img.DescriptionEN, img.VisibleText, colorsJSON, keywordsJSON, img.UncertaintyNotes,
			img.Language, img.VisionModel, img.PromptRef, img.AnalysisStatus, img.AnalysisError, img.RawResponseJSON,
		).Scan(&docImageID)
		if err != nil {
			return fmt.Errorf("insert doc image %q: %w (MID-20261207-96)", img.ImageID, err)
		}

		objIDByLocal := make(map[string]int64, len(bundles[i].Objects))
		for j := range bundles[i].Objects {
			obj := bundles[i].Objects[j]
			attrsJSON := mustJSONObjectString(obj.Attributes)
			var objID int64
			err := tx.QueryRowContext(ctx, `
				INSERT INTO kb.doc_image_objects (
					doc_image_id, input_record_id, local_id, object_seq_no, object_name,
					object_type, description, color, attributes, image_bbox, confidence
				) VALUES (
					$1, $2, $3, $4, $5,
					$6, $7, $8, $9::jsonb, $10::jsonb, $11
				) RETURNING id`,
				docImageID, recordID, obj.LocalID, obj.ObjectSeqNo, obj.ObjectName,
				obj.ObjectType, obj.Description, obj.Color, attrsJSON, obj.ImageBBoxJSON, obj.Confidence,
			).Scan(&objID)
			if err != nil {
				return fmt.Errorf("insert doc image object %q for %q: %w (MID-20261207-16)", obj.LocalID, img.ImageID, err)
			}
			objIDByLocal[obj.LocalID] = objID
		}

		for j := range bundles[i].Relations {
			rel := bundles[i].Relations[j]
			srcID, okSrc := objIDByLocal[rel.SourceLocalID]
			dstID, okDst := objIDByLocal[rel.TargetLocalID]
			if !okSrc || !okDst {
				continue
			}
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO kb.doc_image_object_relations (
					doc_image_id, input_record_id, source_object_id, target_object_id,
					relation_type, description, confidence
				) VALUES (
					$1, $2, $3, $4, $5, $6, $7
				)`,
				docImageID, recordID, srcID, dstID, rel.RelationType, rel.Description, rel.Confidence,
			); err != nil {
				return fmt.Errorf("insert doc image relation for %q: %w (MID-20261207-37)", img.ImageID, err)
			}
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit doc images transaction: %w (MID-20261207-43)", err)
	}
	return nil
}

func mustJSONArrayString(items []string) string {
	if len(items) == 0 {
		return "[]"
	}
	bs, err := json.Marshal(items)
	if err != nil {
		return "[]"
	}
	return string(bs)
}

func mustJSONObjectString(attrs map[string]any) string {
	if len(attrs) == 0 {
		return "{}"
	}
	bs, err := json.Marshal(attrs)
	if err != nil {
		return "{}"
	}
	return string(bs)
}

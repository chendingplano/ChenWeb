package kbhandler

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/labstack/echo/v4"
)

type DocImageListItem struct {
	ID               int64     `json:"id"`
	ImageID          string    `json:"image_id"`
	InputRecordID    int64     `json:"input_record_id"`
	ImageSeqNo       int       `json:"image_seq_no"`
	RelativePath     string    `json:"relative_path"`
	FileSHA256       string    `json:"file_sha256"`
	MIMEType         string    `json:"mime_type"`
	FileSizeBytes    int64     `json:"file_size_bytes"`
	Width            *int      `json:"width"`
	Height           *int      `json:"height"`
	SourceLineType   string    `json:"source_line_type"`
	SourceLineNumber *int      `json:"source_line_number"`
	PageNumber       *int      `json:"page_number"`
	PageBBox         []float64 `json:"page_bbox"`
	Caption          string    `json:"caption"`
	Footnote         string    `json:"footnote"`
	ImageType        string    `json:"image_type"`
	Title            string    `json:"title"`
	Description      string    `json:"description"`
	DescriptionEN    string    `json:"description_en"`
	VisibleText      string    `json:"visible_text"`
	DominantColors   []string  `json:"dominant_colors"`
	Keywords         []string  `json:"keywords"`
	UncertaintyNotes string    `json:"uncertainty_notes"`
	Language         string    `json:"language"`
	VisionModel      string    `json:"vision_model"`
	PromptRef        string    `json:"prompt_ref"`
	AnalysisStatus   string    `json:"analysis_status"`
	AnalysisError    string    `json:"analysis_error"`
	ObjectCount      int       `json:"object_count"`
	RelationCount    int       `json:"relation_count"`
	FileURL          string    `json:"file_url"`
}

type DocImageCounts struct {
	Total    int `json:"total"`
	Figures  int `json:"figures"`
	Tables   int `json:"tables"`
	Formulas int `json:"formulas"`
	Analyzed int `json:"analyzed"`
	Skipped  int `json:"skipped"`
	Failed   int `json:"failed"`
}

type DocImageObjectDTO struct {
	ID            int64          `json:"id"`
	DocImageID    int64          `json:"doc_image_id"`
	InputRecordID int64          `json:"input_record_id"`
	LocalID       string         `json:"local_id"`
	ObjectSeqNo   int            `json:"object_seq_no"`
	ObjectName    string         `json:"object_name"`
	ObjectType    string         `json:"object_type"`
	Description   string         `json:"description"`
	Color         string         `json:"color"`
	Attributes    map[string]any `json:"attributes"`
	ImageBBox     []float64      `json:"image_bbox"`
	Confidence    *float64       `json:"confidence"`
}

type DocImageRelationDTO struct {
	ID               int64    `json:"id"`
	DocImageID       int64    `json:"doc_image_id"`
	InputRecordID    int64    `json:"input_record_id"`
	SourceObjectID   int64    `json:"source_object_id"`
	TargetObjectID   int64    `json:"target_object_id"`
	SourceLocalID    string   `json:"source_local_id"`
	TargetLocalID    string   `json:"target_local_id"`
	SourceObjectName string   `json:"source_object_name"`
	TargetObjectName string   `json:"target_object_name"`
	RelationType     string   `json:"relation_type"`
	Description      string   `json:"description"`
	Confidence       *float64 `json:"confidence"`
}

// ListInputImages returns kb.doc_images rows and category counts for a kb.inputs record.
func ListInputImages(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261207-701")
	defer rc.Close()
	logger := rc.GetLogger()

	inputID, err := strconv.ParseInt(strings.TrimSpace(c.Param("id")), 10, 64)
	if err != nil || inputID <= 0 {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid input record id (MID-20261207-02)"})
	}
	db := ApiTypes.ProjectDBHandle
	if db == nil {
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "database unavailable (MID-20261207-06)"})
	}

	var statusRaw sql.NullString
	if err := db.QueryRowContext(c.Request().Context(), `SELECT status::text FROM kb.inputs WHERE id = $1`, inputID).Scan(&statusRaw); err != nil {
		if err == sql.ErrNoRows {
			return c.JSON(http.StatusNotFound, errorResponse{Status: false, ErrorMsg: "input record not found (MID-20261207-12)"})
		}
		logger.Error("query kb.inputs status failed", "input_id", inputID, "err", err, "loc", "MID-20261207-14")
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to load input record (MID-20261207-15)"})
	}
	analyzeStatus := extractAnalyzeImagesProcStatus(statusRaw.String)

	filterLineType := strings.ToLower(strings.TrimSpace(c.QueryParam("source_line_type")))
	filterImageType := strings.ToLower(strings.TrimSpace(c.QueryParam("image_type")))
	filterStatus := strings.ToLower(strings.TrimSpace(c.QueryParam("analysis_status")))
	filterQuery := strings.ToLower(strings.TrimSpace(c.QueryParam("q")))

	rows, err := db.QueryContext(c.Request().Context(), `
		SELECT d.id, d.image_id, d.input_record_id, d.image_seq_no, d.relative_path, d.file_sha256,
		       d.mime_type, d.file_size_bytes, d.width, d.height, d.source_line_type, d.source_line_number,
		       d.page_number, d.page_bbox::text, d.caption, d.footnote, d.image_type, d.title, d.description,
		       d.description_en, d.visible_text, d.dominant_colors::text, d.keywords::text,
		       d.uncertainty_notes, d.language, d.vision_model, d.prompt_ref, d.analysis_status, d.analysis_error,
		       (SELECT COUNT(*) FROM kb.doc_image_objects o WHERE o.doc_image_id = d.id) AS object_count,
		       (SELECT COUNT(*) FROM kb.doc_image_object_relations r WHERE r.doc_image_id = d.id) AS relation_count,
		       COALESCE((SELECT string_agg(o.object_name, ' ') FROM kb.doc_image_objects o WHERE o.doc_image_id = d.id), '') AS object_names
		FROM kb.doc_images d
		WHERE d.input_record_id = $1
		ORDER BY d.image_seq_no ASC`, inputID)
	if err != nil {
		logger.Error("query kb.doc_images failed", "input_id", inputID, "err", err, "loc", "MID-20261207-37")
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to list document images (MID-20261207-38)"})
	}
	defer rows.Close()

	counts := DocImageCounts{}
	items := make([]DocImageListItem, 0)

	for rows.Next() {
		item, objectNames, err := scanDocImageListItem(rows, inputID)
		if err != nil {
			logger.Error("scan kb.doc_images row failed", "input_id", inputID, "err", err, "loc", "MID-20261207-48")
			return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to decode document image (MID-20261207-49)"})
		}
		counts.Total++
		switch item.SourceLineType {
		case "table-image":
			counts.Tables++
		case "equation-image":
			counts.Formulas++
		default:
			counts.Figures++
		}
		switch item.AnalysisStatus {
		case "success":
			counts.Analyzed++
		case "skipped":
			counts.Skipped++
		case "failed":
			counts.Failed++
		}

		if !matchesDocImageFilters(item, objectNames, filterLineType, filterImageType, filterStatus, filterQuery) {
			continue
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		logger.Error("iterate kb.doc_images failed", "input_id", inputID, "err", err, "loc", "MID-20261207-75")
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to read document images (MID-20261207-76)"})
	}

	return c.JSON(http.StatusOK, map[string]any{
		"status":                true,
		"items":                 items,
		"counts":                counts,
		"analyze_images_status": analyzeStatus,
	})
}

// GetInputImageDetail returns full metadata, recognized objects, and object relations for one image.
func GetInputImageDetail(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261207-702")
	defer rc.Close()
	logger := rc.GetLogger()

	inputID, err := strconv.ParseInt(strings.TrimSpace(c.Param("id")), 10, 64)
	if err != nil || inputID <= 0 {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid input record id (MID-20261207-95)"})
	}
	imageParam := strings.TrimSpace(c.Param("imageId"))
	if imageParam == "" {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "missing image id (MID-20261207-99)"})
	}
	db := ApiTypes.ProjectDBHandle
	if db == nil {
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "database unavailable (MID-20261207-03)"})
	}

	whereClause, arg := resolveImageLookupClause(imageParam)
	row := db.QueryRowContext(c.Request().Context(), `
		SELECT d.id, d.image_id, d.input_record_id, d.image_seq_no, d.relative_path, d.file_sha256,
		       d.mime_type, d.file_size_bytes, d.width, d.height, d.source_line_type, d.source_line_number,
		       d.page_number, d.page_bbox::text, d.caption, d.footnote, d.image_type, d.title, d.description,
		       d.description_en, d.visible_text, d.dominant_colors::text, d.keywords::text,
		       d.uncertainty_notes, d.language, d.vision_model, d.prompt_ref, d.analysis_status, d.analysis_error,
		       (SELECT COUNT(*) FROM kb.doc_image_objects o WHERE o.doc_image_id = d.id) AS object_count,
		       (SELECT COUNT(*) FROM kb.doc_image_object_relations r WHERE r.doc_image_id = d.id) AS relation_count,
		       '' AS object_names
		FROM kb.doc_images d
		WHERE d.input_record_id = $1 AND `+whereClause, inputID, arg)

	item, _, err := scanDocImageListItem(row, inputID)
	if err != nil {
		if err == sql.ErrNoRows {
			return c.JSON(http.StatusNotFound, errorResponse{Status: false, ErrorMsg: "document image not found (MID-20261207-22)"})
		}
		logger.Error("query doc image detail failed", "input_id", inputID, "image_id", imageParam, "err", err, "loc", "MID-20261207-24")
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to load document image detail (MID-20261207-25)"})
	}

	objects := make([]DocImageObjectDTO, 0)
	objRows, err := db.QueryContext(c.Request().Context(), `
		SELECT id, doc_image_id, input_record_id, local_id, object_seq_no, object_name,
		       object_type, description, color, attributes::text, image_bbox::text, confidence
		FROM kb.doc_image_objects
		WHERE doc_image_id = $1 AND input_record_id = $2
		ORDER BY object_seq_no ASC`, item.ID, inputID)
	if err != nil {
		logger.Error("query doc image objects failed", "doc_image_id", item.ID, "err", err, "loc", "MID-20261207-36")
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to load recognized objects (MID-20261207-37)"})
	}
	defer objRows.Close()

	objByID := make(map[int64]DocImageObjectDTO)
	for objRows.Next() {
		var o DocImageObjectDTO
		var attrsJSON string
		var bboxText sql.NullString
		var conf sql.NullFloat64
		if err := objRows.Scan(
			&o.ID, &o.DocImageID, &o.InputRecordID, &o.LocalID, &o.ObjectSeqNo, &o.ObjectName,
			&o.ObjectType, &o.Description, &o.Color, &attrsJSON, &bboxText, &conf,
		); err != nil {
			logger.Error("scan doc image object failed", "doc_image_id", item.ID, "err", err, "loc", "MID-20261207-51")
			return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to decode recognized object (MID-20261207-52)"})
		}
		o.Attributes = map[string]any{}
		_ = json.Unmarshal([]byte(attrsJSON), &o.Attributes)
		if bboxText.Valid {
			_ = json.Unmarshal([]byte(bboxText.String), &o.ImageBBox)
		}
		if conf.Valid {
			v := conf.Float64
			o.Confidence = &v
		}
		objects = append(objects, o)
		objByID[o.ID] = o
	}

	relations := make([]DocImageRelationDTO, 0)
	relRows, err := db.QueryContext(c.Request().Context(), `
		SELECT id, doc_image_id, input_record_id, source_object_id, target_object_id,
		       relation_type, description, confidence
		FROM kb.doc_image_object_relations
		WHERE doc_image_id = $1 AND input_record_id = $2
		ORDER BY id ASC`, item.ID, inputID)
	if err != nil {
		logger.Error("query doc image relations failed", "doc_image_id", item.ID, "err", err, "loc", "MID-20261207-75")
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to load object relations (MID-20261207-76)"})
	}
	defer relRows.Close()

	for relRows.Next() {
		var r DocImageRelationDTO
		var conf sql.NullFloat64
		if err := relRows.Scan(
			&r.ID, &r.DocImageID, &r.InputRecordID, &r.SourceObjectID, &r.TargetObjectID,
			&r.RelationType, &r.Description, &conf,
		); err != nil {
			logger.Error("scan doc image relation failed", "doc_image_id", item.ID, "err", err, "loc", "MID-20261207-87")
			return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to decode object relation (MID-20261207-88)"})
		}
		if conf.Valid {
			v := conf.Float64
			r.Confidence = &v
		}
		if src, ok := objByID[r.SourceObjectID]; ok {
			r.SourceLocalID = src.LocalID
			r.SourceObjectName = src.ObjectName
		}
		if dst, ok := objByID[r.TargetObjectID]; ok {
			r.TargetLocalID = dst.LocalID
			r.TargetObjectName = dst.ObjectName
		}
		relations = append(relations, r)
	}

	return c.JSON(http.StatusOK, map[string]any{
		"status":    true,
		"image":     item,
		"objects":   objects,
		"relations": relations,
	})
}

// GetInputImageFile serves an extracted image file confined to the record's artifact directory.
func GetInputImageFile(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261207-703")
	defer rc.Close()
	logger := rc.GetLogger()

	inputID, err := strconv.ParseInt(strings.TrimSpace(c.Param("id")), 10, 64)
	if err != nil || inputID <= 0 {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid input record id (MID-20261207-21)"})
	}
	imageParam := strings.TrimSpace(c.Param("imageId"))
	if imageParam == "" {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "missing image id (MID-20261207-25)"})
	}
	db := ApiTypes.ProjectDBHandle
	if db == nil {
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "database unavailable (MID-20261207-29)"})
	}

	whereClause, arg := resolveImageLookupClause(imageParam)
	var relPath, mimeType, shaHex string
	err = db.QueryRowContext(c.Request().Context(), `
		SELECT d.relative_path, d.mime_type, d.file_sha256
		FROM kb.doc_images d
		WHERE d.input_record_id = $1 AND `+whereClause, inputID, arg).Scan(&relPath, &mimeType, &shaHex)
	if err != nil {
		if err == sql.ErrNoRows {
			return c.JSON(http.StatusNotFound, errorResponse{Status: false, ErrorMsg: "document image not found (MID-20261207-40)"})
		}
		logger.Error("query doc image file path failed", "input_id", inputID, "image_id", imageParam, "err", err, "loc", "MID-20261207-42")
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to load image path (MID-20261207-43)"})
	}

	switch mimeType {
	case "image/png", "image/jpeg", "image/webp", "image/gif":
	default:
		return c.JSON(http.StatusForbidden, errorResponse{Status: false, ErrorMsg: "unsupported image type (MID-20261207-49)"})
	}

	if shaHex != "" {
		etag := fmt.Sprintf(`"%s"`, shaHex)
		c.Response().Header().Set("ETag", etag)
		c.Response().Header().Set("Cache-Control", "private, max-age=3600")
		if strings.TrimSpace(c.Request().Header.Get("If-None-Match")) == etag {
			return c.NoContent(http.StatusNotModified)
		}
	}

	recordDir, err := resolveDocImageRecordDir(db, inputID)
	if err != nil {
		logger.Error("resolve doc image record dir failed", "input_id", inputID, "err", err, "loc", "MID-20261207-63")
		return c.JSON(http.StatusNotFound, errorResponse{Status: false, ErrorMsg: "record directory not available (MID-20261207-64)"})
	}

	root, err := os.OpenRoot(recordDir)
	if err != nil {
		logger.Error("open record directory failed", "input_id", inputID, "err", err, "loc", "MID-20261207-69")
		return c.JSON(http.StatusNotFound, errorResponse{Status: false, ErrorMsg: "record directory not available (MID-20261207-70)"})
	}
	defer root.Close()

	f, err := root.Open(filepath.FromSlash(relPath)) // OpenRoot rejects traversal and symlink escapes.
	if err != nil {
		return c.JSON(http.StatusNotFound, errorResponse{Status: false, ErrorMsg: "image file is not available (MID-20261207-76)"})
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return c.JSON(http.StatusNotFound, errorResponse{Status: false, ErrorMsg: "image file is not available (MID-20261207-82)"})
	}

	c.Response().Header().Set("X-Content-Type-Options", "nosniff")
	return c.Stream(http.StatusOK, mimeType, io.Reader(f))
}

func resolveDocImageRecordDir(db *sql.DB, inputID int64) (string, error) {
	if artifactDir := strings.TrimSpace(os.Getenv("ARTIFACT_DIR")); artifactDir != "" {
		candidate := filepath.Join(artifactDir, strconv.FormatInt(inputID/1000, 10), strconv.FormatInt(inputID, 10))
		if info, err := os.Stat(candidate); err == nil && info.IsDir() {
			return candidate, nil
		}
	}
	var resultFilename sql.NullString
	if err := db.QueryRow(`SELECT result_filename FROM kb.inputs WHERE id = $1`, inputID).Scan(&resultFilename); err == nil && strings.TrimSpace(resultFilename.String) != "" {
		rf := strings.TrimSpace(resultFilename.String)
		if filepath.IsAbs(rf) {
			return filepath.Dir(rf), nil
		}
		for _, root := range strings.Split(os.Getenv("DATA_HOME_DIR"), ",") {
			root = strings.TrimSpace(root)
			if root == "" {
				continue
			}
			dir := filepath.Dir(filepath.Join(root, rf))
			if info, err := os.Stat(dir); err == nil && info.IsDir() {
				return dir, nil
			}
		}
	}
	return "", fmt.Errorf("record directory for input %d not found (MID-20261207-13)", inputID)
}

func resolveImageLookupClause(imageParam string) (string, any) {
	if numID, err := strconv.ParseInt(imageParam, 10, 64); err == nil && numID > 0 {
		return "d.id = $2", numID
	}
	return "d.image_id = $2", imageParam
}

type docImageRowScanner interface {
	Scan(dest ...any) error
}

func scanDocImageListItem(row docImageRowScanner, inputID int64) (DocImageListItem, string, error) {
	var item DocImageListItem
	var width, height, srcLineNo, pageNo sql.NullInt64
	var pageBBoxText sql.NullString
	var colorsJSON, keywordsJSON, objectNames string
	if err := row.Scan(
		&item.ID, &item.ImageID, &item.InputRecordID, &item.ImageSeqNo, &item.RelativePath, &item.FileSHA256,
		&item.MIMEType, &item.FileSizeBytes, &width, &height, &item.SourceLineType, &srcLineNo,
		&pageNo, &pageBBoxText, &item.Caption, &item.Footnote, &item.ImageType, &item.Title, &item.Description,
		&item.DescriptionEN, &item.VisibleText, &colorsJSON, &keywordsJSON,
		&item.UncertaintyNotes, &item.Language, &item.VisionModel, &item.PromptRef, &item.AnalysisStatus, &item.AnalysisError,
		&item.ObjectCount, &item.RelationCount, &objectNames,
	); err != nil {
		return DocImageListItem{}, "", err
	}
	if width.Valid {
		v := int(width.Int64)
		item.Width = &v
	}
	if height.Valid {
		v := int(height.Int64)
		item.Height = &v
	}
	if srcLineNo.Valid {
		v := int(srcLineNo.Int64)
		item.SourceLineNumber = &v
	}
	if pageNo.Valid {
		v := int(pageNo.Int64)
		item.PageNumber = &v
	}
	if pageBBoxText.Valid {
		_ = json.Unmarshal([]byte(pageBBoxText.String), &item.PageBBox)
	}
	item.DominantColors = []string{}
	_ = json.Unmarshal([]byte(colorsJSON), &item.DominantColors)
	item.Keywords = []string{}
	_ = json.Unmarshal([]byte(keywordsJSON), &item.Keywords)
	item.FileURL = fmt.Sprintf("/api/v1/kb/inputs/%d/images/%d/file", inputID, item.ID)
	return item, objectNames, nil
}

func matchesDocImageFilters(item DocImageListItem, objectNames, lineType, imageType, status, query string) bool {
	if lineType != "" && lineType != "all" {
		switch lineType {
		case "figures", "figure":
			if item.SourceLineType == "table-image" || item.SourceLineType == "equation-image" {
				return false
			}
		case "tables", "table":
			if item.SourceLineType != "table-image" {
				return false
			}
		case "formulas", "formula":
			if item.SourceLineType != "equation-image" {
				return false
			}
		default:
			if strings.ToLower(item.SourceLineType) != lineType {
				return false
			}
		}
	}
	if imageType != "" && imageType != "all" && strings.ToLower(item.ImageType) != imageType {
		return false
	}
	if status != "" && status != "all" && strings.ToLower(item.AnalysisStatus) != status {
		return false
	}
	if query != "" {
		haystack := strings.ToLower(strings.Join([]string{
			item.Title,
			item.Caption,
			item.Footnote,
			item.Description,
			item.DescriptionEN,
			item.VisibleText,
			strings.Join(item.Keywords, " "),
			objectNames,
			item.ImageType,
			item.RelativePath,
		}, " "))
		if !strings.Contains(haystack, query) {
			return false
		}
	}
	return true
}

func extractAnalyzeImagesProcStatus(statusRaw string) string {
	trimmed := strings.TrimSpace(statusRaw)
	if trimmed == "" {
		return ""
	}
	var entries []map[string]any
	if err := json.Unmarshal([]byte(trimmed), &entries); err != nil {
		return ""
	}
	for _, e := range entries {
		op, _ := e["operation"].(string)
		if strings.EqualFold(strings.TrimSpace(op), "analyze_images") {
			if st, ok := e["proc_status"].(string); ok {
				return strings.TrimSpace(st)
			}
		}
	}
	return ""
}

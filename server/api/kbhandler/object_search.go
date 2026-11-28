package kbhandler

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/labstack/echo/v4"
	"github.com/lib/pq"
)

const objectSearchDefaultPageSize = 50
const objectSearchMaxPageSize = 200

type objectSearchRequest struct {
	StoreIDs          []int64  `json:"-"`
	KnowledgeStoreIDs []int64  `json:"knowledge_store_ids"`
	Subjects          []string `json:"subjects"`
	Table             string   `json:"table"`
	Query             string   `json:"query"`
	ObjectID          string   `json:"object_id"`
	RecordID          int64    `json:"record_id"`
	Page              int      `json:"page"`
	PageSize          int      `json:"page_size"`
}

type objectNodeSummaryDTO struct {
	ID                int64   `json:"id"`
	ObjectID          string  `json:"object_id"`
	CanonicalName     string  `json:"canonical_name"`
	CanonicalNameEn   string  `json:"canonical_name_en"`
	ObjectType        string  `json:"object_type"`
	ReconcileStatus   string  `json:"reconcile_status"`
	KnowledgeStoreIDs []int64 `json:"knowledge_store_ids"`
}

type artifactObjectSummaryRowDTO struct {
	ID                int64   `json:"id"`
	ArtifactType      string  `json:"artifact_type"`
	ArtifactID        string  `json:"artifact_id"`
	ObjectName        string  `json:"object_name"`
	ObjectNameEn      string  `json:"object_name_en"`
	ObjectID          string  `json:"object_id"`
	ReconcileStatus   string  `json:"reconcile_status"`
	KnowledgeStoreIDs []int64 `json:"knowledge_store_ids"`
}

// normalizeSearchTable validates the requested table, defaulting to
// object_nodes. The second return is false for an unrecognized table.
func normalizeSearchTable(t string) (string, bool) {
	switch strings.TrimSpace(t) {
	case "", "object_nodes":
		return "object_nodes", true
	case "artifact_objects":
		return "artifact_objects", true
	default:
		return "", false
	}
}

func clampObjectSearchPageSize(n int) int {
	if n <= 0 {
		return objectSearchDefaultPageSize
	}
	if n > objectSearchMaxPageSize {
		return objectSearchMaxPageSize
	}
	return n
}

func searchObjectNodes(ctx context.Context, db *sql.DB, req objectSearchRequest, pageSize, offset int) ([]objectNodeSummaryDTO, error) {
	const base = `SELECT id, object_id, canonical_name, COALESCE(canonical_name_en, ''), object_type, reconcile_status FROM kb.object_nodes`
	var (
		query string
		args  []any
	)
	switch {
	case req.RecordID > 0:
		query = base + ` WHERE id = $1 ORDER BY id`
		args = []any{req.RecordID}
	case req.Query != "":
		query = base + ` WHERE (canonical_name ILIKE $1 OR object_id ILIKE $1 OR COALESCE(search_document, '') ILIKE $1) ORDER BY id LIMIT $2 OFFSET $3`
		args = []any{"%" + req.Query + "%", pageSize, offset}
	default:
		query = base + ` ORDER BY id LIMIT $1 OFFSET $2`
		args = []any{pageSize, offset}
	}
	if len(req.StoreIDs) == 0 {
		return nil, fmt.Errorf("object search requires knowledge stores")
	}
	clause := fmt.Sprintf(`EXISTS (SELECT 1 FROM kb.artifact_objects source_object JOIN kb.knowledge_store_inputs source_member ON source_member.input_id = source_object.source_record_id WHERE source_object.object_id = kb.object_nodes.object_id AND source_member.knowledge_store_id = ANY($%d))`, len(args)+1)
	if strings.Contains(query, " WHERE ") {
		query = strings.Replace(query, " WHERE ", " WHERE "+clause+" AND ", 1)
	} else {
		query = strings.Replace(query, " ORDER BY ", " WHERE "+clause+" ORDER BY ", 1)
	}
	args = append(args, pq.Array(req.StoreIDs))
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]objectNodeSummaryDTO, 0, pageSize)
	for rows.Next() {
		var r objectNodeSummaryDTO
		if err := rows.Scan(&r.ID, &r.ObjectID, &r.CanonicalName, &r.CanonicalNameEn, &r.ObjectType, &r.ReconcileStatus); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func searchArtifactObjects(ctx context.Context, db *sql.DB, req objectSearchRequest, pageSize, offset int) ([]artifactObjectSummaryRowDTO, error) {
	const base = `SELECT id, artifact_type, artifact_id, object_name, COALESCE(object_name_en, ''), COALESCE(object_id, ''), reconcile_status FROM kb.artifact_objects`
	var (
		query string
		args  []any
	)
	switch {
	case req.RecordID > 0:
		query = base + ` WHERE id = $1 ORDER BY id`
		args = []any{req.RecordID}
	case req.ObjectID != "":
		query = base + ` WHERE object_id = $1 ORDER BY id LIMIT $2 OFFSET $3`
		args = []any{req.ObjectID, pageSize, offset}
	case req.Query != "":
		query = base + ` WHERE (object_name ILIKE $1 OR COALESCE(object_name_en, '') ILIKE $1 OR artifact_id ILIKE $1) ORDER BY id LIMIT $2 OFFSET $3`
		args = []any{"%" + req.Query + "%", pageSize, offset}
	default:
		query = base + ` ORDER BY id LIMIT $1 OFFSET $2`
		args = []any{pageSize, offset}
	}
	if len(req.StoreIDs) == 0 {
		return nil, fmt.Errorf("object search requires knowledge stores")
	}
	clause := fmt.Sprintf(`EXISTS (SELECT 1 FROM kb.knowledge_store_inputs source_member WHERE source_member.input_id = kb.artifact_objects.source_record_id AND source_member.knowledge_store_id = ANY($%d))`, len(args)+1)
	if strings.Contains(query, " WHERE ") {
		query = strings.Replace(query, " WHERE ", " WHERE "+clause+" AND ", 1)
	} else {
		query = strings.Replace(query, " ORDER BY ", " WHERE "+clause+" ORDER BY ", 1)
	}
	args = append(args, pq.Array(req.StoreIDs))
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]artifactObjectSummaryRowDTO, 0, pageSize)
	for rows.Next() {
		var r artifactObjectSummaryRowDTO
		if err := rows.Scan(&r.ID, &r.ArtifactType, &r.ArtifactID, &r.ObjectName, &r.ObjectNameEn, &r.ObjectID, &r.ReconcileStatus); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SearchObjects handles POST /api/v1/kb/objects/search — the Left Panel Record
// list. It lists or searches either kb.object_nodes (default) or
// kb.artifact_objects, or fetches a single row by integer id via record_id.
func SearchObjects(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "CWB_KB_OSR_001")
	defer rc.Close()
	logger := rc.GetLogger()

	var req objectSearchRequest
	if err := json.NewDecoder(c.Request().Body).Decode(&req); err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid request body (CWB_KB_OSR_002)"})
	}
	table, ok := normalizeSearchTable(req.Table)
	if !ok {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid table (CWB_KB_OSR_003)"})
	}
	req.Query = strings.TrimSpace(req.Query)
	req.ObjectID = strings.TrimSpace(req.ObjectID)
	pageSize := clampObjectSearchPageSize(req.PageSize)
	page := req.Page
	if page < 1 {
		page = 1
	}
	offset := (page - 1) * pageSize

	db := ApiTypes.ProjectDBHandle
	if db == nil {
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "db not initialized (CWB_KB_OSR_010)"})
	}
	ctx := c.Request().Context()
	var scopeErr error
	// Resolve both POST body selectors and the shared query-string selectors.
	if len(req.KnowledgeStoreIDs) > 0 || len(req.Subjects) > 0 {
		req.StoreIDs, scopeErr = resolveSearchStores(ctx, db, rc.IsAuthenticated(), req.KnowledgeStoreIDs, parseSubjectList(req.Subjects), nil)
	} else {
		req.StoreIDs, scopeErr = searchStoreScope(c, rc.IsAuthenticated(), logger)
	}
	if scopeErr != nil {
		return storeScopeErrorResponse(c, logger, scopeErr, "CWB_KB_OSR_013")
	}

	if table == "artifact_objects" {
		rows, err := searchArtifactObjects(ctx, db, req, pageSize, offset)
		if err != nil {
			logger.Error("search artifact objects failed", "err", err)
			return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to search artifact objects (CWB_KB_OSR_011)"})
		}
		objectIDs := make([]int64, 0, len(rows))
		for _, row := range rows {
			objectIDs = append(objectIDs, row.ID)
		}
		stores, err := objectResultStores(ctx, db, table, objectIDs, req.StoreIDs)
		if err != nil {
			return storeScopeErrorResponse(c, logger, err, "CWB_KB_OSR_014")
		}
		for i := range rows {
			rows[i].KnowledgeStoreIDs = stores[rows[i].ID]
		}
		return c.JSON(http.StatusOK, map[string]any{"status": true, "table": table, "rows": rows})
	}

	rows, err := searchObjectNodes(ctx, db, req, pageSize, offset)
	if err != nil {
		logger.Error("search object nodes failed", "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to search object nodes (CWB_KB_OSR_012)"})
	}
	objectIDs := make([]int64, 0, len(rows))
	for _, row := range rows {
		objectIDs = append(objectIDs, row.ID)
	}
	stores, err := objectResultStores(ctx, db, table, objectIDs, req.StoreIDs)
	if err != nil {
		return storeScopeErrorResponse(c, logger, err, "CWB_KB_OSR_014")
	}
	for i := range rows {
		rows[i].KnowledgeStoreIDs = stores[rows[i].ID]
	}
	return c.JSON(http.StatusOK, map[string]any{"status": true, "table": table, "rows": rows})
}

func objectResultStores(ctx context.Context, db *sql.DB, table string, ids, storeIDs []int64) (map[int64][]int64, error) {
	out := map[int64][]int64{}
	if len(ids) == 0 {
		return out, nil
	}
	query := `SELECT DISTINCT n.id, m.knowledge_store_id FROM kb.object_nodes n JOIN kb.artifact_objects ao ON ao.object_id=n.object_id JOIN kb.knowledge_store_inputs m ON m.input_id=ao.source_record_id WHERE n.id=ANY($1) AND m.knowledge_store_id=ANY($2) ORDER BY n.id,m.knowledge_store_id`
	if table == "artifact_objects" {
		query = `SELECT DISTINCT ao.id, m.knowledge_store_id FROM kb.artifact_objects ao JOIN kb.knowledge_store_inputs m ON m.input_id=ao.source_record_id WHERE ao.id=ANY($1) AND m.knowledge_store_id=ANY($2) ORDER BY ao.id,m.knowledge_store_id`
	}
	rows, err := db.QueryContext(ctx, query, pq.Array(ids), pq.Array(storeIDs))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, store int64
		if err := rows.Scan(&id, &store); err != nil {
			return nil, err
		}
		out[id] = append(out[id], store)
	}
	return out, rows.Err()
}

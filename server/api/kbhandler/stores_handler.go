package kbhandler

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/labstack/echo/v4"
	"github.com/lib/pq"

	appconfig "github.com/chendingplano/deepdoc/server/cmd/config"
)

// knowledgeStoresTable holds the knowledge stores (openspec knowledge-store-naming).
const knowledgeStoresTable = "kb.knowledge_stores"

type knowledgeStoreRecord struct {
	ID          int64           `json:"id"`
	TenantID    *string         `json:"tenant_id,omitempty"`
	StoreType   *string         `json:"store_type,omitempty"`
	Name        string          `json:"name"`
	Description *string         `json:"description,omitempty"`
	SyncMode    *string         `json:"sync_mode,omitempty"`
	Sources     []string        `json:"sources,omitempty"`
	Status      *string         `json:"status,omitempty"`
	Notes       *string         `json:"notes,omitempty"`
	ErrorMsg    *string         `json:"error_msg,omitempty"`
	PublicInfo  json.RawMessage `json:"public_info,omitempty"`
	PrivateInfo json.RawMessage `json:"private_info,omitempty"`
	CreateTime  time.Time       `json:"create_time"`
	ModifyTime  time.Time       `json:"modify_time"`
	// Subject says what the store is about; searches can name it instead of store IDs.
	Subject *string `json:"subject,omitempty"`
	// AccessRole lists the roles that may use the store; empty allows no one.
	AccessRole []string `json:"access_role"`
	// Accessible says whether the requesting user may use the store.
	Accessible bool `json:"accessible"`
}

type listKnowledgeStoresResponse struct {
	Status  bool                   `json:"status"`
	Results []knowledgeStoreRecord `json:"results"`
	Total   int                    `json:"total"`
}

type knowledgeStoreDetailResponse struct {
	Status bool                 `json:"status"`
	Record knowledgeStoreRecord `json:"record"`
}

func fetchKnowledgeStoreByID(db *sql.DB, id int64) (knowledgeStoreRecord, error) {
	query := fmt.Sprintf(`
SELECT
    id, tenant_id, store_type, name, description, sync_mode,
    sources, status, notes, error_msg, public_info, private_info,
    create_time, modify_time, subject, access_role
FROM %s
WHERE id = $1
`, knowledgeStoresTable)

	row := db.QueryRow(query, id)
	var (
		record              knowledgeStoreRecord
		sources             pq.StringArray
		publicInfoNullable  sql.NullString
		privateInfoNullable sql.NullString
		accessRole          []byte
	)
	if err := row.Scan(
		&record.ID, &record.TenantID, &record.StoreType, &record.Name, &record.Description, &record.SyncMode,
		&sources, &record.Status, &record.Notes, &record.ErrorMsg, &publicInfoNullable, &privateInfoNullable,
		&record.CreateTime, &record.ModifyTime, &record.Subject, &accessRole,
	); err != nil {
		return knowledgeStoreRecord{}, err
	}
	record.Sources = []string(sources)
	record.AccessRole = decodeAccessRole(accessRole)
	if publicInfoNullable.Valid && strings.TrimSpace(publicInfoNullable.String) != "" {
		record.PublicInfo = json.RawMessage([]byte(publicInfoNullable.String))
	}
	if privateInfoNullable.Valid && strings.TrimSpace(privateInfoNullable.String) != "" {
		record.PrivateInfo = json.RawMessage([]byte(privateInfoNullable.String))
	}
	return record, nil
}

// decodeSubjectValue reads a subject: spaces trimmed and collapsed; empty or null clears it.
func decodeSubjectValue(raw json.RawMessage) (any, error) {
	if strings.TrimSpace(string(raw)) == "null" {
		return nil, nil
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, fmt.Errorf("must be a string or null")
	}
	value = strings.Join(strings.Fields(value), " ")
	if value == "" {
		return nil, nil
	}
	return value, nil
}

// decodeAccessRoleValue reads an access-role list: trimmed, lower-case, without duplicates.
// null means an empty list (no one).
func decodeAccessRoleValue(raw json.RawMessage) ([]string, error) {
	if strings.TrimSpace(string(raw)) == "null" {
		return []string{}, nil
	}
	var values []string
	if err := json.Unmarshal(raw, &values); err != nil {
		return nil, fmt.Errorf("must be string[] or null")
	}
	out := []string{}
	for _, v := range values {
		v = strings.ToLower(strings.TrimSpace(v))
		if v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out, nil
}

func decodeStringArrayValue(raw json.RawMessage) (*[]string, error) {
	if strings.TrimSpace(string(raw)) == "null" {
		return nil, nil
	}
	var arr []string
	if err := json.Unmarshal(raw, &arr); err != nil {
		return nil, fmt.Errorf("must be string[] or null")
	}
	clean := make([]string, 0, len(arr))
	for _, item := range arr {
		value := strings.TrimSpace(item)
		if value == "" {
			continue
		}
		clean = append(clean, value)
	}
	return &clean, nil
}

func ListKnowledgeStores(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "CWB_KB_S_001")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()

	db := ApiTypes.ProjectDBHandle
	query := fmt.Sprintf(`
SELECT
    id, tenant_id, store_type, name, description, sync_mode,
    sources, status, notes, error_msg, public_info, private_info,
    create_time, modify_time, subject, access_role
FROM %s
ORDER BY modify_time DESC, id DESC
`, knowledgeStoresTable)

	rows, err := db.Query(query)
	if err != nil {
		logger.Error("query knowledge stores failed", "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to retrieve knowledge stores (CWB_KB_S_011)"})
	}
	defer rows.Close()

	results := make([]knowledgeStoreRecord, 0)
	for rows.Next() {
		var (
			record              knowledgeStoreRecord
			sources             pq.StringArray
			publicInfoNullable  sql.NullString
			privateInfoNullable sql.NullString
			accessRole          []byte
		)
		if err := rows.Scan(
			&record.ID, &record.TenantID, &record.StoreType, &record.Name, &record.Description, &record.SyncMode,
			&sources, &record.Status, &record.Notes, &record.ErrorMsg, &publicInfoNullable, &privateInfoNullable,
			&record.CreateTime, &record.ModifyTime, &record.Subject, &accessRole,
		); err != nil {
			logger.Error("scan knowledge store failed", "err", err)
			return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to scan knowledge stores (CWB_KB_S_012)"})
		}
		record.Sources = []string(sources)
		record.AccessRole = decodeAccessRole(accessRole)
		record.Accessible = canUseStore(user, storeAccess{Status: derefString(record.Status), AccessRole: record.AccessRole})
		if publicInfoNullable.Valid && strings.TrimSpace(publicInfoNullable.String) != "" {
			record.PublicInfo = json.RawMessage([]byte(publicInfoNullable.String))
		}
		if privateInfoNullable.Valid && strings.TrimSpace(privateInfoNullable.String) != "" {
			record.PrivateInfo = json.RawMessage([]byte(privateInfoNullable.String))
		}
		results = append(results, record)
	}
	if err := rows.Err(); err != nil {
		logger.Error("iterate knowledge stores failed", "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to iterate knowledge stores (CWB_KB_S_013)"})
	}

	return c.JSON(http.StatusOK, listKnowledgeStoresResponse{
		Status:  true,
		Results: results,
		Total:   len(results),
	})
}

func CreateKnowledgeStore(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "CWB_KB_S_100")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()

	var payload map[string]json.RawMessage
	if err := json.NewDecoder(c.Request().Body).Decode(&payload); err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid request body (CWB_KB_S_101)"})
	}

	db := ApiTypes.ProjectDBHandle
	var (
		tenantID    any = nil
		storeType   any
		name        string
		description any
		syncMode    any = "manual"
		sources     any = pq.Array([]string{})
		status      any = "active"
		notes       any
		publicInfo  any = "{}"
		privateInfo any = "{}"
		subject     any
		accessRole  = appconfig.GetAccessRoles(nil)
	)

	if raw, ok := payload["tenant_id"]; ok {
		value, err := decodeStringValue(raw, true)
		if err != nil {
			return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: fmt.Sprintf("invalid tenant_id: %v (CWB_KB_S_103)", err)})
		}
		if value != nil {
			tenantID = *value
		}
	}
	if raw, ok := payload["store_type"]; ok {
		value, err := decodeStringValue(raw, true)
		if err != nil {
			return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: fmt.Sprintf("invalid store_type: %v (CWB_KB_S_104)", err)})
		}
		if value != nil {
			storeType = *value
		}
	}
	if raw, ok := payload["name"]; ok {
		value, err := decodeStringValue(raw, true)
		if err != nil || value == nil || strings.TrimSpace(*value) == "" {
			return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "name is required (CWB_KB_S_105)"})
		}
		name = *value
	} else {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "name is required (CWB_KB_S_105)"})
	}
	if raw, ok := payload["description"]; ok {
		value, err := decodeStringValue(raw, false)
		if err != nil {
			return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: fmt.Sprintf("invalid description: %v (CWB_KB_S_106)", err)})
		}
		if value != nil {
			description = *value
		}
	}
	if raw, ok := payload["sync_mode"]; ok {
		value, err := decodeStringValue(raw, true)
		if err != nil {
			return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: fmt.Sprintf("invalid sync_mode: %v (CWB_KB_S_107)", err)})
		}
		if value != nil {
			syncMode = *value
		}
	}
	if raw, ok := payload["sources"]; ok {
		value, err := decodeStringArrayValue(raw)
		if err != nil {
			return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: fmt.Sprintf("invalid sources: %v (CWB_KB_S_108)", err)})
		}
		if value != nil {
			sources = pq.Array(*value)
		}
	}
	if raw, ok := payload["status"]; ok {
		value, err := decodeStringValue(raw, true)
		if err != nil {
			return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: fmt.Sprintf("invalid status: %v (CWB_KB_S_109)", err)})
		}
		if value != nil {
			status = *value
		}
	}
	if raw, ok := payload["notes"]; ok {
		value, err := decodeStringValue(raw, false)
		if err != nil {
			return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: fmt.Sprintf("invalid notes: %v (CWB_KB_S_110)", err)})
		}
		if value != nil {
			notes = *value
		}
	}
	if raw, ok := payload["public_info"]; ok {
		if strings.TrimSpace(string(raw)) == "null" {
			publicInfo = "{}"
		} else {
			compact, err := compactJSONRaw(raw)
			if err != nil {
				return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: fmt.Sprintf("invalid public_info: %v (CWB_KB_S_111)", err)})
			}
			publicInfo = compact
		}
	}
	if raw, ok := payload["private_info"]; ok {
		if strings.TrimSpace(string(raw)) == "null" {
			privateInfo = "{}"
		} else {
			compact, err := compactJSONRaw(raw)
			if err != nil {
				return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: fmt.Sprintf("invalid private_info: %v (CWB_KB_S_112)", err)})
			}
			privateInfo = compact
		}
	}

	if raw, ok := payload["subject"]; ok {
		value, err := decodeSubjectValue(raw)
		if err != nil {
			return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: fmt.Sprintf("invalid subject: %v (CWB_KB_S_115)", err)})
		}
		subject = value
	}
	if raw, ok := payload["access_role"]; ok {
		if !canManageStoreAccess(user) {
			return c.JSON(http.StatusForbidden, errorResponse{Status: false, ErrorMsg: "only administrators may set access_role (CWB_KB_S_116)"})
		}
		roles, err := decodeAccessRoleValue(raw)
		if err != nil {
			return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: fmt.Sprintf("invalid access_role: %v (CWB_KB_S_117)", err)})
		}
		accessRole = roles
	}
	accessRoleJSON, err := json.Marshal(accessRole)
	if err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: fmt.Sprintf("invalid access_role: %v (CWB_KB_S_117)", err)})
	}

	query := fmt.Sprintf(`
INSERT INTO %s (
    tenant_id, store_type, name, description, sync_mode, sources, status, notes, public_info, private_info,
    subject, access_role
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12::jsonb
)
RETURNING id
`, knowledgeStoresTable)

	var id int64
	if err := db.QueryRow(query, tenantID, storeType, name, description, syncMode, sources, status, notes, publicInfo, privateInfo, subject, string(accessRoleJSON)).Scan(&id); err != nil {
		logger.Error("insert knowledge store failed", "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to create knowledge store (CWB_KB_S_113)"})
	}

	record, err := fetchKnowledgeStoreByID(db, id)
	record.Accessible = canUseStore(user, storeAccess{Status: derefString(record.Status), AccessRole: record.AccessRole})
	if err != nil {
		logger.Error("fetch created knowledge store failed", "id", id, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to retrieve created knowledge store (CWB_KB_S_114)"})
	}

	return c.JSON(http.StatusOK, knowledgeStoreDetailResponse{Status: true, Record: record})
}

func UpdateKnowledgeStore(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "CWB_KB_S_200")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()

	idStr := strings.TrimSpace(c.Param("id"))
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil || id <= 0 {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid id (CWB_KB_S_201)"})
	}

	var payload map[string]json.RawMessage
	if err := json.NewDecoder(c.Request().Body).Decode(&payload); err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid request body (CWB_KB_S_202)"})
	}

	db := ApiTypes.ProjectDBHandle
	sets := []string{"modify_time = NOW()"}
	args := make([]any, 0, len(payload)+1)
	addSet := func(column string, value any) {
		args = append(args, value)
		sets = append(sets, fmt.Sprintf("%s = $%d", column, len(args)))
	}

	fields := make([]string, 0, len(payload))
	for field := range payload {
		fields = append(fields, field)
	}
	sort.Strings(fields)

	for _, field := range fields {
		raw := payload[field]
		switch field {
		case "tenant_id", "store_type", "name", "sync_mode", "status":
			value, err := decodeStringValue(raw, true)
			if err != nil {
				return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: fmt.Sprintf("invalid %s: %v (CWB_KB_S_204)", field, err)})
			}
			if value == nil {
				addSet(field, nil)
			} else {
				addSet(field, *value)
			}
		case "description", "notes", "error_msg":
			value, err := decodeStringValue(raw, false)
			if err != nil {
				return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: fmt.Sprintf("invalid %s: %v (CWB_KB_S_205)", field, err)})
			}
			if value == nil {
				addSet(field, nil)
			} else {
				addSet(field, *value)
			}
		case "sources":
			value, err := decodeStringArrayValue(raw)
			if err != nil {
				return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: fmt.Sprintf("invalid sources: %v (CWB_KB_S_206)", err)})
			}
			if value == nil {
				addSet(field, nil)
			} else {
				addSet(field, pq.Array(*value))
			}
		case "subject":
			value, err := decodeSubjectValue(raw)
			if err != nil {
				return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: fmt.Sprintf("invalid subject: %v (CWB_KB_S_213)", err)})
			}
			addSet(field, value)
		case "access_role":
			if !canManageStoreAccess(user) {
				return c.JSON(http.StatusForbidden, errorResponse{Status: false, ErrorMsg: "only administrators may change access_role (CWB_KB_S_214)"})
			}
			roles, err := decodeAccessRoleValue(raw)
			if err != nil {
				return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: fmt.Sprintf("invalid access_role: %v (CWB_KB_S_215)", err)})
			}
			encoded, _ := json.Marshal(roles)
			args = append(args, string(encoded))
			sets = append(sets, fmt.Sprintf("access_role = $%d::jsonb", len(args)))
		case "public_info", "private_info":
			if strings.TrimSpace(string(raw)) == "null" {
				addSet(field, nil)
				break
			}
			compact, err := compactJSONRaw(raw)
			if err != nil {
				return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: fmt.Sprintf("invalid %s: %v (CWB_KB_S_207)", field, err)})
			}
			addSet(field, compact)
		}
	}

	if len(sets) <= 1 {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "no editable fields in request (CWB_KB_S_208)"})
	}

	query := fmt.Sprintf("UPDATE %s SET %s WHERE id = $%d", knowledgeStoresTable, strings.Join(sets, ", "), len(args)+1)
	args = append(args, id)
	result, err := db.Exec(query, args...)
	if err != nil {
		logger.Error("update knowledge store failed", "id", id, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to update knowledge store (CWB_KB_S_209)"})
	}
	affected, err := result.RowsAffected()
	if err != nil {
		logger.Error("rows affected knowledge store failed", "id", id, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to verify knowledge store update (CWB_KB_S_210)"})
	}
	if affected == 0 {
		return c.JSON(http.StatusNotFound, errorResponse{Status: false, ErrorMsg: "record not found (CWB_KB_S_211)"})
	}

	record, err := fetchKnowledgeStoreByID(db, id)
	record.Accessible = canUseStore(user, storeAccess{Status: derefString(record.Status), AccessRole: record.AccessRole})
	if err != nil {
		logger.Error("fetch updated knowledge store failed", "id", id, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to retrieve updated knowledge store (CWB_KB_S_212)"})
	}

	return c.JSON(http.StatusOK, knowledgeStoreDetailResponse{Status: true, Record: record})
}

func DeleteKnowledgeStore(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "CWB_KB_S_300")
	defer rc.Close()
	logger := rc.GetLogger()

	idStr := strings.TrimSpace(c.Param("id"))
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil || id <= 0 {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid id (CWB_KB_S_301)"})
	}

	db := ApiTypes.ProjectDBHandle
	query := fmt.Sprintf("DELETE FROM %s WHERE id = $1", knowledgeStoresTable)
	result, err := db.Exec(query, id)
	if err != nil {
		logger.Error("delete knowledge store failed", "id", id, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to delete knowledge store (CWB_KB_S_303)"})
	}
	affected, err := result.RowsAffected()
	if err != nil {
		logger.Error("rows affected delete knowledge store failed", "id", id, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to verify knowledge store delete (CWB_KB_S_304)"})
	}
	if affected == 0 {
		return c.JSON(http.StatusNotFound, errorResponse{Status: false, ErrorMsg: "record not found (CWB_KB_S_305)"})
	}

	return c.JSON(http.StatusOK, map[string]bool{"status": true})
}

package kbhandler

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	docprocessing "github.com/chendingplano/deepdoc/server/api/doc-processing"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/labstack/echo/v4"
)

const (
	defaultPageSize       = 50
	maxPageSize           = 500
	maxListInputsPageSize = 1000
)

const (
	kbInputTableSingular = "kb.input"
	kbInputTablePlural   = "kb.inputs"
)

type goldMetricRun struct {
	RunID        string `json:"run_id"`
	SkillVersion string `json:"skill_version"`
	ModelName    string `json:"model_name"`
}

type inputRecord struct {
	GoldMetricRuns       []goldMetricRun            `json:"gold_metric_runs,omitempty"`
	ID                   int64                      `json:"id"`
	Name                 *string                    `json:"name,omitempty"`
	ParserName           *string                    `json:"parser_name,omitempty"`
	Type                 string                     `json:"type"`
	UserID               *string                    `json:"user_id,omitempty"`
	HomeKnowledgeStoreID *int64                     `json:"home_knowledge_store_id,omitempty"`
	KnowledgeStoreIDs    []int64                    `json:"knowledge_store_ids,omitempty"`
	Title                *string                    `json:"title,omitempty"`
	DocNo                *string                    `json:"doc_no,omitempty"`
	DocOrigin            string                     `json:"doc_origin"`
	ProcessingMode       *string                    `json:"processing_mode,omitempty"`
	Source               *string                    `json:"source,omitempty"`
	FileName             *string                    `json:"file_name,omitempty"`
	BackupFileName       *string                    `json:"backup_filename,omitempty"`
	ResultFileName       *string                    `json:"result_filename,omitempty"`
	PublishDate          *time.Time                 `json:"publish_date,omitempty"`
	Authors              *string                    `json:"authors,omitempty"`
	Owner                *int64                     `json:"owner,omitempty"`
	Status               json.RawMessage            `json:"status"`
	CreateTime           time.Time                  `json:"create_time"`
	ModifyTime           time.Time                  `json:"modify_time"`
	PublicInfo           json.RawMessage            `json:"public_info,omitempty"`
	PrivateInfo          json.RawMessage            `json:"private_info,omitempty"`
	DocMetadata          json.RawMessage            `json:"doc_metadata,omitempty"`
	DocProcessingPlan    *docProcessingPlanSnapshot `json:"doc_processing_plan,omitempty"`
	Notes                *string                    `json:"notes,omitempty"`
	ErrorMsg             *string                    `json:"error_msg,omitempty"`
}

type docProcessingPlanSnapshot struct {
	ProcStatus        string                                            `json:"proc_status,omitempty"`
	PlanFacts         docprocessing.ProductionPlanFacts                 `json:"plan_facts,omitempty"`
	PlanSteps         []docprocessing.ProcessorPlanStep                 `json:"plan_steps,omitempty"`
	PipelineBinding   docprocessing.ProductionPipelineBindingResolution `json:"pipeline_binding,omitempty"`
	PipelineSelection docprocessing.ProductionPipelineSelection         `json:"pipeline_selection,omitempty"`
	PipelineSpec      docprocessing.ProductionPipelineSpec              `json:"pipeline_spec,omitempty"`
	ExcludedByPolicy  []string                                          `json:"excluded_by_policy,omitempty"`
}

type listInputsResponse struct {
	Status   bool          `json:"status"`
	Results  []inputRecord `json:"results"`
	Page     int           `json:"page"`
	PageSize int           `json:"page_size"`
	Total    int64         `json:"total"`
}

type errorResponse struct {
	Status   bool   `json:"status"`
	ErrorMsg string `json:"error_msg"`
}

type listInputsFilters struct {
	OwnerUserID          string
	RecordID             *int64
	KnowledgeStoreID     *int64
	DocType              string
	ParseState           string
	Name                 string
	Title                string
	DocNo                string
	FileName             string
	IDLike               string
	UserFilter           bool
	UserIDs              []string
	StatusLike           string
	DocOrigin            string
	ProcessingMode       string
	ParserName           string
	Operation            string
	ProcStatus           string
	ShowFailed           bool
	FailedProcessorsOnly bool
	NoDocProcessors      bool
	PipelineFilter       string
	ExcludeDocType       string
	CreateTimeStart      *time.Time
	CreateTimeEnd        *time.Time
	ModifyTimeStart      *time.Time
	ModifyTimeEnd        *time.Time

	// HasGoldMetrics keeps only inputs with gold benchmark rows, narrowed by
	// GoldSkillVersion and GoldModelName when they are non-empty. GoldKind picks
	// the gold table (see goldRunTables): metrics (default) or references.
	GoldKind             string
	GoldBenchmarkEntries bool
	HasGoldMetrics       bool
	GoldSkillVersion     string
	GoldModelName        string
}

// ListInputs handles GET /api/v1/kb/inputs.
func ListInputs(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "CWB_KB_001")
	defer rc.Close()
	logger := rc.GetLogger()

	page := parsePositiveInt(c.QueryParam("page"), 1)
	pageSize := parsePositiveInt(c.QueryParam("page_size"), defaultPageSize)
	if pageSize > maxListInputsPageSize {
		pageSize = maxListInputsPageSize
	}

	recordID, err := parseOptionalPositiveInt64(c.QueryParam("record_id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{
			Status:   false,
			ErrorMsg: err.Error(),
		})
	}

	knowledgeStoreID, err := parseOptionalPositiveInt64(c.QueryParam("knowledge_store_id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{
			Status:   false,
			ErrorMsg: fmt.Sprintf("invalid knowledge_store_id: %v (CWB_KB_015)", err),
		})
	}

	createStartTime, err := parseTimeQuery(firstNonEmpty(c.QueryParam("create_start_time"), c.QueryParam("start_time")))
	if err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{
			Status:   false,
			ErrorMsg: fmt.Sprintf("invalid start_time: %v (CWB_KB_011)", err),
		})
	}
	createEndTime, err := parseTimeQuery(firstNonEmpty(c.QueryParam("create_end_time"), c.QueryParam("end_time")))
	if err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{
			Status:   false,
			ErrorMsg: fmt.Sprintf("invalid end_time: %v (CWB_KB_012)", err),
		})
	}
	modifyStartTime, err := parseTimeQuery(c.QueryParam("modify_start_time"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{
			Status:   false,
			ErrorMsg: fmt.Sprintf("invalid modify_start_time: %v (CWB_KB_013)", err),
		})
	}
	modifyEndTime, err := parseTimeQuery(c.QueryParam("modify_end_time"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{
			Status:   false,
			ErrorMsg: fmt.Sprintf("invalid modify_end_time: %v (CWB_KB_014)", err),
		})
	}

	filters := listInputsFilters{
		RecordID:             recordID,
		KnowledgeStoreID:     knowledgeStoreID,
		DocType:              c.QueryParam("doc_type"),
		ParseState:           c.QueryParam("parse_state"),
		Name:                 c.QueryParam("name"),
		Title:                c.QueryParam("title"),
		DocNo:                c.QueryParam("doc_no"),
		FileName:             c.QueryParam("file_name"),
		IDLike:               c.QueryParam("id_like"),
		UserFilter:           strings.EqualFold(strings.TrimSpace(c.QueryParam("user_filter")), "true"),
		UserIDs:              parseCSVQuery(c.QueryParam("user_ids")),
		StatusLike:           c.QueryParam("status_like"),
		DocOrigin:            c.QueryParam("doc_origin"),
		ProcessingMode:       c.QueryParam("processing_mode"),
		ParserName:           c.QueryParam("parser_name"),
		Operation:            c.QueryParam("operation"),
		ProcStatus:           c.QueryParam("proc_status"),
		ShowFailed:           strings.EqualFold(strings.TrimSpace(c.QueryParam("show_failed")), "true"),
		FailedProcessorsOnly: strings.EqualFold(strings.TrimSpace(c.QueryParam("failed_processors_only")), "true"),
		NoDocProcessors:      strings.EqualFold(strings.TrimSpace(c.QueryParam("no_doc_processors")), "true"),
		PipelineFilter:       c.QueryParam("pipeline_filter"),
		ExcludeDocType:       c.QueryParam("exclude_doc_type"),
		GoldKind:             c.QueryParam("gold_kind"),
		GoldBenchmarkEntries: strings.EqualFold(strings.TrimSpace(c.QueryParam("gold_benchmark_entries")), "true"),
		HasGoldMetrics:       strings.EqualFold(strings.TrimSpace(c.QueryParam("has_gold_metrics")), "true"),
		GoldSkillVersion:     c.QueryParam("gold_skill_version"),
		GoldModelName:        c.QueryParam("gold_model_name"),
		CreateTimeStart:      createStartTime,
		CreateTimeEnd:        createEndTime,
		ModifyTimeStart:      modifyStartTime,
		ModifyTimeEnd:        modifyEndTime,
	}

	/*
		logger.Info("list kb inputs request",
			"page", page,
			"page_size", pageSize,
			"record_id", optionalInt64Value(recordID),
			"knowledge_store_id", optionalInt64Value(knowledgeStoreID),
			"doc_type", strings.TrimSpace(filters.DocType),
			"parse_state", strings.TrimSpace(filters.ParseState),
			"name", strings.TrimSpace(filters.Name),
			"title", strings.TrimSpace(filters.Title),
			"doc_no", strings.TrimSpace(filters.DocNo),
			"file_name", strings.TrimSpace(filters.FileName),
			"parser_name", strings.TrimSpace(filters.ParserName),
			"operation", strings.TrimSpace(filters.Operation),
			"proc_status", strings.TrimSpace(filters.ProcStatus),
			"pipeline_filter", strings.TrimSpace(filters.PipelineFilter),
			"exclude_doc_type", strings.TrimSpace(filters.ExcludeDocType),
			"create_start_time", formatOptionalTime(filters.CreateTimeStart),
			"create_end_time", formatOptionalTime(filters.CreateTimeEnd),
			"modify_start_time", formatOptionalTime(filters.ModifyTimeStart),
			"modify_end_time", formatOptionalTime(filters.ModifyTimeEnd),
		)
	*/

	if _, ok := goldRunTable(filters.GoldKind); !ok {
		return c.JSON(http.StatusBadRequest, errorResponse{
			Status:   false,
			ErrorMsg: fmt.Sprintf("invalid gold_kind: %q (CWB_KB_034)", strings.TrimSpace(filters.GoldKind)),
		})
	}

	if !isValidParseState(filters.ParseState) {
		return c.JSON(http.StatusBadRequest, errorResponse{
			Status:   false,
			ErrorMsg: fmt.Sprintf("invalid parse_state: %q (CWB_KB_031)", strings.TrimSpace(strings.ToLower(filters.ParseState))),
		})
	}

	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{
			Status:   false,
			ErrorMsg: "authentication required (CWB_KB_032)",
		})
	}
	if !hasInputListAdminRole(user.Roles) {
		userID := strings.TrimSpace(user.UserId)
		if userID == "" {
			return c.JSON(http.StatusUnauthorized, errorResponse{
				Status:   false,
				ErrorMsg: "authenticated user has no ID (CWB_KB_033)",
			})
		}
		filters.OwnerUserID = userID
	}

	db := ApiTypes.ProjectDBHandle
	inputTable, err := resolveInputTable(db)
	if err != nil {
		logger.Error("resolve kb input table failed", "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{
			Status:   false,
			ErrorMsg: "failed to resolve kb input table (CWB_KB_020)",
		})
	}

	var nameWhereExpr string
	if strings.TrimSpace(filters.Name) != "" {
		nameWhereExpr, err = resolveNameColumnExpr(db, inputTable)
		if err != nil {
			logger.Error("resolve kb input name column failed", "table", inputTable, "err", err)
			return c.JSON(http.StatusInternalServerError, errorResponse{
				Status:   false,
				ErrorMsg: "failed to resolve kb input schema (CWB_KB_023)",
			})
		}
	}

	var parserWhereExpr string
	if strings.TrimSpace(filters.ParserName) != "" {
		parserWhereExpr, err = resolveParserNameColumnExpr(db, inputTable)
		if err != nil {
			logger.Error("resolve kb input parser_name column failed", "table", inputTable, "err", err)
			return c.JSON(http.StatusInternalServerError, errorResponse{
				Status:   false,
				ErrorMsg: "failed to resolve kb input schema (CWB_KB_024)",
			})
		}
	}

	whereSQL, args, err := buildWhereClause(filters, nameWhereExpr, parserWhereExpr, inputDocOriginExpr(inputTable))
	if err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{
			Status:   false,
			ErrorMsg: err.Error(),
		})
	}

	listTable := inputTable
	benchmarkEntries := filters.HasGoldMetrics && filters.GoldBenchmarkEntries
	if benchmarkEntries {
		goldTable, _ := goldRunTable(filters.GoldKind)
		listTable = goldBenchmarkInputTable(inputTable, goldTable)
	}

	total, err := queryTotalCount(db, listTable, whereSQL, args)
	if err != nil {
		logger.Error("count kb input failed", "table", inputTable, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{
			Status:   false,
			ErrorMsg: "failed to count kb inputs (CWB_KB_021)",
		})
	}

	offset := (page - 1) * pageSize
	nameColumnExpr, err := resolveNameColumnExpr(db, inputTable)
	if err != nil {
		logger.Error("resolve kb input name column failed", "table", inputTable, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{
			Status:   false,
			ErrorMsg: "failed to resolve kb input schema (CWB_KB_023)",
		})
	}
	parserNameColumnExpr, err := resolveParserNameColumnExpr(db, inputTable)
	if err != nil {
		logger.Error("resolve kb input parser_name column failed", "table", inputTable, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{
			Status:   false,
			ErrorMsg: "failed to resolve kb input schema (CWB_KB_024)",
		})
	}

	results, err := queryInputs(db, listTable, nameColumnExpr, parserNameColumnExpr, whereSQL, args, pageSize, offset, c.QueryParam("order_by"), c.QueryParam("order_dir"), benchmarkEntries)
	if err != nil {
		logger.Error("query kb input failed", "table", inputTable, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{
			Status:   false,
			ErrorMsg: "failed to retrieve kb inputs (CWB_KB_022)",
		})
	}

	if filters.HasGoldMetrics && !benchmarkEntries {
		if err := attachGoldMetricRuns(db, results, filters); err != nil {
			logger.Error("query benchmark runs for kb inputs failed", "err", err)
			return c.JSON(http.StatusInternalServerError, errorResponse{
				Status:   false,
				ErrorMsg: "failed to retrieve benchmark runs (CWB_KB_025)",
			})
		}
	}

	if results == nil {
		results = []inputRecord{}
	}

	// Auto-heal stuck pipelines: doc_processing is "running" with a named
	// processor, but all direct processor entries are final — the pipeline
	// coordinator deferred finalization never ran (typically a Phase C crash).
	if strings.EqualFold(strings.TrimSpace(filters.Operation), "doc_processing") &&
		strings.EqualFold(strings.TrimSpace(filters.ProcStatus), "running") {
		store := docprocessing.StopRequestSQLStore{DB: db}
		kept := make([]inputRecord, 0, len(results))
		fixedCount := 0
		for _, rec := range results {
			if rec.DocOrigin == "remote" {
				kept = append(kept, rec)
				continue
			}
			stuck, fixErr := store.FixStuckPipeline(c.Request().Context(), rec.ID)
			if fixErr != nil {
				logger.Warn("stuck pipeline check failed", "record_id", rec.ID, "error", fixErr)
				kept = append(kept, rec)
				continue
			}
			if stuck {
				logger.Info("auto-fixed stuck pipeline", "record_id", rec.ID)
				fixedCount++
				continue
			}
			kept = append(kept, rec)
		}
		results = kept
		total -= int64(fixedCount)
		if total < 0 {
			total = 0
		}
	}

	// Each listed document carries every store it belongs to.
	if len(results) > 0 {
		ids := make([]int64, 0, len(results))
		for _, rec := range results {
			ids = append(ids, rec.ID)
		}
		memberships, err := storeMemberships(c.Request().Context(), db, ids)
		if err != nil {
			if errors.Is(err, context.Canceled) && errors.Is(c.Request().Context().Err(), context.Canceled) {
				logger.Info("load document stores canceled by caller (ChenWeb#89) (MID-20261201-18)", "loc", "MID-20261201-18", "err", err)
				return nil
			}
			logger.Error("load document stores failed (ChenWeb#89) (MID-20261201-21)", "loc", "MID-20261201-21", "err", err)
			return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to load document stores (CWB_KB_016)"})
		}
		for i := range results {
			results[i].KnowledgeStoreIDs = memberships[results[i].ID]
		}
	}

	// logger.Info("list kb inputs result",
	// 	"record_id", optionalInt64Value(recordID),
	// 	"knowledge_store_id", optionalInt64Value(knowledgeStoreID),
	// 	"total", total,
	// 	"returned", len(results),
	// 	"sample_ids", sampleInputIDs(results, 8),
	// )

	return c.JSON(http.StatusOK, listInputsResponse{
		Status:   true,
		Results:  results,
		Page:     page,
		PageSize: pageSize,
		Total:    total,
	})
}

// ListProcessParsedInputIDs returns parsed inputs that still need conversion
// into line files, ordered by creation time.
func ListProcessParsedInputIDs(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "CWB_KB_075")
	defer rc.Close()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required"})
	}
	ownerID := ""
	if !hasInputListAdminRole(user.Roles) {
		ownerID = strings.TrimSpace(user.UserId)
		if ownerID == "" {
			return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authenticated user has no ID"})
		}
	}

	query := `
SELECT i.id,
       i.doc_origin,
       EXISTS (
           SELECT 1
           FROM jsonb_array_elements(CASE WHEN jsonb_typeof(i.status) = 'array' THEN i.status ELSE '[]'::jsonb END) AS converted(entry)
           WHERE lower(COALESCE(converted.entry->>'operation', '')) = 'converted'
             AND lower(COALESCE(converted.entry->>'proc_status', converted.entry->>'proc-status', converted.entry->>'status', '')) = 'success'
             AND converted.entry->>'start_time' >= parsed.entry->>'start_time'
       ) AS converted_after_parse
FROM kb.inputs i
CROSS JOIN LATERAL (
    SELECT entry
    FROM jsonb_array_elements(CASE WHEN jsonb_typeof(i.status) = 'array' THEN i.status ELSE '[]'::jsonb END) AS parsed(entry)
    WHERE lower(COALESCE(parsed.entry->>'operation', '')) = 'parsed'
      AND lower(COALESCE(parsed.entry->>'proc_status', parsed.entry->>'proc-status', parsed.entry->>'status', '')) = 'success'
    ORDER BY parsed.entry->>'start_time' DESC
    LIMIT 1
) AS parsed
WHERE (i.processing_mode = 'pdf_parsing' OR i.doc_origin = 'remote')
  AND NOT EXISTS (
      SELECT 1
      FROM jsonb_array_elements(CASE WHEN jsonb_typeof(i.status) = 'array' THEN i.status ELSE '[]'::jsonb END) AS doc_processing(entry)
      WHERE lower(COALESCE(doc_processing.entry->>'operation', '')) = 'doc_processing'
        AND lower(COALESCE(doc_processing.entry->>'proc_status', doc_processing.entry->>'proc-status', doc_processing.entry->>'status', '')) IN ('success', 'running', 'active')
        AND doc_processing.entry->>'start_time' >= parsed.entry->>'start_time'
  )`
	args := make([]any, 0)
	if rawIDs := strings.TrimSpace(c.QueryParam("ids")); rawIDs != "" {
		parts := strings.Split(rawIDs, ",")
		if len(parts) > 5000 {
			return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "too many selected inputs"})
		}
		placeholders := make([]string, 0, len(parts))
		for _, part := range parts {
			id, parseErr := strconv.ParseInt(strings.TrimSpace(part), 10, 64)
			if parseErr != nil || id <= 0 {
				return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid selected input IDs"})
			}
			args = append(args, id)
			placeholders = append(placeholders, fmt.Sprintf("$%d", len(args)))
		}
		query += " AND i.id IN (" + strings.Join(placeholders, ",") + ")"
	}
	if ownerID != "" {
		args = append(args, ownerID)
		query += fmt.Sprintf(" AND i.user_id = $%d", len(args))
	}
	query += " ORDER BY i.create_time ASC, i.id ASC"
	rows, err := ApiTypes.ProjectDBHandle.QueryContext(c.Request().Context(), query, args...)
	if err != nil {
		rc.GetLogger().Error("failed to list parsed inputs for processing", "error", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to find parsed inputs"})
	}
	defer rows.Close()
	type processParsedInput struct {
		ID                  int64  `json:"id"`
		DocOrigin           string `json:"doc_origin"`
		ConvertedAfterParse bool   `json:"converted_after_parse"`
	}
	inputs := make([]processParsedInput, 0)
	for rows.Next() {
		var input processParsedInput
		if err := rows.Scan(&input.ID, &input.DocOrigin, &input.ConvertedAfterParse); err != nil {
			rc.GetLogger().Error("failed to read parsed input ID", "error", err)
			return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to read parsed inputs"})
		}
		inputs = append(inputs, input)
	}
	if err := rows.Err(); err != nil {
		rc.GetLogger().Error("failed while listing parsed inputs", "error", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to read parsed inputs"})
	}
	return c.JSON(http.StatusOK, map[string]any{"status": true, "inputs": inputs})
}

func hasInputListAdminRole(roles []string) bool {
	for _, role := range roles {
		role = strings.ToLower(strings.TrimSpace(role))
		if role == "admin" || role == "root" {
			return true
		}
	}
	return false
}

func optionalInt64Value(v *int64) any {
	if v == nil {
		return nil
	}
	return *v
}

func formatOptionalTime(v *time.Time) string {
	if v == nil {
		return ""
	}
	return v.Format(time.RFC3339)
}

/*
func sampleInputIDs(records []inputRecord, limit int) []int64 {
	if limit <= 0 || len(records) == 0 {
		return []int64{}
	}
	if len(records) < limit {
		limit = len(records)
	}
	out := make([]int64, 0, limit)
	for i := 0; i < limit; i++ {
		out = append(out, records[i].ID)
	}
	return out
}
*/

func queryTotalCount(db *sql.DB, inputTable, whereSQL string, args []any) (int64, error) {
	base := fmt.Sprintf("SELECT COUNT(1) FROM %s i", inputTable)
	query := base
	if whereSQL != "" {
		query += " WHERE " + whereSQL
	}

	var total int64
	if err := db.QueryRow(query, args...).Scan(&total); err != nil {
		return 0, err
	}
	return total, nil
}

// resolveOrderClause maps a client-supplied order_by/order_dir pair to a safe
// SQL ORDER BY clause. Only whitelisted columns are sortable; anything else
// falls back to the default create_time ordering. A secondary sort on i.id
// keeps results deterministic across pages.
func resolveOrderClause(orderBy, orderDir, parserNameColumnExpr string) string {
	columns := map[string]string{
		"id":          "i.id",
		"title":       "i.title",
		"doc_no":      "i.doc_no",
		"type":        "i.type",
		"file_name":   "i.file_name",
		"parser_name": parserNameColumnExpr,
		"create_time": "i.create_time",
		"modify_time": "i.modify_time",
	}

	expr, ok := columns[strings.ToLower(strings.TrimSpace(orderBy))]
	if !ok {
		expr = "i.create_time"
		orderDir = "desc"
	}

	dir := "DESC"
	if strings.EqualFold(strings.TrimSpace(orderDir), "asc") {
		dir = "ASC"
	}

	return fmt.Sprintf("ORDER BY %s %s NULLS LAST, i.id %s", expr, dir, dir)
}

func queryInputs(db *sql.DB, inputTable, nameColumnExpr, parserNameColumnExpr, whereSQL string, args []any, limit, offset int, orderBy, orderDir string, entries bool) ([]inputRecord, error) {
	originColumnExpr := inputDocOriginExpr(inputTable)
	extraColumns := ""
	if entries {
		extraColumns = ", i.benchmark_skill_version, i.benchmark_model_name, i.benchmark_run_id"
	}
	query := fmt.Sprintf(`
SELECT
    i.id,
    %s AS name,
    %s AS parser_name,
    i.type,
    i.user_id,
    i.home_knowledge_store_id,
    i.title,
    i.doc_no,
    i.processing_mode,
    i.source,
    i.file_name,
    i.backup_filename,
    i.result_filename,
    i.publish_date,
    i.authors,
    i.owner,
    COALESCE(i.status, '[]'::jsonb) AS status,
    i.create_time,
    i.modify_time,
    i.public_info,
    i.private_info,
    i.doc_metadata::text,
    i.notes,
    i.error_msg,
    %s AS doc_origin%s
FROM %s i
`, nameColumnExpr, parserNameColumnExpr, originColumnExpr, extraColumns, inputTable)
	if whereSQL != "" {
		query += " WHERE " + whereSQL
	}
	limitPos := len(args) + 1
	offsetPos := len(args) + 2
	orderClause := resolveOrderClause(orderBy, orderDir, parserNameColumnExpr)
	if entries {
		orderClause += ", i.benchmark_skill_version ASC, i.benchmark_model_name ASC, i.benchmark_run_id ASC"
	}
	query += fmt.Sprintf(" %s LIMIT $%d OFFSET $%d", orderClause, limitPos, offsetPos)
	args = append(args, limit, offset)

	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]inputRecord, 0)
	for rows.Next() {
		var (
			record                 inputRecord
			statusBytes            []byte
			publicInfoBytes        []byte
			privateInfoBytes       []byte
			publishDate            sql.NullTime
			publicInfoNullable     sql.NullString
			privateInfoNullable    sql.NullString
			docMetadataNullable    sql.NullString
			processingModeNullable sql.NullString
		)

		var run goldMetricRun
		destinations := []any{
			&record.ID,
			&record.Name,
			&record.ParserName,
			&record.Type,
			&record.UserID,
			&record.HomeKnowledgeStoreID,
			&record.Title,
			&record.DocNo,
			&processingModeNullable,
			&record.Source,
			&record.FileName,
			&record.BackupFileName,
			&record.ResultFileName,
			&publishDate,
			&record.Authors,
			&record.Owner,
			&statusBytes,
			&record.CreateTime,
			&record.ModifyTime,
			&publicInfoNullable,
			&privateInfoNullable,
			&docMetadataNullable,
			&record.Notes,
			&record.ErrorMsg,
			&record.DocOrigin,
		}
		if entries {
			destinations = append(destinations, &run.SkillVersion, &run.ModelName, &run.RunID)
		}
		if err := rows.Scan(destinations...); err != nil {
			return nil, err
		}
		if entries {
			record.GoldMetricRuns = []goldMetricRun{run}
		}

		if publishDate.Valid {
			ts := publishDate.Time
			record.PublishDate = &ts
		}
		if processingModeNullable.Valid {
			record.ProcessingMode = &processingModeNullable.String
		}

		record.Status = json.RawMessage(statusBytes)
		record.DocProcessingPlan = extractDocProcessingPlanSnapshot(statusBytes)
		if publicInfoNullable.Valid && strings.TrimSpace(publicInfoNullable.String) != "" {
			publicInfoBytes = []byte(publicInfoNullable.String)
			record.PublicInfo = json.RawMessage(publicInfoBytes)
		}
		if privateInfoNullable.Valid && strings.TrimSpace(privateInfoNullable.String) != "" {
			privateInfoBytes = []byte(privateInfoNullable.String)
			record.PrivateInfo = json.RawMessage(privateInfoBytes)
		}
		if docMetadataNullable.Valid {
			docMetadataText := strings.TrimSpace(docMetadataNullable.String)
			if docMetadataText != "" && docMetadataText != "null" {
				record.DocMetadata = json.RawMessage([]byte(docMetadataText))
			}
		}

		out = append(out, record)
	}
	return out, rows.Err()
}

func extractDocProcessingPlanSnapshot(statusBytes []byte) *docProcessingPlanSnapshot {
	if len(statusBytes) == 0 {
		return nil
	}
	var entries []map[string]any
	if err := json.Unmarshal(statusBytes, &entries); err != nil {
		return nil
	}
	for _, entry := range entries {
		if strings.TrimSpace(strings.ToLower(anyAsString(entry["operation"]))) != "doc_processing" {
			continue
		}
		snapshot := &docProcessingPlanSnapshot{
			ProcStatus: strings.TrimSpace(anyAsString(entry["proc_status"])),
		}
		if rawFacts, ok := entry["processor_plan_facts"]; ok {
			if bs, err := json.Marshal(rawFacts); err == nil {
				_ = json.Unmarshal(bs, &snapshot.PlanFacts)
			}
		}
		if rawSteps, ok := entry["processor_plan_steps"]; ok {
			if bs, err := json.Marshal(rawSteps); err == nil {
				_ = json.Unmarshal(bs, &snapshot.PlanSteps)
			}
		}
		if rawBinding, ok := entry["processor_pipeline_binding"]; ok {
			if bs, err := json.Marshal(rawBinding); err == nil {
				_ = json.Unmarshal(bs, &snapshot.PipelineBinding)
			}
		}
		if rawSelection, ok := entry["processor_pipeline_selection"]; ok {
			if bs, err := json.Marshal(rawSelection); err == nil {
				_ = json.Unmarshal(bs, &snapshot.PipelineSelection)
			}
		}
		if rawSpec, ok := entry["processor_pipeline_spec"]; ok {
			if bs, err := json.Marshal(rawSpec); err == nil {
				_ = json.Unmarshal(bs, &snapshot.PipelineSpec)
			}
		}
		if rawExcluded, ok := entry["processor_excluded_by_policy"]; ok {
			if bs, err := json.Marshal(rawExcluded); err == nil {
				_ = json.Unmarshal(bs, &snapshot.ExcludedByPolicy)
			}
		}
		return snapshot
	}
	return nil
}

func resolveParserNameColumnExpr(db *sql.DB, inputTable string) (string, error) {
	schema, table, err := splitQualifiedTable(inputTable)
	if err != nil {
		return "", err
	}

	hasParserName, err := columnExists(db, schema, table, "parser_name")
	if err != nil {
		return "", err
	}
	if hasParserName {
		return "COALESCE(i.parser_name, '')", nil
	}
	return "''", nil
}

func resolveInputTable(db *sql.DB) (string, error) {
	const query = `
SELECT
	to_regclass($1)::text AS singular,
	to_regclass($2)::text AS plural
`

	var singular sql.NullString
	var plural sql.NullString
	if err := db.QueryRow(query, kbInputTableSingular, kbInputTablePlural).Scan(&singular, &plural); err != nil {
		return "", err
	}

	if singular.Valid && strings.TrimSpace(singular.String) != "" {
		return singular.String, nil
	}
	if plural.Valid && strings.TrimSpace(plural.String) != "" {
		return plural.String, nil
	}
	return "", fmt.Errorf("neither %s nor %s exists", kbInputTableSingular, kbInputTablePlural)
}

func resolveNameColumnExpr(db *sql.DB, inputTable string) (string, error) {
	schema, table, err := splitQualifiedTable(inputTable)
	if err != nil {
		return "", err
	}

	hasName, err := columnExists(db, schema, table, "name")
	if err != nil {
		return "", err
	}
	if hasName {
		return "i.name", nil
	}

	hasStagingFilename, err := columnExists(db, schema, table, "staging_filename")
	if err != nil {
		return "", err
	}
	if hasStagingFilename {
		return "i.staging_filename", nil
	}

	return "", fmt.Errorf("neither name nor staging_filename exists on %s", inputTable)
}

func splitQualifiedTable(inputTable string) (string, string, error) {
	parts := strings.SplitN(strings.TrimSpace(inputTable), ".", 2)
	if len(parts) != 2 {
		return "", "", fmt.Errorf("invalid table reference: %s", inputTable)
	}
	schema := strings.Trim(parts[0], `"`)
	table := strings.Trim(parts[1], `"`)
	if schema == "" || table == "" {
		return "", "", fmt.Errorf("invalid table reference: %s", inputTable)
	}
	return schema, table, nil
}

func columnExists(db *sql.DB, schema, table, column string) (bool, error) {
	const query = `
SELECT EXISTS (
	SELECT 1
	FROM information_schema.columns
	WHERE table_schema = $1
	  AND table_name = $2
	  AND column_name = $3
)
`
	var exists bool
	if err := db.QueryRow(query, schema, table, column).Scan(&exists); err != nil {
		return false, err
	}
	return exists, nil
}

// mandatoryProcessorAliases maps each mandatory processor stage ID to all known
// operation names a status entry can carry. Mirrors the PIPELINE_STAGES mapping
// in the frontend state module. The first entry is always the canonical stage ID.
var mandatoryProcessorAliases = map[string][]string{
	"static_analyzer":      {"static_analyzer", "static_analzyer", "structure_analyzer"},
	"chunking":             {"chunking", "chunked"},
	"extract_doc_metadata": {"extract_doc_metadata", "extract_metadata"},
}

var (
	allProcessorAliasList [][]string
	loadProcessorsOnce    sync.Once
)

// getAllProcessorAliases returns one slice of aliases per expected processor
// (mandatory + configured). Each slice starts with the canonical stage ID and
// includes every known operation-name variant that might appear in
// kb.input_proc_status.processor. The result is cached after the first call.
func getAllProcessorAliases() [][]string {
	loadProcessorsOnce.Do(func() {
		cfg, err := LoadKbFrontendConfig()
		allProcs := mandatoryProcessorIDs
		if err == nil && len(cfg.RequiredProcessors) > 0 {
			allProcs = append(allProcs, cfg.RequiredProcessors...)
		}
		allProcessorAliasList = make([][]string, 0, len(allProcs))
		for _, id := range allProcs {
			if aliases, ok := mandatoryProcessorAliases[id]; ok {
				allProcessorAliasList = append(allProcessorAliasList, aliases)
			} else {
				allProcessorAliasList = append(allProcessorAliasList, []string{id})
			}
		}
	})
	return allProcessorAliasList
}

func inputDocOriginExpr(inputTable string) string {
	if inputTable == kbInputTableSingular || strings.Contains(inputTable, "FROM "+kbInputTableSingular+" input JOIN") {
		return "'local'"
	}
	return "i.doc_origin"
}

func buildWhereClause(filters listInputsFilters, nameColumnExprs ...string) (string, []any, error) {
	whereParts := make([]string, 0)
	args := make([]any, 0)
	nextArg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}

	nameColumnExpr := "COALESCE(i.name, i.staging_filename, '')"
	if len(nameColumnExprs) > 0 && strings.TrimSpace(nameColumnExprs[0]) != "" {
		nameColumnExpr = fmt.Sprintf("COALESCE(%s, '')", strings.TrimSpace(nameColumnExprs[0]))
	}
	parserNameExpr := "COALESCE(i.parser_name, '')"
	if len(nameColumnExprs) > 1 && strings.TrimSpace(nameColumnExprs[1]) != "" {
		parserNameExpr = strings.TrimSpace(nameColumnExprs[1])
	}

	originColumn := "i.doc_origin"
	if len(nameColumnExprs) > 2 {
		originColumn = nameColumnExprs[2]
	}
	switch origin := strings.TrimSpace(strings.ToLower(filters.DocOrigin)); origin {
	case "", "all":
	case "local", "remote":
		whereParts = append(whereParts, originColumn+" = "+nextArg(origin))
	default:
		return "", nil, fmt.Errorf("invalid doc_origin: %q", origin)
	}

	if filters.RecordID != nil {
		whereParts = append(whereParts, fmt.Sprintf("i.id = %s", nextArg(*filters.RecordID)))
	}
	if filters.KnowledgeStoreID != nil {
		whereParts = append(whereParts, fmt.Sprintf("EXISTS (SELECT 1 FROM kb.knowledge_store_inputs m WHERE m.input_id = i.id AND m.knowledge_store_id = %s)", nextArg(*filters.KnowledgeStoreID)))
	}

	docType := strings.TrimSpace(strings.ToLower(filters.DocType))
	if docType != "" && docType != "all" {
		whereParts = append(whereParts, fmt.Sprintf("LOWER(i.type) = LOWER(%s)", nextArg(docType)))
	}
	if excludeDocType := strings.TrimSpace(strings.ToLower(filters.ExcludeDocType)); excludeDocType != "" {
		whereParts = append(whereParts, fmt.Sprintf("LOWER(i.type) <> LOWER(%s)", nextArg(excludeDocType)))
	}

	// parse_state, pipeline_state and has_failed_proc are denormalized rollup
	// columns on kb.inputs, kept in sync with the status JSON by DB triggers (see
	// project_migrations/20260609000002_add_kb_inputs_status_rollups.sql). They
	// replace the per-row jsonb_array_elements scans these filters used to do.
	parseState := normalizeParseState(filters.ParseState)
	switch parseState {
	case "all":
	case "pending":
		whereParts = append(whereParts, "i.parse_state = 'pending'")
	case "parsing":
		whereParts = append(whereParts, "i.parse_state = 'parsing'")
	case "parsed_success":
		whereParts = append(whereParts, "i.parse_state = 'parsed_success'")

	case "parsed_failed":
		whereParts = append(whereParts, "i.parse_state = 'parsed_failed'")
	default:
		return "", nil, fmt.Errorf("invalid parse_state: %q (CWB_KB_031)", parseState)
	}

	if title := strings.TrimSpace(filters.Title); title != "" {
		whereParts = append(whereParts, fmt.Sprintf("COALESCE(i.title, '') ILIKE %s", nextArg("%"+title+"%")))
	}
	if docNo := strings.TrimSpace(filters.DocNo); docNo != "" {
		whereParts = append(whereParts, fmt.Sprintf("COALESCE(i.doc_no, '') ILIKE %s", nextArg("%"+docNo+"%")))
	}
	if name := strings.TrimSpace(filters.Name); name != "" {
		whereParts = append(whereParts, fmt.Sprintf("%s ILIKE %s", nameColumnExpr, nextArg("%"+name+"%")))
	}
	fileName := strings.TrimSpace(filters.FileName)
	if fileName != "" {
		whereParts = append(whereParts, fmt.Sprintf("COALESCE(i.file_name, '') ILIKE %s", nextArg("%"+fileName+"%")))
	}
	if idLike := strings.TrimSpace(filters.IDLike); idLike != "" {
		whereParts = append(whereParts, fmt.Sprintf("CAST(i.id AS TEXT) ILIKE %s", nextArg("%"+idLike+"%")))
	}
	if filters.UserFilter {
		// The user display name lives in the system-admin user store, so the
		// client resolves matching user IDs and sends them here.
		if len(filters.UserIDs) == 0 {
			whereParts = append(whereParts, "FALSE")
		} else {
			placeholders := make([]string, 0, len(filters.UserIDs))
			for _, id := range filters.UserIDs {
				placeholders = append(placeholders, nextArg(id))
			}
			whereParts = append(whereParts, fmt.Sprintf("i.user_id IN (%s)", strings.Join(placeholders, ", ")))
		}
	}
	if statusLike := strings.TrimSpace(filters.StatusLike); statusLike != "" {
		whereParts = append(whereParts, fmt.Sprintf("CAST(i.status AS TEXT) ILIKE %s", nextArg("%"+statusLike+"%")))
	}
	if mode := strings.TrimSpace(filters.ProcessingMode); mode != "" {
		whereParts = append(whereParts, fmt.Sprintf("i.processing_mode = %s", nextArg(mode)))
	}
	if parserName := strings.TrimSpace(filters.ParserName); parserName != "" {
		whereParts = append(whereParts, fmt.Sprintf("%s ILIKE %s", parserNameExpr, nextArg("%"+parserName+"%")))
	}
	if filters.ShowFailed {
		whereParts = append(whereParts, `EXISTS (
			SELECT 1 FROM jsonb_array_elements(CASE WHEN jsonb_typeof(i.status) = 'array' THEN i.status ELSE '[]'::jsonb END) AS status_entry(entry)
			WHERE LOWER(BTRIM(COALESCE(entry->>'proc_status', entry->>'proc-status', entry->>'status', ''))) = 'failed'
		)`)
	}
	if filters.FailedProcessorsOnly {
		whereParts = append(whereParts, "i.has_failed_proc")
	}
	if filters.HasGoldMetrics && filters.GoldBenchmarkEntries {
		if v := strings.TrimSpace(filters.GoldSkillVersion); v != "" {
			whereParts = append(whereParts, fmt.Sprintf("i.benchmark_skill_version = %s", nextArg(v)))
		}
		if v := strings.TrimSpace(filters.GoldModelName); v != "" {
			whereParts = append(whereParts, fmt.Sprintf("i.benchmark_model_name = %s", nextArg(v)))
		}
	} else if filters.HasGoldMetrics {
		goldParts := []string{"t.input_record_id = i.id"}
		if v := strings.TrimSpace(filters.GoldSkillVersion); v != "" {
			goldParts = append(goldParts, fmt.Sprintf("t.skill_version = %s", nextArg(v)))
		}
		if v := strings.TrimSpace(filters.GoldModelName); v != "" {
			goldParts = append(goldParts, fmt.Sprintf("t.model_name = %s", nextArg(v)))
		}
		goldTable, ok := goldRunTable(filters.GoldKind)
		if !ok {
			return "", nil, fmt.Errorf("invalid gold_kind: %q", filters.GoldKind)
		}
		whereParts = append(whereParts, fmt.Sprintf(
			"EXISTS (SELECT 1 FROM %s t WHERE %s)", goldTable, strings.Join(goldParts, " AND ")))
	}
	if filters.NoDocProcessors {
		aliasList := getAllProcessorAliases()
		aliases := make([]string, 0)
		for _, group := range aliasList {
			if len(group) > 0 {
				aliases = append(aliases, group[0])
			}
		}
		if len(aliases) == 0 {
			whereParts = append(whereParts, "1=1")
		} else {
			aliasArgs := make([]string, 0, len(aliases))
			for _, alias := range aliases {
				aliasArgs = append(aliasArgs, nextArg(alias))
			}
			whereParts = append(whereParts, fmt.Sprintf(`NOT EXISTS (
				SELECT 1 FROM kb.input_proc_status ps
				WHERE ps.record_id = i.id AND ps.processor = ANY(ARRAY[%s]::text[])
			)`, strings.Join(aliasArgs, ", ")))
		}
	}
	pipelineFilter := strings.TrimSpace(strings.ToLower(filters.PipelineFilter))
	switch pipelineFilter {
	case "", "all":
		operation := strings.TrimSpace(filters.Operation)
		procStatus := strings.TrimSpace(filters.ProcStatus)
		if operation != "" || procStatus != "" {
			// The aggregate "doc_processing" control entry lives in the
			// pipeline_state rollup, not the per-processor child table; map it
			// directly. Every other operation is a per-processor row.
			if canonicalOp(operation) == "doc_processing" {
				if procStatus != "" {
					whereParts = append(whereParts, fmt.Sprintf("i.pipeline_state = LOWER(%s)", nextArg(procStatus)))
				} else {
					whereParts = append(whereParts, "i.pipeline_state <> 'pending'")
				}
			} else {
				statusParts := []string{"ps.record_id = i.id"}
				if operation != "" {
					statusParts = append(statusParts, fmt.Sprintf("ps.processor = kb.canonical_op(%s)", nextArg(operation)))
				}
				if procStatus != "" {
					statusParts = append(statusParts, fmt.Sprintf("ps.proc_status = LOWER(%s)", nextArg(procStatus)))
				}
				existsClause := fmt.Sprintf(`EXISTS (
				SELECT 1 FROM kb.input_proc_status ps
				WHERE %s
			)`, strings.Join(statusParts, " AND "))
				if operation == "" && procStatus != "" {
					// A bare proc_status filter historically also matched the
					// aggregate "doc_processing" entry (which lives in
					// pipeline_state, not the child table); keep that behavior.
					whereParts = append(whereParts, fmt.Sprintf("(%s OR i.pipeline_state = LOWER(%s))", existsClause, nextArg(procStatus)))
				} else {
					whereParts = append(whereParts, existsClause)
				}
			}
		}
	case "peak_waiting":
		whereParts = append(whereParts, `i.pipeline_state = 'running' AND (
			EXISTS (SELECT 1 FROM jsonb_array_elements(CASE WHEN jsonb_typeof(i.status) = 'array' THEN i.status ELSE '[]'::jsonb END) AS s(entry)
				WHERE s.entry->>'operation' = 'doc_processing'
				AND (s.entry->>'progress' LIKE 'waiting for off-peak hours (%' OR s.entry->>'progress' LIKE 'waiting for peak hours (%'))
			OR EXISTS (SELECT 1 FROM llm_usage_event h
				WHERE h.record_id = i.id AND h.event_kind = 'llm_hold'
				AND ((h.request_started_at >= COALESCE((SELECT MAX(r.start_time) FROM kb.doc_process_runs r WHERE r.record_id = i.id), '-infinity'::timestamptz)) OR h.run_id = (SELECT r.llm_run_id FROM kb.doc_process_runs r WHERE r.record_id = i.id AND r.status = 'running' ORDER BY r.id DESC LIMIT 1))
				AND NOT EXISTS (SELECT 1 FROM llm_usage_event c WHERE c.event_kind IN ('llm_resume', 'llm_hold_cancelled') AND c.metadata_json->>'hold_id' = h.metadata_json->>'hold_id'))
		)`)
	case "parsed_success":
		whereParts = append(whereParts, "i.parse_state = 'parsed_success'")
	case "parse_failed":
		whereParts = append(whereParts, "i.parse_state = 'parsed_failed'")
	case "parsed_not_started":
		whereParts = append(whereParts, "i.parse_state = 'parsed_success' AND i.pipeline_state = 'pending'")
	case "all_processors_success":
		whereParts = append(whereParts, "i.pipeline_state = 'success'")
	case "failed_processors":
		whereParts = append(whereParts, "i.pipeline_state = 'failed'")
	case "with_not_started_procs":
		aliasList := getAllProcessorAliases()
		if len(aliasList) == 0 {
			whereParts = append(whereParts, "1=0")
			break
		}
		valueClauses := make([]string, len(aliasList))
		for i, aliases := range aliasList {
			aliasExprs := make([]string, len(aliases))
			for j, alias := range aliases {
				aliasExprs[j] = nextArg(alias)
			}
			valueClauses[i] = fmt.Sprintf("(ARRAY[%s]::text[])", strings.Join(aliasExprs, ", "))
		}
		valuesList := strings.Join(valueClauses, ", ")
		whereParts = append(whereParts, fmt.Sprintf(
			`i.parse_state = 'parsed_success' AND EXISTS (
				SELECT 1 FROM (VALUES %s) AS t(aliases)
				WHERE NOT EXISTS (
					SELECT 1 FROM kb.input_proc_status ps
					WHERE ps.record_id = i.id AND ps.processor = ANY(t.aliases)
				)
			)`,
			valuesList,
		))
	case "with_unfinished_procs":
		aliasList := getAllProcessorAliases()
		if len(aliasList) == 0 {
			whereParts = append(whereParts, "1=0")
			break
		}
		valueClauses := make([]string, len(aliasList))
		for i, aliases := range aliasList {
			aliasExprs := make([]string, len(aliases))
			for j, alias := range aliases {
				aliasExprs[j] = nextArg(alias)
			}
			valueClauses[i] = fmt.Sprintf("(ARRAY[%s]::text[])", strings.Join(aliasExprs, ", "))
		}
		valuesList := strings.Join(valueClauses, ", ")
		whereParts = append(whereParts, fmt.Sprintf(
			`i.parse_state = 'parsed_success' AND EXISTS (
				SELECT 1 FROM (VALUES %s) AS t(aliases)
				WHERE NOT EXISTS (
					SELECT 1 FROM kb.input_proc_status ps
					WHERE ps.record_id = i.id AND ps.processor = ANY(t.aliases) AND ps.proc_status = 'success'
				)
			)`,
			valuesList,
		))
	}

	if filters.CreateTimeStart != nil {
		whereParts = append(whereParts, fmt.Sprintf("i.create_time >= %s", nextArg(*filters.CreateTimeStart)))
	}
	if filters.CreateTimeEnd != nil {
		whereParts = append(whereParts, fmt.Sprintf("i.create_time <= %s", nextArg(*filters.CreateTimeEnd)))
	}
	if filters.ModifyTimeStart != nil {
		whereParts = append(whereParts, fmt.Sprintf("i.modify_time >= %s", nextArg(*filters.ModifyTimeStart)))
	}
	if filters.ModifyTimeEnd != nil {
		whereParts = append(whereParts, fmt.Sprintf("i.modify_time <= %s", nextArg(*filters.ModifyTimeEnd)))
	}
	if ownerUserID := strings.TrimSpace(filters.OwnerUserID); ownerUserID != "" {
		whereParts = append(whereParts, fmt.Sprintf("i.user_id = %s", nextArg(ownerUserID)))
	}

	return strings.Join(whereParts, " AND "), args, nil
}

// canonicalOp mirrors canonicalOperationName in the docprocessing package and
// the kb.canonical_op SQL function: it lowercases, maps '-' to '_', and folds
// the two legacy operation aliases. Kept local to avoid a package dependency.
func canonicalOp(raw string) string {
	op := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(raw)), "-", "_")
	switch op {
	case "chunked":
		return "chunking"
	case "extract_metadata":
		return "extract_doc_metadata"
	default:
		return op
	}
}

func normalizeParseState(raw string) string {
	switch strings.TrimSpace(strings.ToLower(raw)) {
	case "", "all":
		return "all"
	case "pending":
		return "pending"
	case "parsing", "active":
		return "parsing"
	case "parsed_success", "success":
		return "parsed_success"
	case "parsed_failed", "failed":
		return "parsed_failed"
	default:
		return strings.TrimSpace(strings.ToLower(raw))
	}
}

func isValidParseState(raw string) bool {
	switch normalizeParseState(raw) {
	case "all", "pending", "parsing", "parsed_success", "parsed_failed":
		return true
	default:
		return false
	}
}

func parsePositiveInt(raw string, defaultValue int) int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return defaultValue
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return defaultValue
	}
	return n
}

func parseOptionalPositiveInt64(raw string) (*int64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n <= 0 {
		return nil, fmt.Errorf("invalid record_id: %q (CWB_KB_015)", raw)
	}
	return &n, nil
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

// parseCSVQuery splits a comma-separated query value, dropping empty entries.
func parseCSVQuery(raw string) []string {
	parts := make([]string, 0)
	for _, part := range strings.Split(raw, ",") {
		if v := strings.TrimSpace(part); v != "" {
			parts = append(parts, v)
		}
	}
	return parts
}

func parseTimeQuery(raw string) (*time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}

	// Inputs with timezone/offset should preserve that explicit timezone.
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return &t, nil
	}

	// Inputs without timezone (e.g. datetime-local) should be interpreted
	// in server local time so UI-selected local windows filter as expected.
	localLayouts := []string{
		"2006-01-02T15:04",
		"2006-01-02 15:04:05",
		"2006-01-02",
	}
	for _, layout := range localLayouts {
		if t, err := time.ParseInLocation(layout, raw, time.Local); err == nil {
			return &t, nil
		}
	}
	return nil, fmt.Errorf("unsupported time format")
}

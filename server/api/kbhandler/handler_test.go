package kbhandler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/labstack/echo/v4"
)

func expectResolveInputTablePlural(mock sqlmock.Sqlmock) {
	mock.ExpectQuery(`SELECT\s+to_regclass\(\$1\)::text AS singular,\s+to_regclass\(\$2\)::text AS plural`).
		WithArgs("kb.input", "kb.inputs").
		WillReturnRows(sqlmock.NewRows([]string{"singular", "plural"}).AddRow(nil, "kb.inputs"))
}

func expectResolveNameColumnStaging(mock sqlmock.Sqlmock) {
	mock.ExpectQuery(`SELECT EXISTS \(`).
		WithArgs("kb", "inputs", "name").
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	mock.ExpectQuery(`SELECT EXISTS \(`).
		WithArgs("kb", "inputs", "staging_filename").
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
}

func expectResolveParserNameColumn(mock sqlmock.Sqlmock, exists bool) {
	mock.ExpectQuery(`SELECT EXISTS \(`).
		WithArgs("kb", "inputs", "parser_name").
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(exists))
}

func TestBuildWhereClauseDocTypeAndFileName(t *testing.T) {
	whereSQL, args, err := buildWhereClause(listInputsFilters{
		DocType:    "pdf",
		ParseState: "all",
		FileName:   "report",
	})
	if err != nil {
		t.Fatalf("buildWhereClause returned error: %v", err)
	}

	if !strings.Contains(whereSQL, "LOWER(i.type) = LOWER($1)") {
		t.Fatalf("expected doc type filter in whereSQL, got: %s", whereSQL)
	}
	if !strings.Contains(whereSQL, "COALESCE(i.file_name, '') ILIKE $2") {
		t.Fatalf("expected file_name filter in whereSQL, got: %s", whereSQL)
	}
	if len(args) != 2 {
		t.Fatalf("expected 2 args, got %d", len(args))
	}
}

func TestBuildWhereClauseParseStates(t *testing.T) {
	tests := []struct {
		name       string
		parseState string
		wantPart   string
	}{
		{
			name:       "pending",
			parseState: "pending",
			wantPart:   "i.parse_state = 'pending'",
		},
		{
			name:       "parsed_success",
			parseState: "parsed_success",
			wantPart:   "i.parse_state = 'parsed_success'",
		},
		{
			name:       "parsed_failed",
			parseState: "parsed_failed",
			wantPart:   "i.parse_state = 'parsed_failed'",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			whereSQL, _, err := buildWhereClause(listInputsFilters{
				DocType:    "all",
				ParseState: tc.parseState,
			})
			if err != nil {
				t.Fatalf("buildWhereClause returned error: %v", err)
			}
			if !strings.Contains(whereSQL, tc.wantPart) {
				t.Fatalf("expected whereSQL to contain %q, got: %s", tc.wantPart, whereSQL)
			}
		})
	}
}

func TestBuildWhereClauseRejectsInvalidParseState(t *testing.T) {
	_, _, err := buildWhereClause(listInputsFilters{
		DocType:    "all",
		ParseState: "bad-state",
	})
	if err == nil {
		t.Fatal("expected error for invalid parse_state")
	}
}

func TestParsePositiveInt(t *testing.T) {
	if got := parsePositiveInt("3", 1); got != 3 {
		t.Fatalf("expected 3, got %d", got)
	}
	if got := parsePositiveInt("-7", 1); got != 1 {
		t.Fatalf("expected default 1, got %d", got)
	}
	if got := parsePositiveInt("abc", 9); got != 9 {
		t.Fatalf("expected default 9, got %d", got)
	}
}

func TestNormalizeParseStateAliases(t *testing.T) {
	if got := normalizeParseState(""); got != "all" {
		t.Fatalf("expected all, got %q", got)
	}
	if got := normalizeParseState("success"); got != "parsed_success" {
		t.Fatalf("expected parsed_success, got %q", got)
	}
	if got := normalizeParseState("failed"); got != "parsed_failed" {
		t.Fatalf("expected parsed_failed, got %q", got)
	}
}

func TestParseTimeQuery(t *testing.T) {
	valid := []string{
		"2026-03-26T14:22:00Z",
		"2026-03-26T14:22",
		"2026-03-26 14:22:33",
		"2026-03-26",
	}
	for _, input := range valid {
		if _, err := parseTimeQuery(input); err != nil {
			t.Fatalf("parseTimeQuery(%q) unexpected error: %v", input, err)
		}
	}
	if _, err := parseTimeQuery("not-a-time"); err == nil {
		t.Fatal("expected error for invalid time input")
	}
}

func TestBuildWhereClauseWithTimeRange(t *testing.T) {
	start := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 3, 31, 23, 59, 59, 0, time.UTC)
	whereSQL, args, err := buildWhereClause(listInputsFilters{
		DocType:         "all",
		ParseState:      "all",
		CreateTimeStart: &start,
		CreateTimeEnd:   &end,
	})
	if err != nil {
		t.Fatalf("buildWhereClause returned error: %v", err)
	}
	if !strings.Contains(whereSQL, "i.create_time >= $1") {
		t.Fatalf("expected start time clause, got: %s", whereSQL)
	}
	if !strings.Contains(whereSQL, "i.create_time <= $2") {
		t.Fatalf("expected end time clause, got: %s", whereSQL)
	}
	if len(args) != 2 {
		t.Fatalf("expected 2 args, got %d", len(args))
	}
}

func TestBuildWhereClauseExtendedFilters(t *testing.T) {
	recordID := int64(84)
	createStart := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
	createEnd := time.Date(2026, 4, 30, 23, 59, 59, 0, time.UTC)
	modifyStart := time.Date(2026, 4, 10, 0, 0, 0, 0, time.UTC)
	modifyEnd := time.Date(2026, 4, 11, 23, 59, 59, 0, time.UTC)

	whereSQL, args, err := buildWhereClause(listInputsFilters{
		RecordID:        &recordID,
		DocType:         "pdf",
		ParseState:      "all",
		Title:           "standard",
		DocNo:           "GB/T",
		Name:            "Input",
		FileName:        "report",
		ParserName:      "mineru",
		Operation:       "extract_metadata",
		ProcStatus:      "success",
		CreateTimeStart: &createStart,
		CreateTimeEnd:   &createEnd,
		ModifyTimeStart: &modifyStart,
		ModifyTimeEnd:   &modifyEnd,
	}, "", "COALESCE(i.parser_name, '')")
	if err != nil {
		t.Fatalf("buildWhereClause returned error: %v", err)
	}

	wantParts := []string{
		"i.id = $1",
		"LOWER(i.type) = LOWER($2)",
		"COALESCE(i.title, '') ILIKE $3",
		"COALESCE(i.doc_no, '') ILIKE $4",
		"COALESCE(i.name, i.staging_filename, '') ILIKE $5",
		"COALESCE(i.file_name, '') ILIKE $6",
		"COALESCE(i.parser_name, '') ILIKE $7",
		"ps.processor = kb.canonical_op($8)",
		"ps.proc_status = LOWER($9)",
		"i.create_time >= $10",
		"i.create_time <= $11",
		"i.modify_time >= $12",
		"i.modify_time <= $13",
	}
	for _, want := range wantParts {
		if !strings.Contains(whereSQL, want) {
			t.Fatalf("expected whereSQL to contain %q, got: %s", want, whereSQL)
		}
	}
	if len(args) != 13 {
		t.Fatalf("expected 13 args, got %d", len(args))
	}
}

func TestBuildWhereClauseRunningProcessorStatus(t *testing.T) {
	whereSQL, args, err := buildWhereClause(listInputsFilters{
		DocType:    "all",
		ParseState: "all",
		ProcStatus: "running",
	})
	if err != nil {
		t.Fatalf("buildWhereClause returned error: %v", err)
	}
	want := "ps.proc_status = LOWER($1)"
	if !strings.Contains(whereSQL, want) {
		t.Fatalf("expected whereSQL to contain %q, got: %s", want, whereSQL)
	}
	// A bare proc_status filter also matches the aggregate pipeline_state.
	if !strings.Contains(whereSQL, "i.pipeline_state = LOWER($2)") {
		t.Fatalf("expected whereSQL to include pipeline_state fallback, got: %s", whereSQL)
	}
	if strings.Contains(whereSQL, "ps.processor") {
		t.Fatalf("did not expect operation restriction for running status filter, got: %s", whereSQL)
	}
	if len(args) != 2 || args[0] != "running" || args[1] != "running" {
		t.Fatalf("args=%v, want [running running]", args)
	}
}

func TestBuildWhereClauseShowFailedMatchesFailedStatusEntry(t *testing.T) {
	whereSQL, args, err := buildWhereClause(listInputsFilters{ShowFailed: true})
	if err != nil {
		t.Fatalf("buildWhereClause returned error: %v", err)
	}
	for _, want := range []string{
		"EXISTS (",
		"jsonb_array_elements(CASE WHEN jsonb_typeof(i.status) = 'array' THEN i.status ELSE '[]'::jsonb END)",
		"entry->>'proc_status'",
		"entry->>'proc-status'",
		"entry->>'status'",
		"= 'failed'",
	} {
		if !strings.Contains(whereSQL, want) {
			t.Fatalf("expected whereSQL to contain %q, got: %s", want, whereSQL)
		}
	}
	if len(args) != 0 {
		t.Fatalf("args=%v, want none", args)
	}

	withoutFilter, _, err := buildWhereClause(listInputsFilters{})
	if err != nil {
		t.Fatalf("buildWhereClause without filter: %v", err)
	}
	if strings.Contains(withoutFilter, "jsonb_array_elements(") {
		t.Fatalf("unexpected status scan without ShowFailed: %s", withoutFilter)
	}
}

// stubListInputsUser makes IsAuthenticated return the given user. ListInputs
// scopes non-admin callers to their own rows via i.user_id.
func stubListInputsUser(t *testing.T, user *ApiTypes.UserInfo) {
	t.Helper()
	oldAuth := EchoFactory.DefaultAuthenticator
	EchoFactory.DefaultAuthenticator = func(ApiTypes.RequestContext) (*ApiTypes.UserInfo, error) {
		return user, nil
	}
	t.Cleanup(func() { EchoFactory.DefaultAuthenticator = oldAuth })
}

func TestBuildWhereClauseOwnerUserIDScopesToUser(t *testing.T) {
	whereSQL, args, err := buildWhereClause(listInputsFilters{OwnerUserID: " user-alpha "})
	if err != nil {
		t.Fatalf("buildWhereClause returned error: %v", err)
	}
	if !strings.Contains(whereSQL, "i.user_id = $1") {
		t.Fatalf("expected whereSQL to scope by i.user_id, got: %s", whereSQL)
	}
	if len(args) != 1 || args[0] != "user-alpha" {
		t.Fatalf("args=%v, want [user-alpha]", args)
	}
}

func TestListInputsSuccess(t *testing.T) {
	stubListInputsUser(t, &ApiTypes.UserInfo{UserId: "admin-1", Roles: []string{"admin"}})
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New failed: %v", err)
	}
	defer db.Close()

	oldDB := ApiTypes.ProjectDBHandle
	ApiTypes.ProjectDBHandle = db
	defer func() { ApiTypes.ProjectDBHandle = oldDB }()

	expectResolveInputTablePlural(mock)

	countQuery := regexp.QuoteMeta(`SELECT COUNT(1) FROM kb.inputs i WHERE i.doc_origin = $1 AND LOWER(i.type) = LOWER($2) AND i.parse_state = 'parsed_success' AND COALESCE(i.file_name, '') ILIKE $3`)
	mock.ExpectQuery(countQuery).
		WithArgs("remote", "pdf", "%report%").
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(int64(1)))
	expectResolveNameColumnStaging(mock)
	expectResolveParserNameColumn(mock, true)

	dataQuery := regexp.QuoteMeta(`
SELECT
    i.id,
    i.staging_filename AS name,
    COALESCE(i.parser_name, '') AS parser_name,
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
    i.doc_origin AS doc_origin
FROM kb.inputs i
 WHERE i.doc_origin = $1 AND LOWER(i.type) = LOWER($2) AND i.parse_state = 'parsed_success' AND COALESCE(i.file_name, '') ILIKE $3 ORDER BY i.create_time DESC NULLS LAST, i.id DESC LIMIT $4 OFFSET $5`)
	rows := sqlmock.NewRows([]string{
		"id", "name", "parser_name", "type", "user_id", "home_knowledge_store_id", "title", "doc_no", "processing_mode", "source", "file_name",
		"backup_filename", "result_filename", "publish_date", "authors", "owner",
		"status", "create_time", "modify_time", "public_info", "private_info", "doc_metadata",
		"notes", "error_msg", "doc_origin",
	}).AddRow(
		int64(101), "Report A", "mineru", "pdf", "user-alpha", int64(7), "Annual Report", nil, "auto", "upload", "/tmp/report-a.pdf",
		"/backup/report-a.pdf", "/result/report-a.json", time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC), "Alice", int64(7),
		`[
			{"operation":"parsing","status":"success"},
			{
				"operation":"doc_processing",
				"proc_status":"success",
				"processor_plan_facts":{"RequestedProcessors":["extract_metrics"]},
				"processor_plan_steps":[{"Name":"extract_metrics","Phase":"B","DependsOn":["chunking"],"Reason":"explicit_request"}],
				"processor_pipeline_binding":{"Source":"system_default","SelectedPipeline":"legacy_default"},
				"processor_pipeline_selection":{"PipelineName":"legacy_default","Reason":"system_default"},
				"processor_pipeline_spec":{"Name":"legacy_default","DisplayName":"Legacy Default","LegacyEquivalent":true}
			}
		]`, time.Date(2026, 3, 2, 12, 0, 0, 0, time.UTC), time.Date(2026, 3, 2, 12, 10, 0, 0, time.UTC),
		`{"visibility":"public"}`, `{"internal":"yes"}`, `{"foo":"bar"}`, "note", "", "remote",
	)
	mock.ExpectQuery(dataQuery).
		WithArgs("remote", "pdf", "%report%", 50, 0).
		WillReturnRows(rows)
	expectDocumentStores(mock, [2]int64{101, 7})

	e := echo.New()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/kb/inputs?doc_origin=remote&doc_type=pdf&parse_state=parsed_success&file_name=report&page=1&page_size=50", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	if err := ListInputs(c); err != nil {
		t.Fatalf("ListInputs returned error: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	var payload listInputsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if !payload.Status {
		t.Fatalf("expected status=true, got false")
	}
	if payload.Total != 1 {
		t.Fatalf("expected total=1, got %d", payload.Total)
	}
	if payload.PageSize != 50 {
		t.Fatalf("expected page_size=50, got %d", payload.PageSize)
	}
	if len(payload.Results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(payload.Results))
	}
	if payload.Results[0].DocOrigin != "remote" {
		t.Fatalf("expected remote doc, got %q", payload.Results[0].DocOrigin)
	}
	if payload.Results[0].ID != 101 {
		t.Fatalf("expected result id=101, got %d", payload.Results[0].ID)
	}
	if got, want := payload.Results[0].ProcessingMode, "auto"; got == nil || *got != want {
		t.Fatalf("processing_mode=%v want=%q", got, want)
	}
	if payload.Results[0].DocProcessingPlan == nil {
		t.Fatal("expected doc_processing_plan to be populated")
	}
	if got, want := payload.Results[0].DocProcessingPlan.PipelineSelection.PipelineName, "legacy_default"; got != want {
		t.Fatalf("doc_processing_plan.pipeline_selection.pipeline_name=%q want=%q", got, want)
	}
	if got, want := payload.Results[0].DocProcessingPlan.PipelineBinding.Source, "system_default"; got != want {
		t.Fatalf("doc_processing_plan.pipeline_binding.source=%q want=%q", got, want)
	}
	if got, want := len(payload.Results[0].DocProcessingPlan.PlanSteps), 1; got != want {
		t.Fatalf("doc_processing_plan.plan_steps len=%d want=%d", got, want)
	}
	if got, want := payload.Results[0].DocProcessingPlan.PipelineSpec.Name, "legacy_default"; got != want {
		t.Fatalf("doc_processing_plan.pipeline_spec.name=%q want=%q", got, want)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet db expectations: %v", err)
	}
}

func TestListInputsInvalidStartTime(t *testing.T) {
	e := echo.New()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/kb/inputs?start_time=bad-time", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	if err := ListInputs(c); err != nil {
		t.Fatalf("ListInputs returned error: %v", err)
	}
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rec.Code)
	}
}

func TestListInputsInvalidParseState(t *testing.T) {
	e := echo.New()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/kb/inputs?parse_state=unknown", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	if err := ListInputs(c); err != nil {
		t.Fatalf("ListInputs returned error: %v", err)
	}
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rec.Code)
	}
}

func TestListInputsCountQueryFailure(t *testing.T) {
	stubListInputsUser(t, &ApiTypes.UserInfo{UserId: "admin-1", Roles: []string{"admin"}})
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New failed: %v", err)
	}
	defer db.Close()

	oldDB := ApiTypes.ProjectDBHandle
	ApiTypes.ProjectDBHandle = db
	defer func() { ApiTypes.ProjectDBHandle = oldDB }()

	expectResolveInputTablePlural(mock)
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT COUNT(1) FROM kb.inputs i`)).
		WillReturnError(errors.New("count failed"))

	e := echo.New()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/kb/inputs", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	if err := ListInputs(c); err != nil {
		t.Fatalf("ListInputs returned error: %v", err)
	}
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d", rec.Code)
	}
}

func TestListInputsDataQueryFailure(t *testing.T) {
	stubListInputsUser(t, &ApiTypes.UserInfo{UserId: "admin-1", Roles: []string{"admin"}})
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New failed: %v", err)
	}
	defer db.Close()

	oldDB := ApiTypes.ProjectDBHandle
	ApiTypes.ProjectDBHandle = db
	defer func() { ApiTypes.ProjectDBHandle = oldDB }()

	expectResolveInputTablePlural(mock)
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT COUNT(1) FROM kb.inputs i`)).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(int64(1)))
	expectResolveNameColumnStaging(mock)
	expectResolveParserNameColumn(mock, true)

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT
    i.id,
    i.staging_filename AS name,
    COALESCE(i.parser_name, '') AS parser_name,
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
    i.doc_origin AS doc_origin
FROM kb.inputs i
 ORDER BY i.create_time DESC NULLS LAST, i.id DESC LIMIT $1 OFFSET $2`)).
		WithArgs(50, 0).
		WillReturnError(errors.New("data query failed"))

	e := echo.New()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/kb/inputs", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	if err := ListInputs(c); err != nil {
		t.Fatalf("ListInputs returned error: %v", err)
	}
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d", rec.Code)
	}
}

func TestListInputsPageSizeCap(t *testing.T) {
	stubListInputsUser(t, &ApiTypes.UserInfo{UserId: "admin-1", Roles: []string{"admin"}})
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New failed: %v", err)
	}
	defer db.Close()

	oldDB := ApiTypes.ProjectDBHandle
	ApiTypes.ProjectDBHandle = db
	defer func() { ApiTypes.ProjectDBHandle = oldDB }()

	expectResolveInputTablePlural(mock)
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT COUNT(1) FROM kb.inputs i`)).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(int64(0)))
	expectResolveNameColumnStaging(mock)
	expectResolveParserNameColumn(mock, true)
	mock.ExpectQuery(regexp.QuoteMeta(`ORDER BY i.create_time DESC NULLS LAST, i.id DESC LIMIT $1 OFFSET $2`)).
		WithArgs(1000, 0).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "name", "parser_name", "type", "user_id", "home_knowledge_store_id", "title", "doc_no", "processing_mode", "source", "file_name",
			"backup_filename", "result_filename", "publish_date", "authors", "owner",
			"status", "create_time", "modify_time", "public_info", "private_info", "doc_metadata",
			"notes", "error_msg", "doc_origin",
		}))

	e := echo.New()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/kb/inputs?page_size=9999", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	if err := ListInputs(c); err != nil {
		t.Fatalf("ListInputs returned error: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
}

func TestListInputsWithDateQueryParams(t *testing.T) {
	stubListInputsUser(t, &ApiTypes.UserInfo{UserId: "admin-1", Roles: []string{"admin"}})
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New failed: %v", err)
	}
	defer db.Close()

	oldDB := ApiTypes.ProjectDBHandle
	ApiTypes.ProjectDBHandle = db
	defer func() { ApiTypes.ProjectDBHandle = oldDB }()

	expectResolveInputTablePlural(mock)
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT COUNT(1) FROM kb.inputs i WHERE i.create_time >= $1 AND i.create_time <= $2`)).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(int64(0)))
	expectResolveNameColumnStaging(mock)
	expectResolveParserNameColumn(mock, true)
	mock.ExpectQuery(regexp.QuoteMeta(`ORDER BY i.create_time DESC NULLS LAST, i.id DESC LIMIT $3 OFFSET $4`)).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), 20, 20).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "name", "parser_name", "type", "title", "doc_no", "source", "file_name",
			"backup_filename", "result_filename", "publish_date", "authors", "owner",
			"status", "create_time", "modify_time", "public_info", "private_info", "doc_metadata",
			"notes", "error_msg", "doc_origin",
		}))

	e := echo.New()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/kb/inputs?start_time=2026-03-01&end_time=2026-03-31&page=2&page_size=20", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	if err := ListInputs(c); err != nil {
		t.Fatalf("ListInputs returned error: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
}

func TestListInputsExtendedQueryParams(t *testing.T) {
	stubListInputsUser(t, &ApiTypes.UserInfo{UserId: "admin-1", Roles: []string{"admin"}})
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New failed: %v", err)
	}
	defer db.Close()

	oldDB := ApiTypes.ProjectDBHandle
	ApiTypes.ProjectDBHandle = db
	defer func() { ApiTypes.ProjectDBHandle = oldDB }()

	expectResolveInputTablePlural(mock)
	expectResolveNameColumnStaging(mock)
	expectResolveParserNameColumn(mock, true)

	countQuery := regexp.QuoteMeta(`SELECT COUNT(1) FROM kb.inputs i WHERE i.id = $1 AND LOWER(i.type) = LOWER($2) AND COALESCE(i.title, '') ILIKE $3 AND COALESCE(i.doc_no, '') ILIKE $4 AND COALESCE(i.staging_filename, '') ILIKE $5 AND COALESCE(i.file_name, '') ILIKE $6 AND COALESCE(i.parser_name, '') ILIKE $7 AND EXISTS (
				SELECT 1 FROM kb.input_proc_status ps
				WHERE ps.record_id = i.id AND ps.processor = kb.canonical_op($8) AND ps.proc_status = LOWER($9)
			) AND i.create_time >= $10 AND i.create_time <= $11 AND i.modify_time >= $12 AND i.modify_time <= $13`)
	mock.ExpectQuery(countQuery).
		WithArgs(int64(84), "pdf", "%Title%", "%GB/T%", "%Input%", "%std%", "%mineru%", "extract_metadata", "success", sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(int64(1)))
	expectResolveNameColumnStaging(mock)
	expectResolveParserNameColumn(mock, true)

	dataQuery := regexp.QuoteMeta(`SELECT
    i.id,
    i.staging_filename AS name,
    COALESCE(i.parser_name, '') AS parser_name,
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
    i.doc_origin AS doc_origin
FROM kb.inputs i
 WHERE i.id = $1 AND LOWER(i.type) = LOWER($2) AND COALESCE(i.title, '') ILIKE $3 AND COALESCE(i.doc_no, '') ILIKE $4 AND COALESCE(i.staging_filename, '') ILIKE $5 AND COALESCE(i.file_name, '') ILIKE $6 AND COALESCE(i.parser_name, '') ILIKE $7 AND EXISTS (
				SELECT 1 FROM kb.input_proc_status ps
				WHERE ps.record_id = i.id AND ps.processor = kb.canonical_op($8) AND ps.proc_status = LOWER($9)
			) AND i.create_time >= $10 AND i.create_time <= $11 AND i.modify_time >= $12 AND i.modify_time <= $13 ORDER BY i.create_time DESC NULLS LAST, i.id DESC LIMIT $14 OFFSET $15`)
	rows := sqlmock.NewRows([]string{
		"id", "name", "parser_name", "type", "user_id", "home_knowledge_store_id", "title", "doc_no", "processing_mode", "source", "file_name",
		"backup_filename", "result_filename", "publish_date", "authors", "owner",
		"status", "create_time", "modify_time", "public_info", "private_info", "doc_metadata",
		"notes", "error_msg", "doc_origin",
	}).AddRow(
		int64(84), "Input #84", "mineru", "pdf", "user-alpha", int64(7), "Title", "GB/T 123", "pdf_parsing", "upload", "/tmp/std.pdf",
		"/backup/std.pdf", "/result/std.json", time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC), "Alice", int64(7),
		`[{"operation":"extract_metadata","proc_status":"success"}]`, time.Date(2026, 4, 10, 12, 0, 0, 0, time.UTC), time.Date(2026, 4, 11, 12, 0, 0, 0, time.UTC),
		`{"visibility":"public"}`, `{"internal":"yes"}`, `{"foo":"bar"}`, "note", "", "local",
	)
	mock.ExpectQuery(dataQuery).
		WithArgs(int64(84), "pdf", "%Title%", "%GB/T%", "%Input%", "%std%", "%mineru%", "extract_metadata", "success", sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), 50, 0).
		WillReturnRows(rows)
	expectDocumentStores(mock, [2]int64{84, 7})

	e := echo.New()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/kb/inputs?record_id=84&doc_type=pdf&title=Title&doc_no=GB%2FT&name=Input&file_name=std&parser_name=mineru&operation=extract_metadata&proc_status=success&create_start_time=2026-04-10&create_end_time=2026-04-11&modify_start_time=2026-04-11&modify_end_time=2026-04-12&page=1&page_size=50", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	if err := ListInputs(c); err != nil {
		t.Fatalf("ListInputs returned error: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet db expectations: %v", err)
	}
}

func TestBuildWhereClauseGoldMetrics(t *testing.T) {
	whereSQL, args, err := buildWhereClause(listInputsFilters{
		ParseState:       "all",
		HasGoldMetrics:   true,
		GoldSkillVersion: "1.2.0",
		GoldModelName:    "claude-opus-5-5",
	})
	if err != nil {
		t.Fatalf("buildWhereClause returned error: %v", err)
	}
	want := "EXISTS (SELECT 1 FROM testbed.metrics t WHERE t.input_record_id = i.id AND t.skill_version = $1 AND t.model_name = $2)"
	if !strings.Contains(whereSQL, want) {
		t.Fatalf("expected gold metrics filter in whereSQL, got: %s", whereSQL)
	}
	if len(args) != 2 || args[0] != "1.2.0" || args[1] != "claude-opus-5-5" {
		t.Fatalf("unexpected args: %v", args)
	}

	// Without a model, any model with the version qualifies.
	whereSQL, args, err = buildWhereClause(listInputsFilters{ParseState: "all", HasGoldMetrics: true, GoldSkillVersion: "1.2.0"})
	if err != nil {
		t.Fatalf("buildWhereClause returned error: %v", err)
	}
	if !strings.Contains(whereSQL, "t.skill_version = $1)") || strings.Contains(whereSQL, "t.model_name") || len(args) != 1 {
		t.Fatalf("unexpected version-only filter: %s %v", whereSQL, args)
	}
}

func TestPeakWaitingFilterIncludesAdmissionAndUnclosedCallHolds(t *testing.T) {
	where, _, err := buildWhereClause(listInputsFilters{PipelineFilter: "peak_waiting"})
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"i.pipeline_state = 'running'", "waiting for off-peak hours", "waiting for peak hours", "llm_hold", "llm_resume", "llm_hold_cancelled", "hold_id", "doc_process_runs", "SELECT r.llm_run_id FROM"} {
		if !strings.Contains(where, part) {
			t.Errorf("peak waiting filter missing %q: %s", part, where)
		}
	}
	// A hold inside a processor carries that processor's llm_run_id, not the pipeline's, so
	// holds since the record's latest run started match whatever their run_id.
	if strings.Contains(where, "h.run_id IS NULL AND") {
		t.Errorf("peak waiting filter matches holds by time only when run_id is NULL: %s", where)
	}
}

func setupListInputsSingleRowMock(t *testing.T) (sqlmock.Sqlmock, func()) {
	t.Helper()
	stubListInputsUser(t, &ApiTypes.UserInfo{UserId: "admin-1", Roles: []string{"admin"}})
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New failed: %v", err)
	}
	oldDB := ApiTypes.ProjectDBHandle
	ApiTypes.ProjectDBHandle = db

	expectResolveInputTablePlural(mock)
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT COUNT(1) FROM kb.inputs i`)).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(int64(1)))
	expectResolveNameColumnStaging(mock)
	expectResolveParserNameColumn(mock, true)
	dataQuery := regexp.QuoteMeta(`SELECT
    i.id,
    i.staging_filename AS name,
    COALESCE(i.parser_name, '') AS parser_name,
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
    i.doc_origin AS doc_origin
FROM kb.inputs i
 ORDER BY i.create_time DESC NULLS LAST, i.id DESC LIMIT $1 OFFSET $2`)
	rows := sqlmock.NewRows([]string{
		"id", "name", "parser_name", "type", "user_id", "home_knowledge_store_id", "title", "doc_no", "processing_mode", "source", "file_name",
		"backup_filename", "result_filename", "publish_date", "authors", "owner",
		"status", "create_time", "modify_time", "public_info", "private_info", "doc_metadata",
		"notes", "error_msg", "doc_origin",
	}).AddRow(
		int64(101), "Report A", "mineru", "pdf", "user-alpha", int64(7), "Annual Report", nil, "auto", "upload", "/tmp/report-a.pdf",
		"/backup/report-a.pdf", "/result/report-a.json", time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC), "Alice", int64(7),
		`[]`, time.Date(2026, 3, 2, 12, 0, 0, 0, time.UTC), time.Date(2026, 3, 2, 12, 10, 0, 0, time.UTC),
		`{}`, `{}`, `{}`, "note", "", "local",
	)
	mock.ExpectQuery(dataQuery).WithArgs(50, 0).WillReturnRows(rows)
	return mock, func() {
		ApiTypes.ProjectDBHandle = oldDB
		db.Close()
	}
}

func TestListInputsStoreMembershipsCanceledByCaller(t *testing.T) {
	mock, cleanup := setupListInputsSingleRowMock(t)
	defer cleanup()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	mock.ExpectQuery(`SELECT input_id, knowledge_store_id FROM kb\.knowledge_store_inputs`).
		WillReturnError(context.Canceled)

	e := echo.New()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/kb/inputs", nil).WithContext(ctx)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	if err := ListInputs(c); err != nil {
		t.Fatalf("ListInputs returned error: %v", err)
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("expected empty body on caller cancellation, got status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestListInputsStoreMembershipsErrorOnActiveRequest(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{name: "database error", err: errors.New("connection reset")},
		{name: "spurious canceled error on active request", err: context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mock, cleanup := setupListInputsSingleRowMock(t)
			defer cleanup()

			mock.ExpectQuery(`SELECT input_id, knowledge_store_id FROM kb\.knowledge_store_inputs`).
				WillReturnError(tc.err)

			e := echo.New()
			req := httptest.NewRequest(http.MethodGet, "/api/v1/kb/inputs", nil)
			rec := httptest.NewRecorder()
			c := e.NewContext(req, rec)

			if err := ListInputs(c); err != nil {
				t.Fatalf("ListInputs returned error: %v", err)
			}
			if rec.Code != http.StatusInternalServerError {
				t.Fatalf("expected 500, got %d body=%s", rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), "CWB_KB_016") {
				t.Fatalf("expected CWB_KB_016 error body, got %s", rec.Body.String())
			}
		})
	}
}

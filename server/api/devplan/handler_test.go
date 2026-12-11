package devplan

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/labstack/echo/v4"
)

var planCols = []string{
	"id", "name", "title", "subtitle", "plan_type", "category",
	"description", "priority", "source", "status", "semos_url",
	"creator", "created_at", "updated_at",
}

var activityCols = []string{
	"id", "dev_plan_id", "activity_type", "actor", "content", "changes", "created_at",
}

func TestListPlansWithFilters(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	now := time.Now().UTC()
	rows := sqlmock.NewRows(planCols).AddRow(
		1, "dev-plan-mod", "Development Plan", "Track planned work", "module", "research",
		"Full description", "high", "team", "design", "/development?view=research&child=research-dev-plans",
		"alice", now, now,
	)

	mock.ExpectQuery(`SELECT id, name, title, subtitle, plan_type, category, description, priority, source, status, semos_url, creator, created_at, updated_at FROM research\.dev_plans WHERE`).
		WithArgs("%plan%", "module", "design").
		WillReturnRows(rows)

	e := echo.New()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/research/dev-plans?q=plan&plan_type=module&status=design", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	if err := listWithDB(c, db); err != nil {
		t.Fatalf("listWithDB error: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var got []DevPlan
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(got) != 1 || got[0].Name != "dev-plan-mod" || got[0].PlanType != "module" || got[0].Status != "design" {
		t.Fatalf("unexpected result: %+v", got)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sqlmock expectations: %v", err)
	}
}

func TestCreatePlanRecordsActivity(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	now := time.Now().UTC()
	rows := sqlmock.NewRows(planCols).AddRow(
		5, "custom-plugin", "Custom Plugin", "Extensible plugin", "plugin", "platform",
		"Allows custom types", "high", "roadmap", "proposed", "https://semos.local/plugins",
		"bob", now, now,
	)

	mock.ExpectBegin()
	mock.ExpectQuery(`INSERT INTO research\.dev_plans`).
		WithArgs("custom-plugin", "Custom Plugin", "Extensible plugin", "plugin", "platform", "Allows custom types", "high", "roadmap", "proposed", "https://semos.local/plugins", "bob").
		WillReturnRows(rows)
	mock.ExpectExec(`INSERT INTO research\.dev_plan_activities`).
		WithArgs(int64(5), "bob", "Custom Plugin").
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	e := echo.New()
	body := `{"name":"custom-plugin","title":"Custom Plugin","subtitle":"Extensible plugin","plan_type":"plugin","category":"platform","description":"Allows custom types","priority":"high","source":"roadmap","status":"proposed","semos_url":"https://semos.local/plugins","creator":"Display Name Should Be Ignored"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/research/dev-plans", strings.NewReader(body))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	if err := createWithDB(c, db, "bob"); err != nil {
		t.Fatalf("createWithDB error: %v", err)
	}
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}

	var got DevPlan
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got.ID != 5 || got.Creator != "bob" || got.PlanType != "plugin" {
		t.Fatalf("unexpected created plan: %+v", got)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sqlmock expectations: %v", err)
	}
}

func TestUpdatePlanRecordsStatusChangeAndDelete(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	now := time.Now().UTC()
	existingRows := sqlmock.NewRows(planCols).AddRow(
		5, "custom-plugin", "Custom Plugin", "Extensible plugin", "plugin", "platform",
		"Allows custom types", "high", "roadmap", "proposed", "",
		"bob", now, now,
	)
	updatedRows := sqlmock.NewRows(planCols).AddRow(
		5, "custom-plugin", "Custom Plugin", "Extensible plugin", "plugin", "platform",
		"Allows custom types", "high", "roadmap", "implementation", "",
		"bob", now, now,
	)

	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT id, name, title, subtitle, plan_type, category, description, priority, source, status, semos_url, creator, created_at, updated_at\s+FROM research\.dev_plans\s+WHERE id = \$1`).
		WithArgs(int64(5)).
		WillReturnRows(existingRows)
	mock.ExpectQuery(`UPDATE research\.dev_plans`).
		WithArgs(int64(5), "custom-plugin", "Custom Plugin", "Extensible plugin", "plugin", "platform", "Allows custom types", "high", "roadmap", "implementation", "", "bob").
		WillReturnRows(updatedRows)
	mock.ExpectExec(`INSERT INTO research\.dev_plan_activities`).
		WithArgs(int64(5), "status_changed", "alice", `{"status":{"from":"proposed","to":"implementation"}}`).
		WillReturnResult(sqlmock.NewResult(2, 1))
	mock.ExpectCommit()

	e := echo.New()
	body := `{"name":"custom-plugin","title":"Custom Plugin","subtitle":"Extensible plugin","plan_type":"plugin","category":"platform","description":"Allows custom types","priority":"high","source":"roadmap","status":"implementation","semos_url":""}`
	req := httptest.NewRequest(http.MethodPut, "/api/v1/research/dev-plans/5", strings.NewReader(body))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)
	c.SetParamNames("id")
	c.SetParamValues("5")

	if err := updateWithDB(c, db, "alice"); err != nil {
		t.Fatalf("updateWithDB error: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	mock.ExpectExec(`DELETE FROM research\.dev_plans`).
		WithArgs(int64(5)).
		WillReturnResult(sqlmock.NewResult(0, 1))

	delReq := httptest.NewRequest(http.MethodDelete, "/api/v1/research/dev-plans/5", nil)
	delRec := httptest.NewRecorder()
	delCtx := e.NewContext(delReq, delRec)
	delCtx.SetParamNames("id")
	delCtx.SetParamValues("5")

	if err := deleteWithDB(delCtx, db); err != nil {
		t.Fatalf("deleteWithDB error: %v", err)
	}
	if delRec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", delRec.Code, delRec.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sqlmock expectations: %v", err)
	}
}

func TestCommentsAndActivities(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	now := time.Now().UTC()
	actRows := sqlmock.NewRows(activityCols).AddRow(
		11, 5, "comment", "alice", "Looks promising!", []byte(`{}`), now,
	)

	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE research\.dev_plans\s+SET updated_at = NOW\(\)\s+WHERE id = \$1`).
		WithArgs(int64(5)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(`INSERT INTO research\.dev_plan_activities`).
		WithArgs(int64(5), "alice", "Looks promising!").
		WillReturnRows(actRows)
	mock.ExpectCommit()

	e := echo.New()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/research/dev-plans/5/comments", strings.NewReader(`{"content":"Looks promising!"}`))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)
	c.SetParamNames("id")
	c.SetParamValues("5")

	if err := addCommentWithDB(c, db, "alice"); err != nil {
		t.Fatalf("addCommentWithDB error: %v", err)
	}
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}

	listRows := sqlmock.NewRows(activityCols).
		AddRow(11, 5, "comment", "alice", "Looks promising!", []byte(`{}`), now).
		AddRow(10, 5, "created", "bob", "Custom Plugin", []byte(`{}`), now)
	mock.ExpectQuery(`SELECT id, dev_plan_id, activity_type, actor, content, changes, created_at\s+FROM research\.dev_plan_activities`).
		WithArgs(int64(5)).
		WillReturnRows(listRows)

	listReq := httptest.NewRequest(http.MethodGet, "/api/v1/research/dev-plans/5/activities", nil)
	listRec := httptest.NewRecorder()
	listCtx := e.NewContext(listReq, listRec)
	listCtx.SetParamNames("id")
	listCtx.SetParamValues("5")

	if err := listActivitiesWithDB(listCtx, db); err != nil {
		t.Fatalf("listActivitiesWithDB error: %v", err)
	}
	if listRec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", listRec.Code, listRec.Body.String())
	}

	var acts []DevPlanActivity
	if err := json.Unmarshal(listRec.Body.Bytes(), &acts); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(acts) != 2 || acts[0].ActivityType != "comment" || acts[0].Content != "Looks promising!" {
		t.Fatalf("unexpected activities: %+v", acts)
	}

	mock.ExpectExec(`DELETE FROM research\.dev_plan_activities`).
		WithArgs(int64(11), int64(5)).
		WillReturnResult(sqlmock.NewResult(0, 1))

	delReq := httptest.NewRequest(http.MethodDelete, "/api/v1/research/dev-plans/5/activities/11", nil)
	delRec := httptest.NewRecorder()
	delCtx := e.NewContext(delReq, delRec)
	delCtx.SetParamNames("id", "activityId")
	delCtx.SetParamValues("5", "11")

	if err := deleteCommentWithDB(delCtx, db); err != nil {
		t.Fatalf("deleteCommentWithDB error: %v", err)
	}
	if delRec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", delRec.Code, delRec.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sqlmock expectations: %v", err)
	}
}

func TestValidationErrors(t *testing.T) {
	e := echo.New()

	// Missing name
	req := httptest.NewRequest(http.MethodPost, "/api/v1/research/dev-plans", strings.NewReader(`{"title":"No Name"}`))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)
	if err := createWithDB(c, nil, "alice"); err != nil {
		t.Fatalf("createWithDB error: %v", err)
	}
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing name, got %d", rec.Code)
	}

	// Empty comment
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/research/dev-plans/1/comments", strings.NewReader(`{"content":"   "}`))
	req2.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec2 := httptest.NewRecorder()
	c2 := e.NewContext(req2, rec2)
	c2.SetParamNames("id")
	c2.SetParamValues("1")
	if err := addCommentWithDB(c2, nil, "alice"); err != nil {
		t.Fatalf("addCommentWithDB error: %v", err)
	}
	if rec2.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty comment, got %d", rec2.Code)
	}
}

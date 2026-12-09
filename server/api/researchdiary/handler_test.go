package researchdiary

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

func TestListDiaries(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	now := time.Now().UTC()
	rows := sqlmock.NewRows([]string{"id", "user_id", "title", "summary", "keywords", "content", "created_at", "updated_at"}).
		AddRow(1, "alice", "Retrieval Notes", "Hybrid search findings", []byte(`["rag","bm25"]`), "# Notes\nDetails", now, now)

	mock.ExpectQuery(`SELECT id, user_id, title, summary, keywords, content, created_at, updated_at\s+FROM research\.research_diaries\s+WHERE`).
		WithArgs("%rag%").
		WillReturnRows(rows)

	e := echo.New()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/research/diaries?q=rag", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	if err := listWithDB(c, db); err != nil {
		t.Fatalf("listWithDB error: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var got []ResearchDiary
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(got) != 1 || got[0].Title != "Retrieval Notes" || got[0].UserID != "alice" || len(got[0].Keywords) != 2 {
		t.Fatalf("unexpected result: %+v", got)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sqlmock expectations: %v", err)
	}
}

func TestCreateDiary(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	now := time.Now().UTC()
	rows := sqlmock.NewRows([]string{"id", "user_id", "title", "summary", "keywords", "content", "created_at", "updated_at"}).
		AddRow(7, "bob", "New Experiment", "Test summary", []byte(`["eval","llm"]`), "Body", now, now)

	mock.ExpectQuery(`INSERT INTO research\.research_diaries`).
		WithArgs("bob", "New Experiment", "Test summary", `["eval","llm"]`, "Body").
		WillReturnRows(rows)

	e := echo.New()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/research/diaries", strings.NewReader(`{"title":"New Experiment","summary":"Test summary","keywords":["eval","llm","eval"],"content":"Body"}`))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	if err := createWithDB(c, db, "bob"); err != nil {
		t.Fatalf("createWithDB error: %v", err)
	}
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}

	var got ResearchDiary
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got.ID != 7 || got.UserID != "bob" || got.Title != "New Experiment" {
		t.Fatalf("unexpected created diary: %+v", got)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sqlmock expectations: %v", err)
	}
}

func TestUpdateAndDeleteDiary(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	now := time.Now().UTC()
	rows := sqlmock.NewRows([]string{"id", "user_id", "title", "summary", "keywords", "content", "created_at", "updated_at"}).
		AddRow(7, "bob", "Updated Title", "Updated summary", []byte(`["eval"]`), "Updated body", now, now)

	mock.ExpectQuery(`UPDATE research\.research_diaries`).
		WithArgs(int64(7), "Updated Title", "Updated summary", `["eval"]`, "Updated body").
		WillReturnRows(rows)

	e := echo.New()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/research/diaries/7", strings.NewReader(`{"title":"Updated Title","summary":"Updated summary","keywords":["eval"],"content":"Updated body"}`))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)
	c.SetParamNames("id")
	c.SetParamValues("7")

	if err := updateWithDB(c, db); err != nil {
		t.Fatalf("updateWithDB error: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	mock.ExpectExec(`DELETE FROM research\.research_diaries`).
		WithArgs(int64(7)).
		WillReturnResult(sqlmock.NewResult(0, 1))

	delReq := httptest.NewRequest(http.MethodDelete, "/api/v1/research/diaries/7", nil)
	delRec := httptest.NewRecorder()
	delCtx := e.NewContext(delReq, delRec)
	delCtx.SetParamNames("id")
	delCtx.SetParamValues("7")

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

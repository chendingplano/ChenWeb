package researchdiary

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/labstack/echo/v4"
)

var diaryColumns = []string{
	"id", "user_id", "title", "summary", "keywords", "topics", "content",
	"diary_type", "action", "status", "document_id", "created_at", "updated_at",
}

func TestListDiaries(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	now := time.Now().UTC()
	rows := sqlmock.NewRows(diaryColumns).
		AddRow(1, "alice", "Retrieval Notes", "Hybrid search findings", []byte(`["rag","bm25"]`), []byte(`[{"term_id":"topic:demo:1","label":"Hybrid Search","status":"approved"}]`), "# Notes\nDetails", "diary", "to-read", "", "20261211-01-diary", now, now)

	mock.ExpectQuery(`SELECT id, user_id, title, summary, keywords, topics, content, diary_type, action, COALESCE\(status, ''\), document_id, created_at, updated_at\s+FROM research\.agent_docs\s+WHERE`).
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
	if len(got) != 1 || got[0].Title != "Retrieval Notes" || got[0].DiaryType != "diary" || got[0].Action != "to-read" || got[0].DocumentID != "20261211-01-diary" {
		t.Fatalf("unexpected result: %+v", got)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sqlmock expectations: %v", err)
	}
}

// expectTopicLinkSync expects the agent_doc topic link sync for a doc whose
// topics are all active canonical topics with no existing links, then the commit.
func expectTopicLinkSync(mock sqlmock.Sqlmock, docID string, termIDs ...string) {
	for _, id := range termIDs {
		mock.ExpectQuery(`SELECT target_term_id\s+FROM kb\.ontology_term_redirects`).
			WillReturnRows(sqlmock.NewRows([]string{"target_term_id"}))
		mock.ExpectQuery(`SELECT status FROM kb\.ontology_terms_current`).
			WithArgs("demo", id, "topic").
			WillReturnRows(sqlmock.NewRows([]string{"status"}).AddRow("approved"))
	}
	mock.ExpectQuery(`SELECT tenant_id, canonical_topic_id FROM kb\.topic_artifact_links`).
		WithArgs("agent_doc", docID).
		WillReturnRows(sqlmock.NewRows([]string{"tenant_id", "canonical_topic_id"}))
	for _, id := range termIDs {
		mock.ExpectExec(`INSERT INTO kb\.topic_artifact_links`).
			WithArgs("demo", id, "agent_doc", docID, sqlmock.AnyArg()).
			WillReturnResult(sqlmock.NewResult(0, 1))
	}
	if len(termIDs) > 0 {
		mock.ExpectExec(`DELETE FROM kb\.topic_artifact_counts`).WillReturnResult(sqlmock.NewResult(0, 0))
		mock.ExpectExec(`INSERT INTO kb\.topic_artifact_counts`).WillReturnResult(sqlmock.NewResult(0, int64(len(termIDs))))
	}
	mock.ExpectCommit()
}

func TestCreateDiary(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	now := time.Now().UTC()
	rows := sqlmock.NewRows(diaryColumns).
		AddRow(7, "bob", "New Experiment", "Test summary", []byte(`["eval","llm"]`), []byte(`[]`), "Body", "rqmt", "review-later", "", "20261211-01-rqmt", now, now)

	mock.ExpectBegin()
	mock.ExpectQuery(`INSERT INTO research\.agent_docs`).
		WithArgs("bob", "New Experiment", "Test summary", `["eval","llm"]`, `[]`, "Body", "rqmt", "review-later", "20261211-01-rqmt", "").
		WillReturnRows(rows)
	expectTopicLinkSync(mock, "7")

	e := echo.New()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/research/diaries", strings.NewReader(`{"title":"New Experiment","summary":"Test summary","keywords":["eval","llm","eval"],"content":"Body","diary_type":"rqmt","action":"review-later","document_id":"20261211-01-rqmt"}`))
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
	if got.ID != 7 || got.DiaryType != "rqmt" || got.Action != "review-later" || got.DocumentID != "20261211-01-rqmt" {
		t.Fatalf("unexpected created diary: %+v", got)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sqlmock expectations: %v", err)
	}
}

func TestCreateDiaryDuplicateDocID(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	mock.ExpectBegin()
	mock.ExpectQuery(`INSERT INTO research\.agent_docs`).
		WillReturnError(errors.New(`pq: duplicate key value violates unique constraint "idx_research_diaries_document_id_unique"`))

	e := echo.New()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/research/diaries", strings.NewReader(`{"title":"Dup","diary_type":"diary","action":"none","document_id":"20261211-01-diary"}`))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	if err := createWithDB(c, db, "bob"); err != nil {
		t.Fatalf("createWithDB error: %v", err)
	}
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestUpdateAndDeleteDiary(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	now := time.Now().UTC()
	rows := sqlmock.NewRows(diaryColumns).
		AddRow(7, "bob", "Updated Title", "Updated summary", []byte(`["eval"]`), []byte(`[]`), "Updated body", "design", "put-on-hold", "", "20261211-02-design", now, now)

	mock.ExpectBegin()
	mock.ExpectQuery(`UPDATE research\.agent_docs`).
		WithArgs(int64(7), "Updated Title", "Updated summary", `["eval"]`, `[]`, "Updated body", "design", "put-on-hold", "20261211-02-design", "").
		WillReturnRows(rows)
	expectTopicLinkSync(mock, "7")

	e := echo.New()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/research/diaries/7", strings.NewReader(`{"title":"Updated Title","summary":"Updated summary","keywords":["eval"],"content":"Updated body","diary_type":"design","action":"put-on-hold","document_id":"20261211-02-design"}`))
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

	mock.ExpectBegin()
	mock.ExpectExec(`DELETE FROM research\.agent_docs`).
		WithArgs(int64(7)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	expectTopicLinkSync(mock, "7")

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

func TestNextDocumentID(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	rows := sqlmock.NewRows([]string{"document_id"}).
		AddRow("20261211-01-diary").
		AddRow("20261211-03-diary")

	mock.ExpectQuery(`SELECT document_id\s+FROM research\.agent_docs`).
		WithArgs("20261211-%-diary", int64(0)).
		WillReturnRows(rows)

	e := echo.New()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/research/diaries/next-doc-id?date=20261211&type_code=diary", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	if err := nextDocumentIDWithDB(c, db); err != nil {
		t.Fatalf("nextDocumentIDWithDB error: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var got NextDocumentIDResult
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got.Seq != "02" || got.DocumentID != "20261211-02-diary" {
		t.Fatalf("expected 20261211-02-diary, got %+v", got)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sqlmock expectations: %v", err)
	}
}

func TestListAndCreateTypesAndActions(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	typeRows := sqlmock.NewRows([]string{"code", "label", "sort_order"}).
		AddRow("diary", "Diary", 1).
		AddRow("rqmt", "Requirement", 2)
	mock.ExpectQuery(`SELECT code, label, sort_order\s+FROM research\.agent_doc_types`).
		WillReturnRows(typeRows)

	e := echo.New()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/research/diaries/types", nil)
	rec := httptest.NewRecorder()
	if err := listTypesWithDB(e.NewContext(req, rec), db); err != nil {
		t.Fatalf("listTypesWithDB: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	createTypeRow := sqlmock.NewRows([]string{"code", "label", "sort_order"}).
		AddRow("rfc", "RFC", 100)
	mock.ExpectQuery(`INSERT INTO research\.agent_doc_types`).
		WithArgs("rfc", "RFC").
		WillReturnRows(createTypeRow)

	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/research/diaries/types", strings.NewReader(`{"label":"RFC","code":"rfc"}`))
	req2.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec2 := httptest.NewRecorder()
	if err := createTypeWithDB(e.NewContext(req2, rec2), db); err != nil {
		t.Fatalf("createTypeWithDB: %v", err)
	}
	if rec2.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec2.Code, rec2.Body.String())
	}

	createActionRow := sqlmock.NewRows([]string{"code", "label", "sort_order"}).
		AddRow("follow-up", "follow-up", 100)
	mock.ExpectQuery(`INSERT INTO research\.agent_doc_actions`).
		WithArgs("follow-up", "follow-up").
		WillReturnRows(createActionRow)

	req3 := httptest.NewRequest(http.MethodPost, "/api/v1/research/diaries/actions", strings.NewReader(`{"label":"follow-up"}`))
	req3.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec3 := httptest.NewRecorder()
	if err := createActionWithDB(e.NewContext(req3, rec3), db); err != nil {
		t.Fatalf("createActionWithDB: %v", err)
	}
	if rec3.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec3.Code, rec3.Body.String())
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sqlmock expectations: %v", err)
	}
}

func TestListWithDBMultiWordQuery(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	now := time.Now().UTC()
	rows := sqlmock.NewRows(diaryColumns).
		AddRow(10, "cding", "Ontology - Topics", "Summary", []byte(`["ontology","topics"]`), []byte(`[]`), "Content", "rqmt", "none", "", "20261211-01-rqmt", now, now)

	mock.ExpectQuery(`WHERE \(title ILIKE \$1 AND title ILIKE \$2\)`).
		WithArgs("%topics%", "%ontology%").
		WillReturnRows(rows)

	e := echo.New()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/research/diaries?q=topics+ontology", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	if err := listWithDB(c, db); err != nil {
		t.Fatalf("listWithDB error: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sqlmock expectations: %v", err)
	}
}

func TestCreateDiaryProposesMissingCanonicalTopics(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	origFn := ensureCanonicalTopicFn
	defer func() { ensureCanonicalTopicFn = origFn }()

	var proposedLabels []string
	ensureCanonicalTopicFn = func(_ context.Context, _ *sql.DB, tenantID, actor, label, _ string) (DiaryTopic, error) {
		proposedLabels = append(proposedLabels, label)
		return DiaryTopic{
			TermID: "topic:" + tenantID + ":99",
			Label:  label,
			Status: "proposed",
		}, nil
	}

	expectedTopicsJSON := `[{"term_id":"topic:demo:1","label":"Hybrid Search","status":"approved"},{"term_id":"topic:demo:99","label":"New Topic","status":"proposed"}]`
	now := time.Now().UTC()
	rows := sqlmock.NewRows(diaryColumns).
		AddRow(8, "bob", "Topic Doc", "Summary", []byte(`[]`), []byte(expectedTopicsJSON), "Body", "diary", "none", "", "20261215-01-diary", now, now)

	mock.ExpectBegin()
	mock.ExpectQuery(`INSERT INTO research\.agent_docs`).
		WithArgs("bob", "Topic Doc", "Summary", `[]`, expectedTopicsJSON, "Body", "diary", "none", "20261215-01-diary", "").
		WillReturnRows(rows)
	// Both topics, including the newly proposed one, become agent_doc links.
	expectTopicLinkSync(mock, "8", "topic:demo:1", "topic:demo:99")

	e := echo.New()
	payload := `{"title":"Topic Doc","summary":"Summary","topics":[{"term_id":"topic:demo:1","label":"Hybrid Search","status":"approved"},{"label":"New Topic"}],"content":"Body","diary_type":"diary","action":"none","document_id":"20261215-01-diary"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/research/diaries", strings.NewReader(payload))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	if err := createWithDB(c, db, "bob"); err != nil {
		t.Fatalf("createWithDB error: %v", err)
	}
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	if len(proposedLabels) != 1 || proposedLabels[0] != "New Topic" {
		t.Fatalf("expected New Topic to be proposed, got %v", proposedLabels)
	}

	var got ResearchDiary
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(got.Topics) != 2 || got.Topics[1].TermID != "topic:demo:99" || got.Topics[1].Status != "proposed" {
		t.Fatalf("unexpected topics: %+v", got.Topics)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sqlmock expectations: %v", err)
	}
}

func TestGetByDocumentID(t *testing.T) {
	now := time.Now().UTC()
	run := func(t *testing.T, docID string, setup func(sqlmock.Sqlmock)) (*httptest.ResponseRecorder, sqlmock.Sqlmock) {
		t.Helper()
		db, mock, err := sqlmock.New()
		if err != nil {
			t.Fatalf("sqlmock.New: %v", err)
		}
		t.Cleanup(func() { db.Close() })
		if setup != nil {
			setup(mock)
		}
		e := echo.New()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/research/diaries/by-document-id/x", nil)
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)
		c.SetParamNames("documentId")
		c.SetParamValues(docID)
		if err := getByDocumentIDWithDB(c, db); err != nil {
			t.Fatalf("getByDocumentIDWithDB: %v", err)
		}
		return rec, mock
	}
	const query = `SELECT id, user_id, title, summary, keywords, topics, content, diary_type, action, COALESCE\(status, ''\), document_id, created_at, updated_at\s+FROM research\.agent_docs\s+WHERE document_id = \$1`

	t.Run("found", func(t *testing.T) {
		rec, mock := run(t, "20261125-01-devdoc", func(mock sqlmock.Sqlmock) {
			mock.ExpectQuery(query).WithArgs("20261125-01-devdoc").
				WillReturnRows(sqlmock.NewRows(diaryColumns).AddRow(7, "", "Chat page tabs", "s", []byte(`[]`), []byte(`[]`), "body", "devdoc", "none", "", "20261125-01-devdoc", now, now))
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
		}
		var got ResearchDiary
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.ID != 7 || got.DocumentID != "20261125-01-devdoc" {
			t.Fatalf("unexpected body %s (err %v)", rec.Body.String(), err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("not found", func(t *testing.T) {
		rec, _ := run(t, "20990101-01-devdoc", func(mock sqlmock.Sqlmock) {
			mock.ExpectQuery(query).WithArgs("20990101-01-devdoc").WillReturnRows(sqlmock.NewRows(diaryColumns))
		})
		if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "20990101-01-devdoc") {
			t.Fatalf("expected 404 naming the ID, got %d: %s", rec.Code, rec.Body.String())
		}
	})

	for _, bad := range []string{"../x", "", "2026-x", "20261125-01-", "20261125-1-devdoc"} {
		t.Run("malformed "+bad, func(t *testing.T) {
			rec, mock := run(t, bad, nil)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected 400, got %d", rec.Code)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatalf("no query expected: %v", err)
			}
		})
	}
}

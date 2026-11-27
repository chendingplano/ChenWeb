package kbhandler

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/labstack/echo/v4"
)

func newInputStoresContext(t *testing.T, id, body string) (echo.Context, *httptest.ResponseRecorder) {
	t.Helper()
	e := echo.New()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/kb/inputs/"+id+"/stores", strings.NewReader(body))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)
	c.SetPath("/api/v1/kb/inputs/:id/stores")
	c.SetParamNames("id")
	c.SetParamValues(id)
	return c, rec
}

func useMockProjectDB(t *testing.T) sqlmock.Sqlmock {
	t.Helper()
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	old := ApiTypes.ProjectDBHandle
	ApiTypes.ProjectDBHandle = db
	t.Cleanup(func() {
		ApiTypes.ProjectDBHandle = old
		_ = db.Close()
	})
	return mock
}

var homeStoreQuery = regexp.QuoteMeta(`SELECT home_knowledge_store_id FROM kb.inputs WHERE id = $1`)

func TestUpdateInputStoresAddsAndRemovesStores(t *testing.T) {
	stubStoreUser(t, "user-alpha", "k_engineer")
	mock := useMockProjectDB(t)
	mock.ExpectQuery(homeStoreQuery).WithArgs(int64(41)).WillReturnRows(sqlmock.NewRows([]string{"home"}).AddRow(int64(3)))
	expectDocumentStores(mock, [2]int64{41, 3}, [2]int64{41, 5})
	expectStoreAccess(mock, storeAccessRows().
		AddRow(int64(8), "Customer A", "active", "", []byte(`["k_engineer"]`)).
		AddRow(int64(5), "Old project", "active", "", []byte(`["k_engineer"]`)))
	mock.ExpectBegin()
	mock.ExpectExec(`DELETE FROM kb\.knowledge_store_inputs WHERE input_id = \$1 AND knowledge_store_id = ANY\(\$2\)`).
		WithArgs(int64(41), sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`INSERT INTO kb\.knowledge_store_inputs`).
		WithArgs(sqlmock.AnyArg(), int64(41), "user-alpha").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	c, rec := newInputStoresContext(t, "41", `{"knowledge_store_ids":[3,8]}`)
	if err := UpdateInputStores(c); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"knowledge_store_ids":[3,8]`) {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateInputStoresKeepsTheHomeStore(t *testing.T) {
	stubStoreUser(t, "user-alpha", "k_engineer")
	mock := useMockProjectDB(t)
	mock.ExpectQuery(homeStoreQuery).WithArgs(int64(41)).WillReturnRows(sqlmock.NewRows([]string{"home"}).AddRow(int64(3)))

	c, rec := newInputStoresContext(t, "41", `{"knowledge_store_ids":[8]}`)
	if err := UpdateInputStores(c); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "home store 3") {
		t.Fatalf("status %d body %s, want 400 about the home store", rec.Code, rec.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateKnowledgeStoreAccessRoleNeedsAdministrator(t *testing.T) {
	stubStoreUser(t, "user-alpha", "k_engineer")
	mock := useMockProjectDB(t)

	c, rec := newKnowledgeStoreIDContext(t, http.MethodPut, "7", `{"access_role":["k_engineer"]}`)
	if err := UpdateKnowledgeStore(c); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status %d body %s, want 403", rec.Code, rec.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestBackfillStoreAccessRolesFillsUnsetLists(t *testing.T) {
	mock := useMockProjectDB(t)
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE kb.knowledge_stores SET access_role = $1::jsonb, modify_time = NOW() WHERE access_role IS NULL`)).
		WithArgs(`["admin","guest"]`).WillReturnResult(sqlmock.NewResult(0, 2))

	filled, err := BackfillStoreAccessRoles(t.Context(), ApiTypes.ProjectDBHandle, []string{"admin", "guest"})
	if err != nil || filled != 2 {
		t.Fatalf("filled = %d err = %v", filled, err)
	}
}

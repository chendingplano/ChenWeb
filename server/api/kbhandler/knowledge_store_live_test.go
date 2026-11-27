package kbhandler

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/labstack/echo/v4"
)

// Live checks of the knowledge store handlers against a real database. They run
// only when KNOWLEDGE_STORE_LIVE_DSN is set (credentials through PGUSER and
// PGPASSWORD, never in the DSN), and delete what they create. Point it only at a
// disposable copy, never at a database that a running server uses.
func openKnowledgeStoreLiveDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("KNOWLEDGE_STORE_LIVE_DSN")
	if dsn == "" {
		t.Skip("KNOWLEDGE_STORE_LIVE_DSN is not set")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatalf("open live database: %v", err)
	}
	if err := db.Ping(); err != nil {
		t.Fatalf("ping live database: %v", err)
	}
	old := ApiTypes.ProjectDBHandle
	ApiTypes.ProjectDBHandle = db
	t.Cleanup(func() {
		ApiTypes.ProjectDBHandle = old
		_ = db.Close()
	})
	return db
}

func liveJSON(t *testing.T, rec *httptest.ResponseRecorder, wantStatus int, out any) {
	t.Helper()
	if rec.Code != wantStatus {
		t.Fatalf("status %d, want %d; body %s", rec.Code, wantStatus, rec.Body.String())
	}
	if out != nil {
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			t.Fatalf("decode %s: %v", rec.Body.String(), err)
		}
	}
}

// liveCreateStore creates a store and registers its removal, documents first.
func liveCreateStore(t *testing.T, db *sql.DB, body string) knowledgeStoreRecord {
	t.Helper()
	c, rec := newKnowledgeStoreContext(t, http.MethodPost, "/api/v1/kb/stores", body)
	if err := CreateKnowledgeStore(c); err != nil {
		t.Fatalf("create store: %v", err)
	}
	var created knowledgeStoreDetailResponse
	liveJSON(t, rec, http.StatusOK, &created)
	id := created.Record.ID
	t.Cleanup(func() {
		_, _ = db.Exec(`DELETE FROM kb.inputs WHERE home_knowledge_store_id = $1`, id)
		_, _ = db.Exec(`DELETE FROM kb.knowledge_stores WHERE id = $1`, id)
	})
	return created.Record
}

// liveUpload uploads one file with the given form fields and returns the response.
func liveUpload(t *testing.T, fields map[string]string, fileName, content string, wantStatus int) uploadInputsResponse {
	t.Helper()
	t.Setenv("UPLOAD_FILE_STAGING_DIR", t.TempDir())
	if fields["type"] == "" {
		fields["type"] = "pdf"
	}
	if fields["parser_name"] == "" {
		fields["parser_name"] = "docling"
	}
	body, contentType := buildUploadMultipartBody(t, fields, map[string]string{fileName: content})
	c, rec := newUploadInputsContext(t, body, contentType)
	if err := UploadInputs(c); err != nil {
		t.Fatalf("upload: %v", err)
	}
	var resp uploadInputsResponse
	if wantStatus == http.StatusOK {
		liveJSON(t, rec, wantStatus, &resp)
	} else {
		liveJSON(t, rec, wantStatus, nil)
	}
	return resp
}

func liveListInputs(t *testing.T, query string) []map[string]any {
	t.Helper()
	e := echo.New()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/kb/inputs?"+query, nil)
	rec := httptest.NewRecorder()
	if err := ListInputs(e.NewContext(req, rec)); err != nil {
		t.Fatalf("list inputs: %v", err)
	}
	var resp struct {
		Results []map[string]any `json:"results"`
	}
	liveJSON(t, rec, http.StatusOK, &resp)
	return resp.Results
}

func TestKnowledgeStoreLiveNames(t *testing.T) {
	db := openKnowledgeStoreLiveDB(t)
	stubUploadUser(t, "live-test-user")
	stamp := strconv.FormatInt(time.Now().UnixNano(), 10)

	store := liveCreateStore(t, db, `{"name":"live store `+stamp+`","description":"first","store_type":"test","sources":["a"]}`)
	if store.Name != "live store "+stamp || store.Description == nil || *store.Description != "first" || len(store.Sources) != 1 {
		t.Fatalf("created store = %+v", store)
	}

	c, rec := newKnowledgeStoreIDContext(t, http.MethodPut, strconv.FormatInt(store.ID, 10), `{"description":"second","sync_mode":"auto"}`)
	if err := UpdateKnowledgeStore(c); err != nil {
		t.Fatalf("update store: %v", err)
	}
	var updated knowledgeStoreDetailResponse
	liveJSON(t, rec, http.StatusOK, &updated)
	if updated.Record.Description == nil || *updated.Record.Description != "second" || updated.Record.SyncMode == nil || *updated.Record.SyncMode != "auto" {
		t.Fatalf("updated store = %+v", updated.Record)
	}

	c, rec = newKnowledgeStoreContext(t, http.MethodGet, "/api/v1/kb/stores", "")
	if err := ListKnowledgeStores(c); err != nil {
		t.Fatalf("list stores: %v", err)
	}
	var listed listKnowledgeStoresResponse
	liveJSON(t, rec, http.StatusOK, &listed)
	found := false
	for _, s := range listed.Results {
		found = found || s.ID == store.ID
	}
	if !found {
		t.Fatalf("store %d not listed", store.ID)
	}

	resp := liveUpload(t, map[string]string{"knowledge_store_id": strconv.FormatInt(store.ID, 10)}, "live-"+stamp+".pdf", "live content "+stamp, http.StatusOK)
	if len(resp.IDs) != 1 {
		t.Fatalf("upload ids = %v", resp.IDs)
	}
	rows := liveListInputs(t, fmt.Sprintf("knowledge_store_id=%d", store.ID))
	if len(rows) != 1 || int64(rows[0]["id"].(float64)) != resp.IDs[0] || int64(rows[0]["home_knowledge_store_id"].(float64)) != store.ID {
		t.Fatalf("inputs in store = %v", rows)
	}

	c, rec = newKnowledgeStoreIDContext(t, http.MethodDelete, strconv.FormatInt(store.ID, 10), "")
	if err := DeleteKnowledgeStore(c); err != nil {
		t.Fatalf("delete store: %v", err)
	}
	if rec.Code == http.StatusOK {
		t.Fatalf("deleting a store that holds documents succeeded")
	}
}

package kbhandler

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/labstack/echo/v4"
	"github.com/lib/pq"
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
	stubStoreUser(t, "live-test-user", "admin")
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

	resp := liveUpload(t, map[string]string{"knowledge_store_ids": strconv.FormatInt(store.ID, 10)}, "live-"+stamp+".pdf", "live content "+stamp, http.StatusOK)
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

// TestKnowledgeStoreLiveMembership uploads into two stores, repeats the upload into one of
// them, lists by membership and changes the document's stores (openspec
// knowledge-store-membership).
func TestKnowledgeStoreLiveMembership(t *testing.T) {
	db := openKnowledgeStoreLiveDB(t)
	stubStoreUser(t, "live-test-user", "admin")
	stamp := strconv.FormatInt(time.Now().UnixNano(), 10)

	subject := "live subject " + stamp
	a := liveCreateStore(t, db, `{"name":"live A `+stamp+`","subject":"`+subject+`","access_role":["admin"]}`)
	b := liveCreateStore(t, db, `{"name":"live B `+stamp+`","subject":"  LIVE subject `+stamp+` ","access_role":["admin"]}`)
	if b.Subject == nil || *b.Subject != "LIVE subject "+stamp || !b.Accessible {
		t.Fatalf("store B = %+v", b)
	}
	// Documents whose home is B are removed before B itself.
	t.Cleanup(func() {
		_, _ = db.Exec(`DELETE FROM kb.inputs WHERE home_knowledge_store_id = ANY($1)`, pqInt64s(a.ID, b.ID))
	})

	ids := fmt.Sprintf("%d,%d", a.ID, b.ID)
	content := "live membership content " + stamp
	first := liveUpload(t, map[string]string{"knowledge_store_ids": ids}, "m-"+stamp+".pdf", content, http.StatusOK)
	if len(first.IDs) != 1 || len(first.JoinedIDs) != 0 {
		t.Fatalf("first upload = %+v", first)
	}
	doc := first.IDs[0]
	var home int64
	if err := db.QueryRow(`SELECT home_knowledge_store_id FROM kb.inputs WHERE id = $1`, doc).Scan(&home); err != nil || home != a.ID {
		t.Fatalf("home store = %d err = %v, want %d", home, err, a.ID)
	}

	again := liveUpload(t, map[string]string{"knowledge_store_ids": strconv.FormatInt(b.ID, 10)}, "copy-"+stamp+".pdf", content, http.StatusOK)
	if len(again.IDs) != 0 || len(again.JoinedIDs) != 1 || again.JoinedIDs[0] != doc {
		t.Fatalf("repeat upload = %+v, want joined %d", again, doc)
	}

	rows := liveListInputs(t, fmt.Sprintf("knowledge_store_id=%d", b.ID))
	if len(rows) != 1 || int64(rows[0]["id"].(float64)) != doc || len(rows[0]["knowledge_store_ids"].([]any)) != 2 {
		t.Fatalf("documents in B = %v", rows)
	}

	c, rec := newInputStoresContext(t, strconv.FormatInt(doc, 10), fmt.Sprintf(`{"knowledge_store_ids":[%d]}`, a.ID))
	if err := UpdateInputStores(c); err != nil {
		t.Fatal(err)
	}
	liveJSON(t, rec, http.StatusOK, nil)
	if rows := liveListInputs(t, fmt.Sprintf("knowledge_store_id=%d", b.ID)); len(rows) != 0 {
		t.Fatalf("document still in B after removal: %v", rows)
	}
	c, rec = newInputStoresContext(t, strconv.FormatInt(doc, 10), fmt.Sprintf(`{"knowledge_store_ids":[%d]}`, b.ID))
	if err := UpdateInputStores(c); err != nil {
		t.Fatal(err)
	}
	liveJSON(t, rec, http.StatusBadRequest, nil)

	got, err := resolveSearchStores(t.Context(), db, &ApiTypes.UserInfo{UserId: "live-test-user", Roles: []string{"admin"}}, nil, []string{subject}, nil)
	if err != nil || len(got) != 2 {
		t.Fatalf("subject stores = %v err = %v, want stores %d and %d", got, err, a.ID, b.ID)
	}

	stubStoreUser(t, "live-guest", "guest")
	liveUpload(t, map[string]string{"knowledge_store_ids": strconv.FormatInt(a.ID, 10)}, "g-"+stamp+".pdf", "guest "+stamp, http.StatusForbidden)
}

// TestKnowledgeStoreLiveSearchScope searches one existing store by keyword and checks that every
// result belongs to it, through both the artifact and the metric search.
func TestKnowledgeStoreLiveSearchScope(t *testing.T) {
	db := openKnowledgeStoreLiveDB(t)
	t.Setenv("SEARCH_SEMANTIC_ENABLED", "false")
	t.Setenv("SEARCH_QUERY_KEYWORDS", "off")
	stubStoreUser(t, "live-test-user", "admin")
	if _, err := BackfillStoreAccessRoles(t.Context(), db, []string{"admin"}); err != nil {
		t.Fatal(err)
	}

	var store int64
	var word string
	err := db.QueryRow(`
SELECT m.knowledge_store_id, split_part(btrim(sa.primary_label), ' ', 1)
FROM kb.search_artifacts sa JOIN kb.knowledge_store_inputs m ON m.input_id = sa.input_record_id
JOIN kb.knowledge_stores s ON s.id = m.knowledge_store_id AND s.status = 'active' AND s.access_role ? 'admin'
WHERE sa.artifact_type = 'metric' AND length(btrim(sa.primary_label)) > 3
ORDER BY (SELECT count(*) FROM kb.knowledge_store_inputs x WHERE x.knowledge_store_id = m.knowledge_store_id), sa.artifact_id
LIMIT 1`).Scan(&store, &word)
	if err != nil {
		t.Skipf("no store with metric pieces to search: %v", err)
	}

	for _, route := range []struct {
		name string
		call func(echo.Context) error
	}{{"all", SearchAllArtifacts}, {"metrics", SearchMetrics}} {
		e := echo.New()
		q := url.Values{"q": {word}, "knowledge_store_ids": {strconv.FormatInt(store, 10)}}
		req := httptest.NewRequest(http.MethodGet, "/api/v1/kb/search?"+q.Encode(), nil)
		rec := httptest.NewRecorder()
		if err := route.call(e.NewContext(req, rec)); err != nil {
			t.Fatalf("%s: %v", route.name, err)
		}
		var resp struct {
			Results []struct {
				InputRecordID     int64   `json:"input_record_id"`
				KnowledgeStoreIDs []int64 `json:"knowledge_store_ids"`
			} `json:"results"`
		}
		liveJSON(t, rec, http.StatusOK, &resp)
		if len(resp.Results) == 0 {
			t.Fatalf("%s: no results for %q in store %d", route.name, word, store)
		}
		for _, r := range resp.Results {
			if len(r.KnowledgeStoreIDs) != 1 || r.KnowledgeStoreIDs[0] != store {
				t.Fatalf("%s: result of document %d carries stores %v, want only %d", route.name, r.InputRecordID, r.KnowledgeStoreIDs, store)
			}
		}
		t.Logf("%s: %d results for %q in store %d", route.name, len(resp.Results), word, store)
	}
}

func pqInt64s(ids ...int64) any { return pq.Array(ids) }

func TestKnowledgeStoreLiveObjectSourceMembership(t *testing.T) {
	db := openKnowledgeStoreLiveDB(t)
	stubStoreUser(t, "live-test-user", "admin")
	stamp := strconv.FormatInt(time.Now().UnixNano(), 10)
	a := liveCreateStore(t, db, `{"name":"object A `+stamp+`","access_role":["admin"]}`)
	b := liveCreateStore(t, db, `{"name":"object B `+stamp+`","access_role":["admin"]}`)
	objectID := "live_object_" + stamp
	var nodeID int64
	if err := db.QueryRow(`INSERT INTO kb.object_nodes(object_id,canonical_name) VALUES($1,'Shared pump') RETURNING id`, objectID).Scan(&nodeID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = db.Exec(`DELETE FROM kb.object_nodes WHERE id=$1`, nodeID) })
	for _, store := range []int64{a.ID, b.ID} {
		uploaded := liveUpload(t, map[string]string{"knowledge_store_ids": strconv.FormatInt(store, 10)}, "object-"+stamp+".pdf", fmt.Sprintf("object source %s %d", stamp, store), http.StatusOK)
		if len(uploaded.IDs) != 1 {
			t.Fatalf("upload=%+v", uploaded)
		}
		docID := uploaded.IDs[0]
		if _, err := db.Exec(`INSERT INTO kb.artifact_objects(input_record_id,source_record_id,artifact_type,artifact_id,object_id,object_name) VALUES($1,$1,'metric',$2,$3,'Shared pump')`, docID, fmt.Sprintf("%v_live", docID), objectID); err != nil {
			t.Fatal(err)
		}
	}
	for _, stores := range [][]int64{{a.ID}, {b.ID}, {a.ID, b.ID}} {
		rows, err := searchObjectNodes(t.Context(), db, objectSearchRequest{RecordID: nodeID, StoreIDs: stores}, 50, 0)
		if err != nil || len(rows) != 1 {
			t.Fatalf("stores=%v rows=%v err=%v", stores, rows, err)
		}
		memberships, err := objectResultStores(t.Context(), db, "object_nodes", []int64{nodeID}, stores)
		if err != nil || len(memberships[nodeID]) != len(stores) {
			t.Fatalf("memberships=%v err=%v", memberships, err)
		}
	}
	rows, err := searchObjectNodes(t.Context(), db, objectSearchRequest{RecordID: nodeID, StoreIDs: []int64{-1}}, 50, 0)
	if err != nil || len(rows) != 0 {
		t.Fatalf("unrelated store: rows=%v err=%v", rows, err)
	}
}

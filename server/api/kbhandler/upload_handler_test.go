package kbhandler

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/labstack/echo/v4"
)

func newUploadInputsContext(t *testing.T, body *bytes.Buffer, contentType string) (echo.Context, *httptest.ResponseRecorder) {
	t.Helper()
	e := echo.New()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/kb/inputs/upload", body)
	req.Header.Set(echo.HeaderContentType, contentType)
	rec := httptest.NewRecorder()
	return e.NewContext(req, rec), rec
}

// stubUploadUser makes IsAuthenticated return a user with the given ID;
// UploadInputs takes kb.inputs.user_id from the session, not the form.
func stubUploadUser(t *testing.T, userID string) {
	t.Helper()
	oldAuth := EchoFactory.DefaultAuthenticator
	EchoFactory.DefaultAuthenticator = func(ApiTypes.RequestContext) (*ApiTypes.UserInfo, error) {
		return &ApiTypes.UserInfo{UserId: userID}, nil
	}
	t.Cleanup(func() { EchoFactory.DefaultAuthenticator = oldAuth })
}

func buildUploadMultipartBody(t *testing.T, fields map[string]string, files map[string]string) (*bytes.Buffer, string) {
	t.Helper()
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)

	for key, value := range fields {
		if err := writer.WriteField(key, value); err != nil {
			t.Fatalf("WriteField(%s): %v", key, err)
		}
	}

	for name, content := range files {
		part, err := writer.CreateFormFile("files", name)
		if err != nil {
			t.Fatalf("CreateFormFile(%s): %v", name, err)
		}
		if _, err := part.Write([]byte(content)); err != nil {
			t.Fatalf("write file content: %v", err)
		}
	}

	if err := writer.Close(); err != nil {
		t.Fatalf("writer.Close: %v", err)
	}
	return body, writer.FormDataContentType()
}

func TestUploadInputsSuccess(t *testing.T) {
	stubStoreUser(t, "user-alpha", "k_engineer")
	stagingDir := t.TempDir()
	oldStagingDir := os.Getenv("UPLOAD_FILE_STAGING_DIR")
	t.Setenv("UPLOAD_FILE_STAGING_DIR", stagingDir)
	defer os.Setenv("UPLOAD_FILE_STAGING_DIR", oldStagingDir)

	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New failed: %v", err)
	}
	defer db.Close()

	oldDB := ApiTypes.ProjectDBHandle
	ApiTypes.ProjectDBHandle = db
	defer func() { ApiTypes.ProjectDBHandle = oldDB }()

	expectResolveInputTablePlural(mock)
	expectStoreAccess(mock, storeAccessRows().AddRow(int64(7), "Standards", "active", "", []byte(`["k_engineer"]`)))
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT id FROM kb\.inputs\s+WHERE md5 = \$1`).
		WithArgs("5eb63bbbe01eeed093cb22bb8f5acdc3").
		WillReturnRows(sqlmock.NewRows([]string{"id"}))

	insertQuery := regexp.QuoteMeta(`INSERT INTO kb.inputs (
    user_id,
    home_knowledge_store_id,
    requested_pipeline,
    processing_mode,
    type,
    title,
    doc_no,
    authors,
    public_info,
    private_info,
    notes,
    parser_name,
    staging_filename,
    file_name,
    md5,
    status
) VALUES (
    $1,
    $2,
    $3,
    $4,
    $5,
    $6,
    $7,
    $8::jsonb,
    $9::jsonb,
    $10,
    $11,
    $12,
    $13,
    $14,
    $15,
    '[]'::jsonb
)
RETURNING id`)
	mock.ExpectQuery(insertQuery).
		WithArgs(
			"user-alpha",
			int64(7),
			"narrative_default",
			"auto",
			"pdf",
			"Doc Title",
			"DOC-42",
			"Alice;Bob",
			`"public text"`,
			`"private text"`,
			"note body",
			"docling",
			"sample.pdf",
			sqlmock.AnyArg(),
			"5eb63bbbe01eeed093cb22bb8f5acdc3",
		).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(int64(81)))
	mock.ExpectExec(`INSERT INTO kb\.knowledge_store_inputs`).
		WithArgs(sqlmock.AnyArg(), int64(81), "user-alpha").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	body, contentType := buildUploadMultipartBody(t, map[string]string{
		"type":                "pdf",
		"title":               "Doc Title",
		"doc_no":              "DOC-42",
		"authors":             "Alice;Bob",
		"public_info":         "public text",
		"private_info":        "private text",
		"notes":               "note body",
		"parser_name":         "docling",
		"knowledge_store_ids": "7",
		"processing_mode":     "auto",
		"requested_pipeline":  "narrative_default",
	}, map[string]string{
		"sample.pdf": "hello world",
	})

	c, rec := newUploadInputsContext(t, body, contentType)
	if err := UploadInputs(c); err != nil {
		t.Fatalf("UploadInputs returned error: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d, body=%s", rec.Code, rec.Body.String())
	}

	var payload uploadInputsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !payload.Status || payload.Count != 1 || len(payload.IDs) != 1 || payload.IDs[0] != 81 {
		t.Fatalf("unexpected payload: %+v", payload)
	}

	if _, err := os.Stat(stagingDir + "/sample.pdf"); err != nil {
		t.Fatalf("expected staged file to exist: %v", err)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet db expectations: %v", err)
	}
}

func TestUploadInputsRequiresKnowledgeStore(t *testing.T) {
	stubUploadUser(t, "user-alpha")
	t.Setenv("UPLOAD_FILE_STAGING_DIR", t.TempDir())

	body, contentType := buildUploadMultipartBody(t, map[string]string{
		"type":        "pdf",
		"parser_name": "docling",
	}, map[string]string{
		"sample.pdf": "hello world",
	})

	c, rec := newUploadInputsContext(t, body, contentType)
	if err := UploadInputs(c); err != nil {
		t.Fatalf("UploadInputs returned error: %v", err)
	}
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d, body=%s", rec.Code, rec.Body.String())
	}
}

func TestUploadInputsRejectsSentinelUserID(t *testing.T) {
	t.Setenv("UPLOAD_FILE_STAGING_DIR", t.TempDir())
	stubUploadUser(t, "-")

	body, contentType := buildUploadMultipartBody(t, map[string]string{
		"type":               "pdf",
		"parser_name":        "docling",
		"knowledge_store_id": "7",
	}, map[string]string{
		"sample.pdf": "hello world",
	})

	c, rec := newUploadInputsContext(t, body, contentType)
	if err := UploadInputs(c); err != nil {
		t.Fatalf("UploadInputs returned error: %v", err)
	}
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for sentinel user ID \"-\", got %d, body=%s", rec.Code, rec.Body.String())
	}
}

func TestUploadInputsRequiresStagingDir(t *testing.T) {
	stubUploadUser(t, "user-alpha")
	oldStagingDir, had := os.LookupEnv("UPLOAD_FILE_STAGING_DIR")
	if had {
		defer os.Setenv("UPLOAD_FILE_STAGING_DIR", oldStagingDir)
	} else {
		defer os.Unsetenv("UPLOAD_FILE_STAGING_DIR")
	}
	_ = os.Unsetenv("UPLOAD_FILE_STAGING_DIR")

	body, contentType := buildUploadMultipartBody(t, map[string]string{
		"type":               "pdf",
		"parser_name":        "docling",
		"knowledge_store_id": "7",
	}, map[string]string{
		"sample.pdf": "hello world",
	})

	c, rec := newUploadInputsContext(t, body, contentType)
	if err := UploadInputs(c); err != nil {
		t.Fatalf("UploadInputs returned error: %v", err)
	}
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d, body=%s", rec.Code, rec.Body.String())
	}
}

func TestUploadInputsJoinsExistingDocumentWithSameContent(t *testing.T) {
	stubStoreUser(t, "user-alpha", "k_engineer")
	t.Setenv("UPLOAD_FILE_STAGING_DIR", t.TempDir())
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New failed: %v", err)
	}
	defer db.Close()
	oldDB := ApiTypes.ProjectDBHandle
	ApiTypes.ProjectDBHandle = db
	defer func() { ApiTypes.ProjectDBHandle = oldDB }()

	expectResolveInputTablePlural(mock)
	expectStoreAccess(mock, storeAccessRows().
		AddRow(int64(7), "Standards", "active", "", []byte(`["k_engineer"]`)).
		AddRow(int64(8), "Customer A", "active", "", []byte(`["k_engineer"]`)))
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT id FROM kb\.inputs\s+WHERE md5 = \$1`).
		WithArgs("5eb63bbbe01eeed093cb22bb8f5acdc3").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(int64(41)))
	mock.ExpectExec(`INSERT INTO kb\.knowledge_store_inputs`).
		WithArgs(sqlmock.AnyArg(), int64(41), "user-alpha").
		WillReturnResult(sqlmock.NewResult(0, 2))
	mock.ExpectCommit()

	body, contentType := buildUploadMultipartBody(t, map[string]string{
		"type": "pdf", "parser_name": "docling", "knowledge_store_ids": "8,7",
	}, map[string]string{"sample.pdf": "hello world"})
	c, rec := newUploadInputsContext(t, body, contentType)
	if err := UploadInputs(c); err != nil {
		t.Fatalf("UploadInputs returned error: %v", err)
	}
	var payload uploadInputsResponse
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &payload) != nil {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
	if len(payload.IDs) != 0 || len(payload.JoinedIDs) != 1 || payload.JoinedIDs[0] != 41 {
		t.Fatalf("payload = %+v, want joined 41 and no new document", payload)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("expectations: %v", err)
	}
}

func TestUploadInputsRefusesStoreTheUserMayNotUse(t *testing.T) {
	stubStoreUser(t, "user-alpha", "guest")
	t.Setenv("UPLOAD_FILE_STAGING_DIR", t.TempDir())
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New failed: %v", err)
	}
	defer db.Close()
	oldDB := ApiTypes.ProjectDBHandle
	ApiTypes.ProjectDBHandle = db
	defer func() { ApiTypes.ProjectDBHandle = oldDB }()

	expectResolveInputTablePlural(mock)
	expectStoreAccess(mock, storeAccessRows().
		AddRow(int64(7), "Standards", "active", "", []byte(`["guest"]`)).
		AddRow(int64(9), "Customer B", "active", "", []byte(`["admin"]`)))

	body, contentType := buildUploadMultipartBody(t, map[string]string{
		"type": "pdf", "parser_name": "docling", "knowledge_store_ids": "7,9",
	}, map[string]string{"sample.pdf": "hello world"})
	c, rec := newUploadInputsContext(t, body, contentType)
	if err := UploadInputs(c); err != nil {
		t.Fatalf("UploadInputs returned error: %v", err)
	}
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "knowledge store 9") {
		t.Fatalf("status %d body %s, want 403 naming store 9", rec.Code, rec.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("expectations: %v", err)
	}
}

func TestUploadInputsDuplicateImageCreatesDuplicatedRecord(t *testing.T) {
	stubStoreUser(t, "user-alpha", "k_engineer")
	stagingDir := t.TempDir()
	t.Setenv("UPLOAD_FILE_STAGING_DIR", stagingDir)

	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New failed: %v", err)
	}
	defer db.Close()

	oldDB := ApiTypes.ProjectDBHandle
	ApiTypes.ProjectDBHandle = db
	defer func() { ApiTypes.ProjectDBHandle = oldDB }()

	expectResolveInputTablePlural(mock)
	expectStoreAccess(mock, storeAccessRows().AddRow(int64(7), "Standards", "active", "", []byte(`["k_engineer"]`)))
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT id FROM kb\.inputs\s+WHERE md5 = \$1`).
		WithArgs("5eb63bbbe01eeed093cb22bb8f5acdc3").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(int64(831)))
	mock.ExpectQuery(`INSERT INTO kb\.inputs`).
		WithArgs(
			"user-alpha",
			int64(7),
			nil,
			"auto_offpeak",
			"image",
			nil,
			nil,
			nil,
			nil,
			nil,
			nil,
			"opendata",
			"photo.jpg",
			sqlmock.AnyArg(),
			"5eb63bbbe01eeed093cb22bb8f5acdc3",
		).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(int64(832)))
	mock.ExpectQuery(`SELECT result_filename, file_name, doc_metadata::text\s+FROM kb\.inputs\s+WHERE id = \$1 AND parse_state = 'parsed_success'`).
		WithArgs(int64(831)).
		WillReturnRows(sqlmock.NewRows([]string{"result_filename", "file_name", "doc_metadata"}).
			AddRow("/artifacts/0/831/result.json", "/artifacts/0/831/photo.jpg", `{"image_description":"a cat"}`))
	mock.ExpectExec(`UPDATE kb\.inputs SET\s+status = \$1::jsonb,\s+parser_name = 'image',\s+result_filename = \$2,\s+file_name = \$3,\s+doc_metadata = COALESCE\(doc_metadata, '\{\}'::jsonb\) \|\| COALESCE\(\$4::jsonb, '\{\}'::jsonb\),\s+modify_time = NOW\(\)\s+WHERE id = \$5`).
		WithArgs(sqlmock.AnyArg(), "/artifacts/0/831/result.json", "/artifacts/0/831/photo.jpg", `{"image_description":"a cat"}`, int64(832)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`INSERT INTO kb\.knowledge_store_inputs`).
		WithArgs(sqlmock.AnyArg(), int64(832), "user-alpha").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	body, contentType := buildUploadMultipartBody(t, map[string]string{
		"type":                "image",
		"parser_name":         "opendata",
		"knowledge_store_ids": "7",
		"processing_mode":     "auto_offpeak",
	}, map[string]string{
		"photo.jpg": "hello world",
	})

	c, rec := newUploadInputsContext(t, body, contentType)
	if err := UploadInputs(c); err != nil {
		t.Fatalf("UploadInputs returned error: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d, body=%s", rec.Code, rec.Body.String())
	}

	var payload uploadInputsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !payload.Status || payload.Count != 1 || len(payload.IDs) != 1 || payload.IDs[0] != 832 || len(payload.JoinedIDs) != 0 {
		t.Fatalf("unexpected payload: %+v", payload)
	}
	if _, err := os.Stat(stagingDir + "/photo.jpg"); !os.IsNotExist(err) {
		t.Fatalf("expected duplicate staged file to be removed, stat err=%v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet db expectations: %v", err)
	}
}

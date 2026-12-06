package kbhandler

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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

func TestStageUploadFileStaysOutOfWatcherUntilPublished(t *testing.T) {
	stagingDir := t.TempDir()
	body, contentType := buildUploadMultipartBody(t, nil, map[string]string{
		"sample.pdf": "hello world",
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/kb/inputs/upload", body)
	req.Header.Set(echo.HeaderContentType, contentType)
	if err := req.ParseMultipartForm(1 << 20); err != nil {
		t.Fatalf("ParseMultipartForm: %v", err)
	}

	stagedPath, stageName, _, err := stageUploadFile(stagingDir, req.MultipartForm.File["files"][0])
	if err != nil {
		t.Fatalf("stageUploadFile: %v", err)
	}
	if filepath.Dir(stagedPath) == stagingDir {
		t.Fatalf("staged path %q must stay outside the watched directory until publish", stagedPath)
	}
	if stageName != "sample.pdf" {
		t.Fatalf("stage name = %q, want final filename sample.pdf", stageName)
	}
	if filepath.Base(stagedPath) != stageName {
		t.Fatalf("staged basename = %q, want original filename %q", filepath.Base(stagedPath), stageName)
	}
	if _, err := os.Stat(filepath.Join(stagingDir, stageName)); !os.IsNotExist(err) {
		t.Fatalf("final staged path must not exist before publish, stat err = %v", err)
	}
	if err := publishStagedUpload(stagedUploadFile{
		pendingPath: stagedPath,
		finalPath:   filepath.Join(stagingDir, stageName),
	}); err != nil {
		t.Fatalf("publishStagedUpload: %v", err)
	}
	if _, err := os.Stat(filepath.Join(stagingDir, stageName)); err != nil {
		t.Fatalf("expected final staged file after publish: %v", err)
	}
	if _, err := os.Stat(stagedPath); !os.IsNotExist(err) {
		t.Fatalf("hidden file should be gone after publish, stat err = %v", err)
	}
}

func TestUploadInputsImageKeepsStagingPathUntilWatcherIngests(t *testing.T) {
	stubStoreUser(t, "user-alpha", "k_engineer")
	stagingDir := t.TempDir()
	artifactDir := t.TempDir()
	configDir := t.TempDir()
	t.Setenv("UPLOAD_FILE_STAGING_DIR", stagingDir)
	t.Setenv("ARTIFACT_DIR", artifactDir)
	t.Setenv("IMAGE_DESCRIPTION_MODEL_NAME", "vision-fixture")
	t.Setenv("IMAGE_DESCRIPTION_REASONING", "off")
	t.Setenv("PROMPT_DIR", configDir)
	t.Setenv("IMAGE_DESCRIPTION_PROMPT", "prompt-test-v1.md")
	if err := os.WriteFile(filepath.Join(configDir, "prompt-test-v1.md"), []byte("Describe in {language}."), 0600); err != nil {
		t.Fatal(err)
	}

	vision := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{
			map[string]any{"message": map[string]any{"content": "A room."}, "finish_reason": "stop"},
		}})
	}))
	defer vision.Close()
	modelFile := fmt.Sprintf("[vision-fixture]\nmodel_type='llm'\nmodel_name='fixture-vision'\napi_key='test-only'\nbase_url='%s'\ntimeout_sec=5\n", vision.URL)
	modelPath := filepath.Join(configDir, "models.toml")
	if err := os.WriteFile(modelPath, []byte(modelFile), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MODEL_DEF_FILE", modelPath)

	projectDB, projectMock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New project DB: %v", err)
	}
	defer projectDB.Close()
	oldProjectDB := ApiTypes.ProjectDBHandle
	ApiTypes.ProjectDBHandle = projectDB
	defer func() { ApiTypes.ProjectDBHandle = oldProjectDB }()

	sharedDB, sharedMock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New shared DB: %v", err)
	}
	defer sharedDB.Close()
	oldSharedDB := ApiTypes.SharedDBHandle
	ApiTypes.SharedDBHandle = sharedDB
	defer func() { ApiTypes.SharedDBHandle = oldSharedDB }()

	imageBytes := []byte("\x89PNG\r\n\x1a\nimage")
	imageMD5 := md5.Sum(imageBytes)
	md5Hex := hex.EncodeToString(imageMD5[:])
	expectResolveInputTablePlural(projectMock)
	expectStoreAccess(projectMock, storeAccessRows().AddRow(int64(7), "Standards", "active", "", []byte(`["k_engineer"]`)))
	projectMock.ExpectBegin()
	projectMock.ExpectQuery(`SELECT id FROM kb\.inputs\s+WHERE md5 = \$1`).
		WithArgs(md5Hex).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	projectMock.ExpectQuery(`INSERT INTO kb\.inputs`).
		WithArgs("user-alpha", int64(7), nil, "auto", "image", nil, nil, nil, nil, nil, nil,
			"opendata", "photo.png", filepath.Join(stagingDir, "photo.png"), md5Hex).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(int64(81)))
	sharedMock.ExpectBegin()
	sharedMock.ExpectQuery("SELECT next_id, start_id").WithArgs("llm_run_id").
		WillReturnRows(sqlmock.NewRows([]string{"next_id", "start_id", "max_id", "allocate_size", "allow_reuse"}).AddRow(900, 1, 9999, 100, false))
	sharedMock.ExpectExec("UPDATE shared.id_mgr").
		WithArgs(int64(1000), sqlmock.AnyArg(), "llm_run_id").
		WillReturnResult(sqlmock.NewResult(0, 1))
	sharedMock.ExpectCommit()
	projectMock.ExpectExec(`UPDATE kb\.inputs SET\s+doc_metadata = COALESCE\(doc_metadata, '\{\}'::jsonb\) \|\| \$1::jsonb,\s+result_filename = \$2, parser_name = 'image',\s+status =`).
		WithArgs(sqlmock.AnyArg(), filepath.Join(artifactDir, "0", "81", "photo_image.json"), int64(81)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	projectMock.ExpectExec(`INSERT INTO kb\.knowledge_store_inputs`).
		WithArgs(sqlmock.AnyArg(), int64(81), "user-alpha").
		WillReturnResult(sqlmock.NewResult(0, 1))
	projectMock.ExpectCommit()

	body, contentType := buildUploadMultipartBody(t, map[string]string{
		"type": "image", "parser_name": "opendata", "knowledge_store_ids": "7",
	}, map[string]string{"photo.png": string(imageBytes)})
	c, rec := newUploadInputsContext(t, body, contentType)
	if err := UploadInputs(c); err != nil {
		t.Fatalf("UploadInputs returned error: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d, body=%s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(stagingDir, "photo.png")); err != nil {
		t.Fatalf("expected published source file: %v", err)
	}
	if err := projectMock.ExpectationsWereMet(); err != nil {
		t.Fatalf("project DB expectations: %v", err)
	}
	if err := sharedMock.ExpectationsWereMet(); err != nil {
		t.Fatalf("shared DB expectations: %v", err)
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

func TestUploadTypstPublishesAfterStaging(t *testing.T) {
	stubStoreUser(t, "user-alpha", "k_engineer")
	dir := t.TempDir()
	t.Setenv("UPLOAD_FILE_STAGING_DIR", dir)
	artifacts := t.TempDir()
	t.Setenv("ARTIFACT_DIR", artifacts)
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	oldDB := ApiTypes.ProjectDBHandle
	ApiTypes.ProjectDBHandle = db
	defer func() { ApiTypes.ProjectDBHandle = oldDB }()
	expectResolveInputTablePlural(mock)
	expectStoreAccess(mock, storeAccessRows().AddRow(int64(7), "Standards", "active", "", []byte(`["k_engineer"]`)))
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT id FROM kb\.inputs\s+WHERE md5 = \$1`).WithArgs("5eb63bbbe01eeed093cb22bb8f5acdc3").WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectQuery(`(?s)INSERT INTO kb\.inputs.*RETURNING id`).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(int64(81)))
	mock.ExpectExec(`INSERT INTO kb\.knowledge_store_inputs`).WithArgs(sqlmock.AnyArg(), int64(81), "user-alpha").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	oldPublish := publishTypstConversion
	defer func() { publishTypstConversion = oldPublish }()
	calls := 0
	publishTypstConversion = func(_ context.Context, payload []byte) error {
		calls++
		if _, err := os.Stat(filepath.Join(dir, "sample.typ")); err != nil {
			t.Fatalf("file not published before event: %v", err)
		}
		data, err := os.ReadFile(filepath.Join(artifacts, "0", "81", "sample.typ"))
		if err != nil || string(data) != "hello world" {
			t.Fatalf("artifact source=%q, err=%v", data, err)
		}
		var event map[string]any
		if err := json.Unmarshal(payload, &event); err != nil {
			t.Fatal(err)
		}
		if event["type"] != "typst" || event["record_id"] != float64(81) || event["user_id"] != "user-alpha" {
			t.Fatalf("event = %s", payload)
		}
		return nil
	}
	body, contentType := buildUploadMultipartBody(t, map[string]string{"type": "typst", "parser_name": "mineru", "knowledge_store_ids": "7", "processing_mode": "auto"}, map[string]string{"sample.typ": "hello world"})
	c, res := newUploadInputsContext(t, body, contentType)
	if err := UploadInputs(c); err != nil {
		t.Fatal(err)
	}
	if res.Code != http.StatusOK || calls != 1 {
		t.Fatalf("status=%d calls=%d body=%s", res.Code, calls, res.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

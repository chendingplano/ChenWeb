package docreviews

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	docprocessing "github.com/chendingplano/deepdoc/server/api/doc-processing"
)

// connectTestDB opens a test PostgreSQL connection or skips the test.
func connectTestDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("TEST_DB_DSN")
	if dsn == "" {
		dsn = os.Getenv("DATABASE_URL")
	}
	if dsn == "" {
		dsn = "postgres://localhost:5432/deepdoc?sslmode=disable"
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Skipf("No test database available: %v", err)
	}
	if err := db.PingContext(context.Background()); err != nil {
		db.Close()
		t.Skipf("Test database not reachable: %v", err)
	}
	return db
}

// ensureTables creates the minimal schema needed for controller tests if it
// doesn't already exist. This avoids requiring migration state for tests.
func ensureTables(t *testing.T, db *sql.DB) {
	t.Helper()
	stmts := []string{
		`CREATE SCHEMA IF NOT EXISTS kb`,
		`CREATE TABLE IF NOT EXISTS kb.inputs (
			id BIGSERIAL PRIMARY KEY,
			title TEXT DEFAULT ''
		)`,
		`CREATE TABLE IF NOT EXISTS kb.doc_review_requests (
			id BIGSERIAL PRIMARY KEY,
			input_record_id BIGINT NOT NULL,
			review_depth INT NOT NULL DEFAULT 1,
			tier TEXT NOT NULL DEFAULT '',
			aspects JSONB DEFAULT '[]',
			reference_docs JSONB DEFAULT '[]',
			notes TEXT DEFAULT '',
			model_overrides JSONB DEFAULT '{}',
			requester_name TEXT DEFAULT '',
			requester_id BIGINT DEFAULT 0,
			report_template TEXT DEFAULT '',
			doc_template TEXT DEFAULT '',
			status TEXT NOT NULL DEFAULT 'accepted',
			create_time TIMESTAMPTZ DEFAULT NOW()
		)`,
		`ALTER TABLE kb.doc_review_requests
			ADD COLUMN IF NOT EXISTS review_depth INT NOT NULL DEFAULT 1`,
		`ALTER TABLE kb.doc_review_requests
			DROP CONSTRAINT IF EXISTS chk_doc_review_requests_review_depth`,
		`ALTER TABLE kb.doc_review_requests
			ADD CONSTRAINT chk_doc_review_requests_review_depth
			CHECK (review_depth BETWEEN 1 AND 3)`,
		`CREATE TABLE IF NOT EXISTS kb.doc_review_runs (
			id BIGSERIAL PRIMARY KEY,
			request_id BIGINT NOT NULL,
			input_record_id BIGINT NOT NULL,
			run_number INT NOT NULL DEFAULT 1,
			aspects JSONB NOT NULL DEFAULT '[]',
			model_overrides JSONB,
			notes TEXT,
			status TEXT NOT NULL DEFAULT 'pending',
			created_by TEXT,
			create_time TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			start_time TIMESTAMPTZ,
			end_time TIMESTAMPTZ,
			error_message TEXT
		)`,
		`ALTER TABLE kb.doc_review_runs ADD COLUMN IF NOT EXISTS llm_run_id BIGINT`,
		`ALTER TABLE kb.doc_review_runs ADD COLUMN IF NOT EXISTS user_id TEXT`,
		`CREATE TABLE IF NOT EXISTS kb.doc_review_findings (
			id BIGSERIAL PRIMARY KEY,
			input_record_id BIGINT NOT NULL DEFAULT 0,
			run_id BIGINT NOT NULL DEFAULT 0,
			pass TEXT NOT NULL DEFAULT '',
			aspect TEXT NOT NULL DEFAULT '',
			severity TEXT NOT NULL DEFAULT 'medium',
			finding_type TEXT NOT NULL DEFAULT '',
			title TEXT NOT NULL DEFAULT '',
			description TEXT DEFAULT '',
			evidence TEXT DEFAULT '',
			location TEXT DEFAULT '',
			suggestion TEXT DEFAULT '',
			confidence DOUBLE PRECISION DEFAULT 0,
			metadata JSONB DEFAULT '{}',
			review_status TEXT DEFAULT 'pending',
			reviewed_by TEXT DEFAULT ''
		)`,
		`CREATE TABLE IF NOT EXISTS kb.doc_review_status (
			id BIGSERIAL PRIMARY KEY,
			request_id BIGINT NOT NULL,
			input_record_id BIGINT NOT NULL,
			run_id BIGINT NOT NULL,
			aspect TEXT NOT NULL,
			pass TEXT,
			status TEXT NOT NULL DEFAULT 'pending',
			progress DOUBLE PRECISION NOT NULL DEFAULT 0,
			finding_count INT NOT NULL DEFAULT 0,
			error_message TEXT,
			start_time TIMESTAMPTZ,
			end_time TIMESTAMPTZ,
			create_time TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			modify_time TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			UNIQUE (run_id, aspect)
		)`,
		`CREATE TABLE IF NOT EXISTS kb.doc_review_reports (
			id BIGSERIAL PRIMARY KEY,
			request_id BIGINT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS kb.doc_review_logs (
			id BIGSERIAL PRIMARY KEY,
			input_record_id BIGINT NOT NULL,
			run_id BIGINT NOT NULL,
			pass TEXT NOT NULL DEFAULT '',
			aspect TEXT NOT NULL DEFAULT '',
			unit_type TEXT NOT NULL DEFAULT '',
			unit_key TEXT NOT NULL DEFAULT '',
			unit_location JSONB DEFAULT '{}'::jsonb,
			matched_units JSONB DEFAULT '[]'::jsonb,
			findings JSONB DEFAULT '[]'::jsonb,
			outcome TEXT NOT NULL DEFAULT '',
			detail JSONB DEFAULT '{}'::jsonb,
			create_time TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			UNIQUE (run_id, aspect, unit_type, unit_key)
		)`,
	}
	for _, s := range stmts {
		if _, err := db.ExecContext(context.Background(), s); err != nil {
			t.Fatalf("ensure schema: %v", err)
		}
	}
}

// cleanupInputs removes test rows we create.
func cleanupInputs(t *testing.T, db *sql.DB, ids ...int64) {
	t.Helper()
	for _, id := range ids {
		if _, err := db.ExecContext(context.Background(), `DELETE FROM kb.inputs WHERE id = $1`, id); err != nil {
			t.Errorf("cleanup input %d: %v", id, err)
		}
	}
}

// cleanupRequests removes test request rows.
func cleanupRequests(t *testing.T, db *sql.DB, ids ...int64) {
	t.Helper()
	for _, id := range ids {
		if _, err := db.ExecContext(context.Background(), `DELETE FROM kb.doc_review_requests WHERE id = $1`, id); err != nil {
			t.Errorf("cleanup request %d: %v", id, err)
		}
	}
}

func cleanupReviewRuns(t *testing.T, db *sql.DB, requestIDs ...int64) {
	t.Helper()
	for _, id := range requestIDs {
		if _, err := db.ExecContext(context.Background(), `DELETE FROM kb.doc_review_runs WHERE request_id = $1`, id); err != nil {
			t.Errorf("cleanup runs for request %d: %v", id, err)
		}
	}
}

func cleanupReviewStatuses(t *testing.T, db *sql.DB, requestIDs ...int64) {
	t.Helper()
	for _, id := range requestIDs {
		if _, err := db.ExecContext(context.Background(), `DELETE FROM kb.doc_review_status WHERE request_id = $1`, id); err != nil {
			t.Errorf("cleanup statuses for request %d: %v", id, err)
		}
	}
}

// cleanupFindings removes test finding rows.
func cleanupFindings(t *testing.T, db *sql.DB, ids ...int64) {
	t.Helper()
	for _, id := range ids {
		if _, err := db.ExecContext(context.Background(), `DELETE FROM kb.doc_review_findings WHERE id = $1`, id); err != nil {
			t.Errorf("cleanup finding %d: %v", id, err)
		}
	}
}

// insertTestInput creates a document input record for testing.
func insertTestInput(t *testing.T, db *sql.DB, title string) int64 {
	t.Helper()
	var id int64
	err := db.QueryRowContext(context.Background(),
		`INSERT INTO kb.inputs (title) VALUES ($1) RETURNING id`, title,
	).Scan(&id)
	if err != nil {
		t.Fatalf("insert test input: %v", err)
	}
	return id
}

// insertTestFinding inserts a finding row directly and returns its ID.
func insertTestFinding(t *testing.T, db *sql.DB, inputRecordID int64, runID int64, finding FindingItem) int64 {
	t.Helper()
	var id int64
	err := db.QueryRowContext(context.Background(), `
		INSERT INTO kb.doc_review_findings
			(input_record_id, run_id, pass, aspect, severity, finding_type,
			 title, description, evidence, location, suggestion, confidence, review_status)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
		RETURNING id`,
		inputRecordID, runID, finding.Pass, finding.Aspect,
		finding.Severity, finding.FindingType, finding.Title,
		finding.Description, finding.Evidence, finding.Location,
		finding.Suggestion, finding.Confidence, finding.ReviewStatus,
	).Scan(&id)
	if err != nil {
		t.Fatalf("insert test finding: %v", err)
	}
	return id
}

func TestController_AcceptRequest(t *testing.T) {
	db := connectTestDB(t)
	defer db.Close()
	ensureTables(t, db)

	c := &DocReviewController{DB: db}
	ctx := context.Background()

	recordID := insertTestInput(t, db, "Test Accept Request Doc")
	defer cleanupInputs(t, db, recordID)

	result, err := c.AcceptRequest(ctx, SubmitRequestInput{
		InputRecordID: recordID,
		Tier:          "must_review",
		RequesterName: "test-user",
	})
	if err != nil {
		t.Fatalf("AcceptRequest: %v", err)
	}

	if result.Status != "accepted" {
		t.Errorf("Status = %q, want %q", result.Status, "accepted")
	}
	if result.RequestID == 0 {
		t.Error("RequestID is 0")
	}
	if result.RunID == 0 {
		t.Error("RunID is 0")
	}

	// Verify in DB.
	var status string
	err = db.QueryRowContext(ctx, `SELECT status FROM kb.doc_review_requests WHERE id = $1`, result.RequestID).Scan(&status)
	if err != nil {
		t.Fatalf("query request: %v", err)
	}
	if status != "accepted" {
		t.Errorf("DB status = %q, want %q", status, "accepted")
	}

	// Verify run was created.
	var runStatus string
	err = db.QueryRowContext(ctx, `SELECT status FROM kb.doc_review_runs WHERE id = $1`, result.RunID).Scan(&runStatus)
	if err != nil {
		t.Fatalf("query run: %v", err)
	}
	if runStatus != "pending" {
		t.Errorf("run status = %q, want %q", runStatus, "pending")
	}

	// Cleanup.
	cleanupRequests(t, db, result.RequestID)
}

func TestController_AcceptRequest_PersistsReviewDepth(t *testing.T) {
	db := connectTestDB(t)
	defer db.Close()
	ensureTables(t, db)

	c := &DocReviewController{DB: db}
	ctx := context.Background()

	for _, tc := range []struct {
		name       string
		inputDepth int
		wantDepth  int
	}{
		{name: "omitted defaults to one", inputDepth: 0, wantDepth: 1},
		{name: "explicit depth three", inputDepth: 3, wantDepth: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recordID := insertTestInput(t, db, "Review depth "+tc.name)
			defer cleanupInputs(t, db, recordID)

			result, err := c.AcceptRequest(ctx, SubmitRequestInput{
				InputRecordID: recordID,
				ReviewDepth:   tc.inputDepth,
				Tier:          "must_review",
				RequesterName: "test-user",
			})
			if err != nil {
				t.Fatalf("AcceptRequest: %v", err)
			}
			defer cleanupRequests(t, db, result.RequestID)

			loaded, err := c.loadRequest(ctx, result.RequestID, result.RunID)
			if err != nil {
				t.Fatalf("loadRequest: %v", err)
			}
			if loaded.ReviewDepth != tc.wantDepth {
				t.Errorf("ReviewDepth = %d, want %d", loaded.ReviewDepth, tc.wantDepth)
			}
		})
	}
}

func TestController_AcceptRequest_InsertsNormalizedAndExplicitReviewDepth(t *testing.T) {
	for _, tc := range []struct {
		name       string
		inputDepth int
		wantDepth  int
	}{
		{name: "omitted defaults to one", inputDepth: 0, wantDepth: 1},
		{name: "explicit depth three", inputDepth: 3, wantDepth: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatalf("sqlmock.New: %v", err)
			}
			defer db.Close()

			mock.ExpectQuery(regexp.QuoteMeta(`SELECT EXISTS(SELECT 1 FROM kb.inputs WHERE id = $1)`)).
				WithArgs(int64(42)).
				WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
			mock.ExpectQuery(`SELECT id FROM kb\.doc_review_requests`).
				WithArgs(int64(42)).
				WillReturnRows(sqlmock.NewRows([]string{"id"}))
			mock.ExpectQuery(`(?s)INSERT INTO kb\.doc_review_requests.*input_record_id, review_depth.*VALUES \(\$1,\$2`).
				WithArgs(int64(42), tc.wantDepth, "custom", sqlmock.AnyArg(), sqlmock.AnyArg(), "", sqlmock.AnyArg(), "test-user", int64(0), "", "").
				WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(int64(11)))
			mock.ExpectQuery(regexp.QuoteMeta(`SELECT COUNT(*) FROM kb.doc_review_runs WHERE request_id = $1`)).
				WithArgs(int64(11)).
				WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
			mock.ExpectQuery(`(?s)INSERT INTO kb\.doc_review_runs.*RETURNING id`).
				WithArgs(int64(11), int64(42), 1, sqlmock.AnyArg(), sqlmock.AnyArg(), "", "test-user", int64(0), "user-123").
				WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(int64(21)))
			mock.ExpectExec(`(?s)INSERT INTO kb\.doc_review_status`).
				WithArgs(int64(11), int64(42), int64(21), "grammar_spelling", "P1").
				WillReturnResult(sqlmock.NewResult(0, 1))

			ctx := docprocessing.WithLLMUserID(context.Background(), "user-123")
			result, err := (&DocReviewController{DB: db}).AcceptRequest(ctx, SubmitRequestInput{
				InputRecordID: 42,
				ReviewDepth:   tc.inputDepth,
				Tier:          "custom",
				Aspects:       []string{"grammar_spelling"},
				RequesterName: "test-user",
			})
			if err != nil {
				t.Fatalf("AcceptRequest: %v", err)
			}
			if result.RequestID != 11 || result.RunID != 21 {
				t.Fatalf("AcceptRequest result = %#v, want request 11 run 21", result)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatalf("SQL expectations: %v", err)
			}
		})
	}
}

func TestController_LoadRequest_ScansReviewDepth(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	mock.ExpectQuery(`(?s)SELECT r\.id, r\.input_record_id, r\.review_depth.*FROM kb\.doc_review_requests`).
		WithArgs(int64(11)).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "input_record_id", "review_depth", "tier", "aspects", "reference_docs", "notes", "model_overrides",
			"requester_name", "requester_id", "report_template", "doc_template", "status", "create_time",
			"run_id", "run_status", "start_time", "end_time", "error_message",
		}).AddRow(
			int64(11), int64(42), 3, "custom", `["grammar_spelling"]`, `[]`, "", `{}`,
			"test-user", int64(0), "", "", "accepted", "2026-07-10 12:00:00+00",
			nil, "", "", "", "",
		))

	loaded, err := (&DocReviewController{DB: db}).loadRequest(context.Background(), 11, 0)
	if err != nil {
		t.Fatalf("loadRequest: %v", err)
	}
	if loaded.ReviewDepth != 3 {
		t.Errorf("ReviewDepth = %d, want 3", loaded.ReviewDepth)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL expectations: %v", err)
	}
}

func TestReviewDepthMigrationRequiresRequestTable(t *testing.T) {
	data, err := os.ReadFile("../../../project_migrations/20260710000001_add_doc_review_request_depth.sql")
	if err != nil {
		t.Fatalf("read migration: %v", err)
	}
	sqlText := string(data)
	if strings.Contains(sqlText, "ALTER TABLE IF EXISTS kb.doc_review_requests") {
		t.Error("migration must fail loudly when kb.doc_review_requests is missing")
	}
	if !strings.Contains(sqlText, "CHECK (review_depth BETWEEN 1 AND 3)") {
		t.Error("migration is missing the review depth check constraint")
	}
}

func TestController_AcceptRequest_RejectsInvalidReviewDepth(t *testing.T) {
	c := &DocReviewController{}
	ctx := context.Background()

	for _, depth := range []int{-1, 4} {
		t.Run(fmt.Sprintf("depth_%d", depth), func(t *testing.T) {
			_, err := c.AcceptRequest(ctx, SubmitRequestInput{
				InputRecordID: 1,
				ReviewDepth:   depth,
				Tier:          "must_review",
				RequesterName: "test-user",
			})
			if err == nil {
				t.Fatal("AcceptRequest error = nil, want RequestError")
			}
			reqErr, ok := err.(*RequestError)
			if !ok {
				t.Fatalf("AcceptRequest error type = %T, want *RequestError", err)
			}
			if reqErr.Status != 422 {
				t.Errorf("RequestError status = %d, want 422", reqErr.Status)
			}
		})
	}
}

func TestController_IdempotencyGuard(t *testing.T) {
	db := connectTestDB(t)
	defer db.Close()
	ensureTables(t, db)

	c := &DocReviewController{DB: db}
	ctx := context.Background()

	recordID := insertTestInput(t, db, "Test Idempotency Doc")
	defer cleanupInputs(t, db, recordID)

	// First request should succeed.
	first, err := c.AcceptRequest(ctx, SubmitRequestInput{
		InputRecordID: recordID,
		Tier:          "must_review",
		RequesterName: "test-user",
	})
	if err != nil {
		t.Fatalf("First AcceptRequest: %v", err)
	}
	defer cleanupRequests(t, db, first.RequestID)

	// Second request for same record while first is still "accepted" should conflict.
	_, err = c.AcceptRequest(ctx, SubmitRequestInput{
		InputRecordID: recordID,
		Tier:          "must_review",
		RequesterName: "test-user-2",
	})
	if err == nil {
		t.Fatal("Second AcceptRequest should have returned conflict error, got nil")
	}
	reqErr, ok := err.(*RequestError)
	if !ok {
		t.Fatalf("Second AcceptRequest error type = %T, want *RequestError", err)
	}
	if reqErr.Status != 409 {
		t.Errorf("Error status = %d, want 409", reqErr.Status)
	}
	if reqErr.Message == "" {
		t.Error("Error message is empty")
	}

	// Mark the first request as completed.
	_, err = db.ExecContext(ctx,
		`UPDATE kb.doc_review_requests SET status = 'completed' WHERE id = $1`,
		first.RequestID,
	)
	if err != nil {
		t.Fatalf("update first request to completed: %v", err)
	}

	// Third request for same record after completion should succeed (no active conflict).
	third, err := c.AcceptRequest(ctx, SubmitRequestInput{
		InputRecordID: recordID,
		Tier:          "must_review",
		RequesterName: "test-user-3",
	})
	if err != nil {
		t.Fatalf("Third AcceptRequest after completion: %v", err)
	}
	defer cleanupRequests(t, db, third.RequestID)
	if third.Status != "accepted" {
		t.Errorf("Third request status = %q, want %q", third.Status, "accepted")
	}
}

func TestController_AcceptRequest_DocumentNotFound(t *testing.T) {
	db := connectTestDB(t)
	defer db.Close()
	ensureTables(t, db)

	c := &DocReviewController{DB: db}
	ctx := context.Background()

	// Use a non-existent record ID.
	_, err := c.AcceptRequest(ctx, SubmitRequestInput{
		InputRecordID: 999999999,
		Tier:          "must_review",
		RequesterName: "test-user",
	})
	if err == nil {
		t.Fatal("AcceptRequest should have returned error for non-existent document")
	}
	reqErr, ok := err.(*RequestError)
	if !ok {
		t.Fatalf("Error type = %T, want *RequestError", err)
	}
	if reqErr.Status != 422 {
		t.Errorf("Error status = %d, want 422", reqErr.Status)
	}
}

func TestController_StopRequest(t *testing.T) {
	db := connectTestDB(t)
	defer db.Close()
	ensureTables(t, db)

	c := &DocReviewController{DB: db}
	ctx := context.Background()

	recordID := insertTestInput(t, db, "Test Stop Request Doc")
	defer cleanupInputs(t, db, recordID)

	// Create a request via AcceptRequest.
	result, err := c.AcceptRequest(ctx, SubmitRequestInput{
		InputRecordID: recordID,
		Tier:          "must_review",
		RequesterName: "test-user",
	})
	if err != nil {
		t.Fatalf("AcceptRequest: %v", err)
	}
	defer cleanupRequests(t, db, result.RequestID)

	// Manually set it to 'running' so StopRequest will work.
	_, err = db.ExecContext(ctx,
		`UPDATE kb.doc_review_requests SET status = 'running' WHERE id = $1`,
		result.RequestID,
	)
	if err != nil {
		t.Fatalf("update to running: %v", err)
	}
	_, err = db.ExecContext(ctx,
		`UPDATE kb.doc_review_runs SET status = 'running' WHERE id = $1`,
		result.RunID,
	)
	if err != nil {
		t.Fatalf("update run to running: %v", err)
	}

	// Now stop it.
	err = c.StopRequest(ctx, result.RequestID)
	if err != nil {
		t.Fatalf("StopRequest: %v", err)
	}

	// Verify request status in DB.
	var status string
	err = db.QueryRowContext(ctx,
		`SELECT status FROM kb.doc_review_requests WHERE id = $1`, result.RequestID,
	).Scan(&status)
	if err != nil {
		t.Fatalf("query request: %v", err)
	}
	if status != "stopped" {
		t.Errorf("DB status = %q, want %q", status, "stopped")
	}

	// Stopping again should error.
	err = c.StopRequest(ctx, result.RequestID)
	if err == nil {
		t.Fatal("Second StopRequest should error, got nil")
	}
}

func TestController_RestartRequest_CreatesNewRunForCompletedRequest(t *testing.T) {
	db := connectTestDB(t)
	defer db.Close()
	ensureTables(t, db)

	c := &DocReviewController{DB: db}
	ctx := context.Background()

	recordID := insertTestInput(t, db, "Test Restart Completed Request Doc")
	defer cleanupInputs(t, db, recordID)

	result, err := c.AcceptRequest(ctx, SubmitRequestInput{
		InputRecordID: recordID,
		ReviewDepth:   3,
		Tier:          "must_review",
		RequesterName: "test-user",
	})
	if err != nil {
		t.Fatalf("AcceptRequest: %v", err)
	}
	defer cleanupRequests(t, db, result.RequestID)

	findingID := insertTestFinding(t, db, recordID, result.RunID, FindingItem{
		Pass:         "P5",
		Aspect:       "provisions",
		Severity:     "medium",
		FindingType:  "issue",
		Title:        "Stale finding",
		Description:  "Should be cleared before rerun",
		Confidence:   0.9,
		ReviewStatus: "pending",
	})
	defer cleanupFindings(t, db, findingID)

	if _, err := db.ExecContext(ctx,
		`UPDATE kb.doc_review_requests SET status = 'completed' WHERE id = $1`,
		result.RequestID,
	); err != nil {
		t.Fatalf("update request to completed: %v", err)
	}
	if _, err := db.ExecContext(ctx,
		`UPDATE kb.doc_review_runs
		 SET status = 'completed', start_time = NOW() - interval '1 minute', end_time = NOW(), error_message = 'old error'
		 WHERE id = $1`,
		result.RunID,
	); err != nil {
		t.Fatalf("update run to completed: %v", err)
	}
	if _, err := db.ExecContext(ctx,
		`UPDATE kb.doc_review_status
		 SET status = 'success', progress = 1, finding_count = 1, error_message = 'old error',
		     start_time = NOW() - interval '1 minute', end_time = NOW()
		 WHERE run_id = $1`,
		result.RunID,
	); err != nil {
		t.Fatalf("update aspect statuses to success: %v", err)
	}

	runID, err := c.RestartRequest(ctx, result.RequestID)
	if err != nil {
		t.Fatalf("RestartRequest: %v", err)
	}
	if runID == result.RunID {
		t.Fatalf("RestartRequest runID = %d, want a new run id", runID)
	}
	loaded, err := c.loadRequest(ctx, result.RequestID, runID)
	if err != nil {
		t.Fatalf("load restarted request: %v", err)
	}
	if loaded.LatestRunID != runID {
		t.Errorf("selected run id = %d, want %d", loaded.LatestRunID, runID)
	}
	if loaded.ReviewDepth != 3 {
		t.Errorf("restarted request ReviewDepth = %d, want 3", loaded.ReviewDepth)
	}

	var requestStatus string
	if err := db.QueryRowContext(ctx,
		`SELECT status FROM kb.doc_review_requests WHERE id = $1`,
		result.RequestID,
	).Scan(&requestStatus); err != nil {
		t.Fatalf("select request status: %v", err)
	}
	if requestStatus != "accepted" {
		t.Errorf("request status = %q, want accepted", requestStatus)
	}

	var runStatus string
	var runStart, runEnd sql.NullTime
	var runError sql.NullString
	if err := db.QueryRowContext(ctx,
		`SELECT status, start_time, end_time, error_message FROM kb.doc_review_runs WHERE id = $1`,
		result.RunID,
	).Scan(&runStatus, &runStart, &runEnd, &runError); err != nil {
		t.Fatalf("select run status: %v", err)
	}
	if runStatus != "completed" {
		t.Errorf("old run status = %q, want completed", runStatus)
	}
	if !runStart.Valid {
		t.Error("old run start_time should remain set")
	}
	if !runEnd.Valid {
		t.Error("old run end_time should remain set")
	}
	if !runError.Valid || runError.String != "old error" {
		t.Errorf("old run error_message = %q, want %q", runError.String, "old error")
	}

	var newRunNumber int
	var newRunStatus string
	var newRunRecordID int64
	if err := db.QueryRowContext(ctx,
		`SELECT run_number, status, input_record_id FROM kb.doc_review_runs WHERE id = $1`,
		runID,
	).Scan(&newRunNumber, &newRunStatus, &newRunRecordID); err != nil {
		t.Fatalf("select new run row: %v", err)
	}
	if newRunNumber != 2 {
		t.Errorf("new run_number = %d, want 2", newRunNumber)
	}
	if newRunStatus != "pending" {
		t.Errorf("new run status = %q, want pending", newRunStatus)
	}
	if newRunRecordID != recordID {
		t.Errorf("new run input_record_id = %d, want %d", newRunRecordID, recordID)
	}

	var latestRunID int64
	if err := db.QueryRowContext(ctx,
		`SELECT id FROM kb.doc_review_runs WHERE request_id = $1 ORDER BY id DESC LIMIT 1`,
		result.RequestID,
	).Scan(&latestRunID); err != nil {
		t.Fatalf("select latest run id: %v", err)
	}
	if latestRunID != runID {
		t.Errorf("latest run id = %d, want %d", latestRunID, runID)
	}

	var aspectStatus string
	var aspectProgress float64
	var aspectFindingCount int
	var aspectStart, aspectEnd sql.NullTime
	var aspectError sql.NullString
	if err := db.QueryRowContext(ctx,
		`SELECT status, progress, finding_count, start_time, end_time, error_message
		 FROM kb.doc_review_status
		 WHERE run_id = $1
		 ORDER BY id
		 LIMIT 1`,
		runID,
	).Scan(&aspectStatus, &aspectProgress, &aspectFindingCount, &aspectStart, &aspectEnd, &aspectError); err != nil {
		t.Fatalf("select aspect status: %v", err)
	}
	if aspectStatus != "pending" {
		t.Errorf("aspect status = %q, want pending", aspectStatus)
	}
	if aspectProgress != 0 {
		t.Errorf("aspect progress = %v, want 0", aspectProgress)
	}
	if aspectFindingCount != 0 {
		t.Errorf("aspect finding_count = %d, want 0", aspectFindingCount)
	}
	if aspectStart.Valid {
		t.Error("aspect start_time should be cleared")
	}
	if aspectEnd.Valid {
		t.Error("aspect end_time should be cleared")
	}
	if aspectError.Valid && aspectError.String != "" {
		t.Errorf("aspect error_message = %q, want empty", aspectError.String)
	}

	var oldFindingCount int
	if err := db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM kb.doc_review_findings WHERE run_id = $1`,
		result.RunID,
	).Scan(&oldFindingCount); err != nil {
		t.Fatalf("count old findings: %v", err)
	}
	if oldFindingCount != 1 {
		t.Errorf("old finding count = %d, want 1", oldFindingCount)
	}

	var newFindingCount int
	if err := db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM kb.doc_review_findings WHERE run_id = $1`,
		runID,
	).Scan(&newFindingCount); err != nil {
		t.Fatalf("count new findings: %v", err)
	}
	if newFindingCount != 0 {
		t.Errorf("new finding count = %d, want 0", newFindingCount)
	}
}

func TestController_RecoverStalledReviews_PreservesReviewDepth(t *testing.T) {
	db := connectTestDB(t)
	defer db.Close()
	ensureTables(t, db)

	c := &DocReviewController{DB: db}
	ctx := context.Background()
	recordID := insertTestInput(t, db, "Recover depth three request")
	defer cleanupInputs(t, db, recordID)

	result, err := c.AcceptRequest(ctx, SubmitRequestInput{
		InputRecordID: recordID,
		ReviewDepth:   3,
		Tier:          "must_review",
		RequesterName: "test-user",
	})
	if err != nil {
		t.Fatalf("AcceptRequest: %v", err)
	}
	defer cleanupRequests(t, db, result.RequestID)
	defer cleanupReviewRuns(t, db, result.RequestID)
	defer cleanupReviewStatuses(t, db, result.RequestID)

	// RecoverStalledReviews intentionally operates on every active request. Do not
	// mutate unrelated fixtures: skip unless this test owns the only active row.
	rows, err := db.QueryContext(ctx,
		`SELECT id
		 FROM kb.doc_review_requests
		 WHERE id <> $1 AND status IN ('accepted', 'running')`,
		result.RequestID,
	)
	if err != nil {
		t.Fatalf("query unrelated active requests: %v", err)
	}
	var unrelatedIDs []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			t.Fatalf("scan unrelated active request: %v", err)
		}
		unrelatedIDs = append(unrelatedIDs, id)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		t.Fatalf("iterate unrelated active requests: %v", err)
	}
	if err := rows.Close(); err != nil {
		t.Fatalf("close unrelated active request rows: %v", err)
	}
	if len(unrelatedIDs) > 0 {
		t.Skipf("unrelated active review requests present: %v", unrelatedIDs)
	}

	recovered, err := c.RecoverStalledReviews(ctx)
	if err != nil {
		t.Fatalf("RecoverStalledReviews: %v", err)
	}
	var recoveredRunID int64
	for _, run := range recovered {
		if run.RequestID == result.RequestID {
			recoveredRunID = run.RunID
			break
		}
	}
	if recoveredRunID == 0 {
		t.Fatalf("recovered runs = %#v, want request %d", recovered, result.RequestID)
	}

	loaded, err := c.loadRequest(ctx, result.RequestID, recoveredRunID)
	if err != nil {
		t.Fatalf("load recovered request: %v", err)
	}
	if loaded.LatestRunID != recoveredRunID {
		t.Errorf("selected recovered run id = %d, want %d", loaded.LatestRunID, recoveredRunID)
	}
	if loaded.ReviewDepth != 3 {
		t.Errorf("recovered request ReviewDepth = %d, want 3", loaded.ReviewDepth)
	}
}

func TestController_RunReview_SkipsAlreadyHandledRequests(t *testing.T) {
	db := connectTestDB(t)
	defer db.Close()
	ensureTables(t, db)

	c := &DocReviewController{DB: db}
	ctx := context.Background()

	recordID := insertTestInput(t, db, "Test RunReview Skip Duplicate Doc")
	defer cleanupInputs(t, db, recordID)

	for _, status := range []string{"running", "completed", "stopped"} {
		t.Run(status, func(t *testing.T) {
			result, err := c.AcceptRequest(ctx, SubmitRequestInput{
				InputRecordID: recordID,
				Tier:          "must_review",
				RequesterName: "test-user",
			})
			if err != nil {
				t.Fatalf("AcceptRequest: %v", err)
			}
			defer cleanupRequests(t, db, result.RequestID)

			_, err = db.ExecContext(ctx,
				`UPDATE kb.doc_review_requests SET status = $1 WHERE id = $2`,
				status, result.RequestID,
			)
			if err != nil {
				t.Fatalf("update request to %s: %v", status, err)
			}

			if err := c.RunReview(ctx, result.RequestID, result.RunID); err != nil {
				t.Fatalf("RunReview(%s) should be a no-op, got error: %v", status, err)
			}
		})
	}
}

func TestIsAlreadyHandledReviewStatus(t *testing.T) {
	cases := []struct {
		status string
		want   bool
	}{
		{status: "accepted", want: false},
		{status: "running", want: true},
		{status: "completed", want: true},
		{status: "stopped", want: true},
		{status: "failed", want: false},
		{status: "", want: false},
	}

	for _, tc := range cases {
		if got := isAlreadyHandledReviewStatus(tc.status); got != tc.want {
			t.Fatalf("isAlreadyHandledReviewStatus(%q) = %v, want %v", tc.status, got, tc.want)
		}
	}
}

func TestController_UpdateFinding(t *testing.T) {
	db := connectTestDB(t)
	defer db.Close()
	ensureTables(t, db)

	c := &DocReviewController{DB: db}
	ctx := context.Background()

	recordID := insertTestInput(t, db, "Test UpdateFinding Doc")
	defer cleanupInputs(t, db, recordID)

	// Insert a finding directly via DB using run_id 1 (no real run needed for this test).
	findingID := insertTestFinding(t, db, recordID, 1, FindingItem{
		Pass:         "P1",
		Aspect:       "grammar_spelling",
		Severity:     "medium",
		FindingType:  "style_issue",
		Title:        "Inconsistent capitalization",
		Description:  "Found mixed case usage",
		Evidence:     "Section 2.3",
		Location:     "Line 42",
		Suggestion:   "Use title case consistently",
		Confidence:   0.9,
		ReviewStatus: "pending",
	})
	defer cleanupFindings(t, db, findingID)

	// Update finding.
	err := c.UpdateFinding(ctx, findingID, "accepted", "reviewer-1")
	if err != nil {
		t.Fatalf("UpdateFinding: %v", err)
	}

	// Verify in DB.
	var reviewStatus, reviewedBy string
	err = db.QueryRowContext(ctx,
		`SELECT review_status, reviewed_by FROM kb.doc_review_findings WHERE id = $1`, findingID,
	).Scan(&reviewStatus, &reviewedBy)
	if err != nil {
		t.Fatalf("query finding: %v", err)
	}
	if reviewStatus != "accepted" {
		t.Errorf("review_status = %q, want %q", reviewStatus, "accepted")
	}
	if reviewedBy != "reviewer-1" {
		t.Errorf("reviewed_by = %q, want %q", reviewedBy, "reviewer-1")
	}
}

func TestController_UpdateFinding_InvalidStatus(t *testing.T) {
	db := connectTestDB(t)
	defer db.Close()
	ensureTables(t, db)

	c := &DocReviewController{DB: db}
	ctx := context.Background()

	err := c.UpdateFinding(ctx, 0, "invalid_status", "reviewer-1")
	if err == nil {
		t.Fatal("UpdateFinding with invalid status should error, got nil")
	}
}

func TestController_UpdateFinding_NotFound(t *testing.T) {
	db := connectTestDB(t)
	defer db.Close()
	ensureTables(t, db)

	c := &DocReviewController{DB: db}
	ctx := context.Background()

	err := c.UpdateFinding(ctx, 999999999, "accepted", "reviewer-1")
	if err == nil {
		t.Fatal("UpdateFinding for non-existent finding should error, got nil")
	}
}

func TestController_GetRequest(t *testing.T) {
	db := connectTestDB(t)
	defer db.Close()
	ensureTables(t, db)

	c := &DocReviewController{DB: db}
	ctx := context.Background()

	recordID := insertTestInput(t, db, "Test GetRequest Doc")
	defer cleanupInputs(t, db, recordID)

	result, err := c.AcceptRequest(ctx, SubmitRequestInput{
		InputRecordID: recordID,
		Tier:          "must_review",
		RequesterName: "test-user",
	})
	if err != nil {
		t.Fatalf("AcceptRequest: %v", err)
	}
	defer cleanupRequests(t, db, result.RequestID)

	req, err := c.GetRequest(ctx, result.RequestID)
	if err != nil {
		t.Fatalf("GetRequest: %v", err)
	}
	if req.ID != result.RequestID {
		t.Errorf("req.ID = %d, want %d", req.ID, result.RequestID)
	}
	if req.Status != "accepted" {
		t.Errorf("req.Status = %q, want %q", req.Status, "accepted")
	}
	if req.RunStatus != "pending" {
		t.Errorf("req.RunStatus = %q, want %q", req.RunStatus, "pending")
	}
	if req.InputRecordID != recordID {
		t.Errorf("req.InputRecordID = %d, want %d", req.InputRecordID, recordID)
	}
	if req.CreateTime == "" {
		t.Error("req.CreateTime is empty")
	}
	if req.LatestRunID != result.RunID {
		t.Errorf("req.LatestRunID = %d, want %d", req.LatestRunID, result.RunID)
	}

	// Non-existent request.
	_, err = c.GetRequest(ctx, 999999999)
	if err == nil {
		t.Fatal("GetRequest for non-existent ID should error, got nil")
	}
	fmt.Println("Got expected error for non-existent request:", err)
}

func TestController_GetRequestWithFindings(t *testing.T) {
	db := connectTestDB(t)
	defer db.Close()
	ensureTables(t, db)

	c := &DocReviewController{DB: db}
	ctx := context.Background()

	recordID := insertTestInput(t, db, "Test GetRequestWithFindings Doc")
	defer cleanupInputs(t, db, recordID)

	result, err := c.AcceptRequest(ctx, SubmitRequestInput{
		InputRecordID: recordID,
		Tier:          "must_review",
		RequesterName: "test-user",
	})
	if err != nil {
		t.Fatalf("AcceptRequest: %v", err)
	}
	defer cleanupRequests(t, db, result.RequestID)

	// Manually set request and run to completed so findings get loaded.
	_, err = db.ExecContext(ctx,
		`UPDATE kb.doc_review_requests SET status = 'completed' WHERE id = $1`,
		result.RequestID,
	)
	if err != nil {
		t.Fatalf("update request to completed: %v", err)
	}
	_, err = db.ExecContext(ctx,
		`UPDATE kb.doc_review_runs SET status = 'completed', end_time = NOW() WHERE id = $1`,
		result.RunID,
	)
	if err != nil {
		t.Fatalf("update run to completed: %v", err)
	}

	// Insert a finding scoped to the run.
	findingID := insertTestFinding(t, db, recordID, result.RunID, FindingItem{
		Pass:         "P1",
		Aspect:       "grammar_spelling",
		Severity:     "low",
		FindingType:  "typo",
		Title:        "Minor typo",
		Description:  "Found a typo",
		Evidence:     "Section 1",
		Location:     "Line 10",
		Suggestion:   "Fix typo",
		Confidence:   0.95,
		ReviewStatus: "pending",
	})
	defer cleanupFindings(t, db, findingID)

	// Get request with findings.
	rwf, err := c.GetRequestWithFindings(ctx, result.RequestID, RequestFindingsOptions{})
	if err != nil {
		t.Fatalf("GetRequestWithFindings: %v", err)
	}
	if len(rwf.Findings) != 1 {
		t.Fatalf("Findings has %d entries, want 1", len(rwf.Findings))
	}
	if rwf.Findings[0].Title != "Minor typo" {
		t.Errorf("Finding title = %q, want %q", rwf.Findings[0].Title, "Minor typo")
	}
	if rwf.Findings[0].ReviewStatus != "pending" {
		t.Errorf("Finding review_status = %q, want %q", rwf.Findings[0].ReviewStatus, "pending")
	}
}

func TestController_GetRequestWithFindings_UsesRunStatusForHistoricalRun(t *testing.T) {
	db := connectTestDB(t)
	defer db.Close()
	ensureTables(t, db)

	c := &DocReviewController{DB: db}
	ctx := context.Background()

	recordID := insertTestInput(t, db, "Test Historical Run Findings Doc")
	defer cleanupInputs(t, db, recordID)

	result, err := c.AcceptRequest(ctx, SubmitRequestInput{
		InputRecordID: recordID,
		Tier:          "must_review",
		RequesterName: "test-user",
	})
	if err != nil {
		t.Fatalf("AcceptRequest: %v", err)
	}
	defer cleanupRequests(t, db, result.RequestID)

	if _, err := db.ExecContext(ctx,
		`UPDATE kb.doc_review_requests SET status = 'accepted' WHERE id = $1`,
		result.RequestID,
	); err != nil {
		t.Fatalf("reset request to accepted: %v", err)
	}
	if _, err := db.ExecContext(ctx,
		`UPDATE kb.doc_review_runs SET status = 'completed', end_time = NOW() WHERE id = $1`,
		result.RunID,
	); err != nil {
		t.Fatalf("update run to completed: %v", err)
	}

	findingID := insertTestFinding(t, db, recordID, result.RunID, FindingItem{
		Pass:         "P1",
		Aspect:       "grammar_spelling",
		Severity:     "low",
		FindingType:  "typo",
		Title:        "Historical typo",
		Description:  "Found in historical run",
		Confidence:   0.95,
		ReviewStatus: "pending",
	})
	defer cleanupFindings(t, db, findingID)

	rwf, err := c.GetRequestWithFindings(ctx, result.RequestID, RequestFindingsOptions{RunID: result.RunID})
	if err != nil {
		t.Fatalf("GetRequestWithFindings: %v", err)
	}
	if rwf.Request.Status != "accepted" {
		t.Fatalf("request status = %q, want accepted", rwf.Request.Status)
	}
	if rwf.Request.RunStatus != "completed" {
		t.Fatalf("run status = %q, want completed", rwf.Request.RunStatus)
	}
	if len(rwf.Findings) != 1 {
		t.Fatalf("Findings has %d entries, want 1", len(rwf.Findings))
	}
}

func TestController_RunReviewBindingFailureLeavesRunUnclaimed(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	mock.ExpectQuery(`(?s)SELECT r\.id, r\.input_record_id, r\.review_depth.*FROM kb\.doc_review_requests`).
		WithArgs(int64(11)).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "input_record_id", "review_depth", "tier", "aspects", "reference_docs", "notes", "model_overrides",
			"requester_name", "requester_id", "report_template", "doc_template", "status", "create_time",
			"run_id", "run_status", "start_time", "end_time", "error_message",
		}).AddRow(
			int64(11), int64(42), 3, "custom", `["grammar_spelling"]`, `[]`, "", `{}`,
			"test-user", int64(0), "", "", "accepted", "2026-07-10 12:00:00+00",
			nil, "", "", "", "",
		))

	mock.ExpectQuery(`SELECT llm_run_id, user_id FROM kb.doc_review_runs`).WithArgs(int64(21), int64(11)).WillReturnError(fmt.Errorf("binding unavailable"))
	err = (&DocReviewController{DB: db}).RunReview(context.Background(), 11, 21)
	if err == nil || !strings.Contains(err.Error(), "binding unavailable") {
		t.Fatalf("run continued after binding failure: %v", err)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL expectations: %v", err)
	}
}

func TestRestartRequestPreservesOrReplacesInitiatingUser(t *testing.T) {
	for _, tc := range []struct {
		name, actor string
		previous    any
		owner       string
		want        string
	}{
		{"recovery retains previous user", "", "original-user", "", "original-user"},
		{"manual restart uses current user", "new-user", "original-user", "", "new-user"},
		// A run created before kb.doc_review_runs.user_id existed has no user;
		// its recovery is attributed to the document's owner.
		{"recovery of unattributed run uses document owner", "", nil, "owner-user", "owner-user"},
		{"legacy owner sentinel stays unattributed", "", nil, "-", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			mock.ExpectQuery(`(?s)SELECT r\.id, r\.input_record_id, r\.review_depth.*FROM kb\.doc_review_requests`).
				WithArgs(int64(11)).WillReturnRows(sqlmock.NewRows([]string{
				"id", "input_record_id", "review_depth", "tier", "aspects", "reference_docs", "notes", "model_overrides",
				"requester_name", "requester_id", "report_template", "doc_template", "status", "create_time",
				"run_id", "run_status", "start_time", "end_time", "error_message",
			}).AddRow(int64(11), int64(42), 1, "custom", `["grammar_spelling"]`, `[]`, "", `{}`,
				"test-user", int64(0), "", "", "completed", "2026-07-10", nil, "", "", "", ""))
			mock.ExpectQuery(`SELECT id, status, user_id FROM kb.doc_review_runs`).WithArgs(int64(11)).
				WillReturnRows(sqlmock.NewRows([]string{"id", "status", "user_id"}).AddRow(21, "completed", tc.previous))
			mock.ExpectQuery(`SELECT COUNT\(\*\) FROM kb.doc_review_runs`).WithArgs(int64(11)).
				WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
			if tc.owner != "" {
				mock.ExpectQuery(`SELECT user_id FROM kb\.inputs WHERE id = \$1`).WithArgs(int64(42)).
					WillReturnRows(sqlmock.NewRows([]string{"user_id"}).AddRow(tc.owner))
			}
			var wantUser any = tc.want
			if tc.want == "" {
				wantUser = nil
			}
			mock.ExpectQuery(`(?s)INSERT INTO kb\.doc_review_runs.*RETURNING id`).
				WithArgs(int64(11), int64(42), 2, sqlmock.AnyArg(), sqlmock.AnyArg(), "", "test-user", int64(0), wantUser).
				WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(22))
			mock.ExpectExec(`UPDATE kb.doc_review_requests SET status`).WithArgs(int64(11)).WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectExec(`(?s)INSERT INTO kb\.doc_review_status`).WithArgs(int64(11), int64(42), int64(22), "grammar_spelling", "P1").WillReturnResult(sqlmock.NewResult(0, 1))
			ctx := docprocessing.WithLLMUserID(context.Background(), tc.actor)
			if _, err := (&DocReviewController{DB: db}).RestartRequest(ctx, 11); err != nil {
				t.Fatal(err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestComplianceMissingRequestError(t *testing.T) {
	if err := complianceMissingRequestError(1698, nil); err != nil {
		t.Fatalf("nothing missing: got %v, want nil", err)
	}
	err := complianceMissingRequestError(1698, []string{"extract_metrics_simple has not run", `extract_provisions ended with status "failed"`})
	if err == nil || err.Status != http.StatusUnprocessableEntity {
		t.Fatalf("got %+v, want 422", err)
	}
	for _, want := range []string{"1698", "extract_metrics_simple has not run; extract_provisions ended with status \"failed\"", "ChenWeb#125"} {
		if !strings.Contains(err.Message, want) {
			t.Errorf("message %q lacks %q", err.Message, want)
		}
	}
}

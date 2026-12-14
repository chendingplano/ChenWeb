package llmusage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/chendingplano/shared/go/api/loggerutil"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	sharedllm "github.com/chendingplano/shared/go/api/llm"
)

func TestIsLocalModelHost(t *testing.T) {
	for _, tc := range []struct {
		host string
		want bool
	}{
		{host: "llama.cpp", want: true},
		{host: "local", want: true},
		{host: "cloud", want: false},
		{host: " CLOUD ", want: false},
		{host: "", want: false},
	} {
		t.Run(tc.host, func(t *testing.T) {
			if got := isLocalModelHost(tc.host); got != tc.want {
				t.Fatalf("isLocalModelHost(%q) = %v, want %v", tc.host, got, tc.want)
			}
		})
	}
}

func TestSinkCaptureWritesArchivesAndPersistsUsageEvent(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New() error = %v", err)
	}
	defer db.Close()

	startedAt := time.Date(2026, 6, 19, 13, 30, 0, 0, time.UTC)
	finishedAt := startedAt.Add(1500 * time.Millisecond)
	tmpDir := t.TempDir()

	mock.ExpectExec(regexp.QuoteMeta(`INSERT INTO llm_usage_event (
    id, account_id, profile_id, user_id, provider, model_name, prompt_name,
    request_started_at, request_finished_at, workspace_day,
    input_tokens, output_tokens, total_tokens, prompt_cache_hit_tokens, prompt_cache_miss_tokens, latency_ms, http_status,
    error_message, raw_response, input_body_ref, output_body_ref, provider_request_id, metadata_json,
    record_id, call_reason, call_loc, run_id, event_kind
) VALUES (
    $1, $2, $3, $4, $5, $6, $7,
    $8, $9, $10,
    $11, $12, $13, $14, $15, $16, $17,
    $18, $19, $20, $21, $22, $23::jsonb,
    $24, $25, $26, $27, $28
)`)).
		WithArgs(
			"evt-test-1",
			"acct_1",
			"prof_1",
			"usr_1",
			"openai_compatible",
			"deepseek-chat",
			"extract-products-v2",
			startedAt,
			finishedAt,
			time.Date(2026, 6, 19, 0, 0, 0, 0, time.UTC),
			int64(12),
			int64(34),
			int64(46),
			int64(9),
			int64(3),
			int64(1500),
			0,
			"",
			"",
			filepath.Join("2026", "2026-06", "2026-06-19", "account-acct_1", "bodies", "evt-test-1-input.json.gz"),
			filepath.Join("2026", "2026-06", "2026-06-19", "account-acct_1", "bodies", "evt-test-1-output.json.gz"),
			"req_123",
			`{"capture_source":"shared_llm"}`,
			int64(901),
			"extract_products",
			"MID-CWB-TEST-SINK",
			int64(902),
			"request",
		).
		WillReturnResult(sqlmock.NewResult(1, 1))

	sink := &Sink{
		DB:            db,
		ArchiveRoot:   tmpDir,
		WorkspaceTZ:   time.UTC,
		NewID:         func() string { return "evt-test-1" },
		Now:           func() time.Time { return finishedAt },
		DefaultStatus: 0,
	}

	record := sharedllm.UsageCaptureRecord{
		AccountID:             "acct_1",
		ProfileID:             "prof_1",
		UserID:                "usr_1",
		Provider:              sharedllm.ProviderOpenAICompatible,
		ModelName:             "deepseek-chat",
		PromptName:            "extract-products-v2",
		RequestStartedAt:      startedAt,
		RequestFinishedAt:     finishedAt,
		InputTokens:           12,
		OutputTokens:          34,
		TotalTokens:           46,
		PromptCacheHitTokens:  9,
		PromptCacheMissTokens: 3,
		ProviderRequestID:     "req_123",
		InputBody:             []byte(`{"messages":[{"role":"user","content":"hi"}]}`),
		OutputBody:            []byte(`{"content":"hello"}`),
		RecordID:              901,
		CallReason:            "extract_products",
		CallLoc:               "MID-CWB-TEST-SINK",
		RunID:                 902,
	}

	if _, err := sink.Capture(context.Background(), record); err != nil {
		t.Fatalf("Capture() error = %v", err)
	}

	inputPath := filepath.Join(tmpDir, "2026", "2026-06", "2026-06-19", "account-acct_1", "bodies", "evt-test-1-input.json.gz")
	outputPath := filepath.Join(tmpDir, "2026", "2026-06", "2026-06-19", "account-acct_1", "bodies", "evt-test-1-output.json.gz")
	inputBody, err := sharedllm.ReadGzipFile(inputPath)
	if err != nil {
		t.Fatalf("ReadGzipFile(input) error = %v", err)
	}
	outputBody, err := sharedllm.ReadGzipFile(outputPath)
	if err != nil {
		t.Fatalf("ReadGzipFile(output) error = %v", err)
	}
	if string(inputBody) != `{"messages":[{"role":"user","content":"hi"}]}` {
		t.Fatalf("unexpected input archive = %q", string(inputBody))
	}
	if string(outputBody) != `{"content":"hello"}` {
		t.Fatalf("unexpected output archive = %q", string(outputBody))
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("sql expectations: %v", err)
	}
}

func TestSinkCapturePersistsRecordUserID(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New() error = %v", err)
	}
	defer db.Close()

	startedAt := time.Date(2026, 9, 20, 13, 30, 0, 0, time.UTC)
	finishedAt := startedAt.Add(time.Second)
	mock.ExpectExec(regexp.QuoteMeta(`INSERT INTO llm_usage_event (`)).
		WithArgs(
			"evt-user-id", "acct_1", "prof_1", "user_123", "openai", "gpt-4o-mini", "user-attributed",
			startedAt, finishedAt, time.Date(2026, 9, 20, 0, 0, 0, 0, time.UTC),
			int64(0), int64(0), int64(0), int64(0), int64(0), int64(1000), 0,
			"", "", "", "", "", `{"capture_source":"shared_llm"}`, nil, "", "", nil,
			"request",
		).
		WillReturnResult(sqlmock.NewResult(1, 1))

	sink := &Sink{DB: db, WorkspaceTZ: time.UTC, NewID: func() string { return "evt-user-id" }, Now: func() time.Time { return finishedAt }}
	_, err = sink.Capture(context.Background(), sharedllm.UsageCaptureRecord{
		AccountID: "acct_1", ProfileID: "prof_1", UserID: "user_123", Provider: sharedllm.ProviderOpenAI,
		ModelName: "gpt-4o-mini", PromptName: "user-attributed", RequestStartedAt: startedAt, RequestFinishedAt: finishedAt,
	})
	if err != nil {
		t.Fatalf("Capture() error = %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("sql expectations: %v", err)
	}
}

func TestSinkCapturePersistsLifecycleEventKind(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New() error = %v", err)
	}
	defer db.Close()

	startedAt := time.Date(2026, 11, 2, 9, 5, 0, 0, time.UTC)
	mock.ExpectExec(regexp.QuoteMeta(`INSERT INTO llm_usage_event (`)).
		WithArgs(
			"evt-hold", "acct_1", "prof_1", "user_123", "openai", "gpt-4o-mini", "held-prompt",
			startedAt, startedAt, time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC),
			int64(0), int64(0), int64(0), int64(0), int64(0), int64(0), 0,
			"", "", "", "", "", `{"capture_source":"shared_llm"}`, int64(7), "", "", int64(9),
			"llm_hold",
		).
		WillReturnResult(sqlmock.NewResult(1, 1))

	sink := &Sink{DB: db, WorkspaceTZ: time.UTC, NewID: func() string { return "evt-hold" }}
	_, err = sink.Capture(context.Background(), sharedllm.UsageCaptureRecord{
		AccountID: "acct_1", ProfileID: "prof_1", UserID: "user_123", Provider: sharedllm.ProviderOpenAI,
		ModelName: "gpt-4o-mini", PromptName: "held-prompt", RequestStartedAt: startedAt, RequestFinishedAt: startedAt,
		RecordID: 7, RunID: 9, EventKind: "llm_hold",
	})
	if err != nil {
		t.Fatalf("Capture() error = %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("sql expectations: %v", err)
	}
}

func TestSinkCaptureMergesCallerSuppliedMetadataIntoMetadataJSON(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New() error = %v", err)
	}
	defer db.Close()

	startedAt := time.Date(2026, 7, 6, 13, 30, 0, 0, time.UTC)
	finishedAt := startedAt.Add(1500 * time.Millisecond)
	tmpDir := t.TempDir()

	mock.ExpectExec(regexp.QuoteMeta(`INSERT INTO llm_usage_event (
    id, account_id, profile_id, user_id, provider, model_name, prompt_name,
    request_started_at, request_finished_at, workspace_day,
    input_tokens, output_tokens, total_tokens, prompt_cache_hit_tokens, prompt_cache_miss_tokens, latency_ms, http_status,
    error_message, raw_response, input_body_ref, output_body_ref, provider_request_id, metadata_json,
    record_id, call_reason, call_loc, run_id, event_kind
) VALUES (
    $1, $2, $3, $4, $5, $6, $7,
    $8, $9, $10,
    $11, $12, $13, $14, $15, $16, $17,
    $18, $19, $20, $21, $22, $23::jsonb,
    $24, $25, $26, $27, $28
)`)).
		WithArgs(
			"evt-test-meta",
			"acct_1",
			"prof_1",
			"usr_meta",
			"openai_compatible",
			"deepseek-chat",
			"review-provision",
			startedAt,
			finishedAt,
			time.Date(2026, 7, 6, 0, 0, 0, 0, time.UTC),
			int64(0),
			int64(0),
			int64(0),
			int64(0),
			int64(0),
			int64(1500),
			0,
			"",
			"",
			"",
			"",
			"",
			`{"capture_source":"shared_llm","provision_id":"244-prv-2","run_id":123}`,
			int64(901),
			"review-provision",
			"MID-20260706-0001",
			nil,
			"request",
		).
		WillReturnResult(sqlmock.NewResult(1, 1))

	sink := &Sink{
		DB:            db,
		ArchiveRoot:   tmpDir,
		WorkspaceTZ:   time.UTC,
		NewID:         func() string { return "evt-test-meta" },
		Now:           func() time.Time { return finishedAt },
		DefaultStatus: 0,
	}

	record := sharedllm.UsageCaptureRecord{
		AccountID:         "acct_1",
		ProfileID:         "prof_1",
		UserID:            "usr_meta",
		Provider:          sharedllm.ProviderOpenAICompatible,
		ModelName:         "deepseek-chat",
		PromptName:        "review-provision",
		RequestStartedAt:  startedAt,
		RequestFinishedAt: finishedAt,
		RecordID:          901,
		CallReason:        "review-provision",
		CallLoc:           "MID-20260706-0001",
		Metadata:          map[string]any{"run_id": int64(123), "provision_id": "244-prv-2"},
	}

	if _, err := sink.Capture(context.Background(), record); err != nil {
		t.Fatalf("Capture() error = %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("sql expectations: %v", err)
	}
}

func TestSinkCapturePersistsWithoutAccountProfileLinkage(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New() error = %v", err)
	}
	defer db.Close()

	startedAt := time.Date(2026, 6, 19, 9, 59, 0, 0, time.UTC)
	finishedAt := time.Date(2026, 6, 19, 10, 0, 0, 0, time.UTC)
	archiveRoot := t.TempDir()
	mock.ExpectExec(regexp.QuoteMeta(`INSERT INTO llm_usage_event (`)).
		WithArgs(
			"evt-test-2", nil, nil, "usr_2", "openai", "gpt-4o-mini", "no-account-yet",
			startedAt, finishedAt, time.Date(2026, 6, 19, 0, 0, 0, 0, time.UTC),
			int64(0), int64(0), int64(0), int64(0), int64(0), int64(60000), 0,
			"",
			"",
			filepath.Join("2026", "2026-06", "2026-06-19", "account-unknown", "bodies", "evt-test-2-input.json.gz"),
			filepath.Join("2026", "2026-06", "2026-06-19", "account-unknown", "bodies", "evt-test-2-output.json.gz"),
			"", `{"capture_source":"shared_llm"}`, nil, "", "", nil,
			"request",
		).
		WillReturnResult(sqlmock.NewResult(1, 1))

	sink := &Sink{
		DB:          db,
		ArchiveRoot: archiveRoot,
		WorkspaceTZ: time.UTC,
		NewID:       func() string { return "evt-test-2" },
		Now:         func() time.Time { return finishedAt },
	}

	record := sharedllm.UsageCaptureRecord{
		UserID:           "usr_2",
		Provider:         sharedllm.ProviderOpenAI,
		ModelName:        "gpt-4o-mini",
		PromptName:       "no-account-yet",
		RequestStartedAt: startedAt,
		InputBody:        []byte(`{"messages":[{"role":"user","content":"hi"}]}`),
		OutputBody:       []byte(`{"content":"hello"}`),
	}

	if _, err := sink.Capture(context.Background(), record); err != nil {
		t.Fatalf("Capture() error = %v", err)
	}

	inputPath := filepath.Join(sink.ArchiveRoot, "2026", "2026-06", "2026-06-19", "account-unknown", "bodies", "evt-test-2-input.json.gz")
	if _, err := sharedllm.ReadGzipFile(inputPath); err != nil {
		t.Fatalf("expected archive for unknown account, got error %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("sql expectations: %v", err)
	}
}

func TestSinkCaptureResolvesAccountProfileUsingBaseURLAndAPIKey(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New() error = %v", err)
	}
	defer db.Close()

	startedAt := time.Date(2026, 6, 19, 13, 30, 0, 0, time.UTC)
	finishedAt := startedAt.Add(2 * time.Second)
	tmpDir := t.TempDir()

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT id, provider
FROM llm_account
WHERE LOWER(TRIM(TRAILING '/' FROM base_url)) = LOWER(TRIM(TRAILING '/' FROM $1))
  AND api_key_ref = $2
ORDER BY created_at ASC, id ASC
LIMIT 1`)).
		WithArgs("http://127.0.0.1:18083", "").
		WillReturnRows(sqlmock.NewRows([]string{"id", "provider"}).AddRow("acct_22", "local"))
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT id
FROM llm_account_model_profile
WHERE account_id = $1
  AND LOWER(profile_name) = LOWER($2)
LIMIT 1`)).
		WithArgs("acct_22", "bge-m3-llama-cpp").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow("prof_33"))

	mock.ExpectExec(regexp.QuoteMeta(`INSERT INTO llm_usage_event (
    id, account_id, profile_id, user_id, provider, model_name, prompt_name,
    request_started_at, request_finished_at, workspace_day,
    input_tokens, output_tokens, total_tokens, prompt_cache_hit_tokens, prompt_cache_miss_tokens, latency_ms, http_status,
    error_message, raw_response, input_body_ref, output_body_ref, provider_request_id, metadata_json,
    record_id, call_reason, call_loc, run_id, event_kind
) VALUES (
    $1, $2, $3, $4, $5, $6, $7,
    $8, $9, $10,
    $11, $12, $13, $14, $15, $16, $17,
    $18, $19, $20, $21, $22, $23::jsonb,
    $24, $25, $26, $27, $28
)`)).
		WithArgs(
			"evt-test-3",
			"acct_22",
			"prof_33",
			"usr_3",
			"local",
			"bge-m3-mac",
			"extract-provisions-v1",
			startedAt,
			finishedAt,
			time.Date(2026, 6, 19, 0, 0, 0, 0, time.UTC),
			int64(9),
			int64(4),
			int64(13),
			int64(0),
			int64(0),
			int64(2000),
			0,
			"",
			"",
			filepath.Join("2026", "2026-06", "2026-06-19", "account-acct_22", "bodies", "evt-test-3-input.json.gz"),
			filepath.Join("2026", "2026-06", "2026-06-19", "account-acct_22", "bodies", "evt-test-3-output.json.gz"),
			"req_lookup_1",
			`{"capture_source":"shared_llm"}`,
			nil,
			"",
			"",
			nil,
			"request",
		).
		WillReturnResult(sqlmock.NewResult(1, 1))

	sink := &Sink{
		DB:            db,
		ArchiveRoot:   tmpDir,
		WorkspaceTZ:   time.UTC,
		NewID:         func() string { return "evt-test-3" },
		Now:           func() time.Time { return finishedAt },
		DefaultStatus: 0,
	}

	record := sharedllm.UsageCaptureRecord{
		UserID:            "usr_3",
		Provider:          sharedllm.ProviderOpenAICompatible,
		BaseURL:           "http://127.0.0.1:18083",
		APIKey:            "",
		ProfileName:       "bge-m3-llama-cpp",
		ModelName:         "bge-m3-mac",
		PromptName:        "extract-provisions-v1",
		RequestStartedAt:  startedAt,
		RequestFinishedAt: finishedAt,
		InputTokens:       9,
		OutputTokens:      4,
		TotalTokens:       13,
		ProviderRequestID: "req_lookup_1",
		InputBody:         []byte(`{"messages":[{"role":"user","content":"hi"}]}`),
		OutputBody:        []byte(`{"content":"hello"}`),
	}

	if _, err := sink.Capture(context.Background(), record); err != nil {
		t.Fatalf("Capture() error = %v", err)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("sql expectations: %v", err)
	}
}

func TestResolveAccountKeepsAccountWhenNoProfileMatches(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New() error = %v", err)
	}
	defer db.Close()

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT id, provider
FROM llm_account
WHERE LOWER(TRIM(TRAILING '/' FROM base_url)) = LOWER(TRIM(TRAILING '/' FROM $1))
  AND api_key_ref = $2
ORDER BY created_at ASC, id ASC
LIMIT 1`)).
		WithArgs("http://127.0.0.1:18083", "").
		WillReturnRows(sqlmock.NewRows([]string{"id", "provider"}).AddRow("acct_local", "local"))
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT id
FROM llm_account_model_profile
WHERE account_id = $1
  AND LOWER(profile_name) = LOWER($2)
LIMIT 1`)).
		WithArgs("acct_local", "bge-m3-llama-cpp").
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT id
FROM llm_account_model_profile
WHERE account_id = $1
  AND LOWER(model_name) = LOWER($2)
LIMIT 1`)).
		WithArgs("acct_local", "bge-m3-mac").
		WillReturnRows(sqlmock.NewRows([]string{"id"}))

	sink := &Sink{DB: db}
	accountID, profileID, provider, err := sink.resolveAccountProfileIDs(context.Background(), sharedllm.UsageCaptureRecord{
		Provider:    sharedllm.ProviderOpenAICompatible,
		BaseURL:     "http://127.0.0.1:18083",
		APIKey:      "",
		ProfileName: "bge-m3-llama-cpp",
		ModelName:   "bge-m3-mac",
	})
	if err != nil {
		t.Fatalf("resolveAccountProfileIDs() error = %v", err)
	}
	if accountID != "acct_local" || profileID != "" || provider != "local" {
		t.Fatalf("resolveAccountProfileIDs() = (%q, %q, %q), want (%q, %q, %q)", accountID, profileID, provider, "acct_local", "", "local")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("sql expectations: %v", err)
	}
}

func TestSinkCaptureResolvesAccountProfileWhenBaseURLTrailingSlashDiffers(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New() error = %v", err)
	}
	defer db.Close()

	startedAt := time.Date(2026, 6, 19, 13, 30, 0, 0, time.UTC)
	finishedAt := startedAt.Add(2 * time.Second)
	tmpDir := t.TempDir()

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT id, provider
FROM llm_account
WHERE LOWER(TRIM(TRAILING '/' FROM base_url)) = LOWER(TRIM(TRAILING '/' FROM $1))
  AND api_key_ref = $2
ORDER BY created_at ASC, id ASC
LIMIT 1`)).
		WithArgs("https://api.deepseek.com/", "sk-live").
		WillReturnRows(sqlmock.NewRows([]string{"id", "provider"}).AddRow("acct_22", "deepseek"))
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT id
FROM llm_account_model_profile
WHERE account_id = $1
  AND LOWER(profile_name) = LOWER($2)
LIMIT 1`)).
		WithArgs("acct_22", "deepseek-prod").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow("prof_33"))

	mock.ExpectExec(regexp.QuoteMeta(`INSERT INTO llm_usage_event (
    id, account_id, profile_id, user_id, provider, model_name, prompt_name,
    request_started_at, request_finished_at, workspace_day,
    input_tokens, output_tokens, total_tokens, prompt_cache_hit_tokens, prompt_cache_miss_tokens, latency_ms, http_status,
    error_message, raw_response, input_body_ref, output_body_ref, provider_request_id, metadata_json,
    record_id, call_reason, call_loc, run_id, event_kind
) VALUES (
    $1, $2, $3, $4, $5, $6, $7,
    $8, $9, $10,
    $11, $12, $13, $14, $15, $16, $17,
    $18, $19, $20, $21, $22, $23::jsonb,
    $24, $25, $26, $27, $28
)`)).
		WithArgs(
			"evt-test-4",
			"acct_22",
			"prof_33",
			"usr_4",
			"deepseek",
			"deepseek-chat",
			"extract-provisions-v1",
			startedAt,
			finishedAt,
			time.Date(2026, 6, 19, 0, 0, 0, 0, time.UTC),
			int64(9),
			int64(4),
			int64(13),
			int64(0),
			int64(0),
			int64(2000),
			0,
			"",
			"",
			filepath.Join("2026", "2026-06", "2026-06-19", "account-acct_22", "bodies", "evt-test-4-input.json.gz"),
			filepath.Join("2026", "2026-06", "2026-06-19", "account-acct_22", "bodies", "evt-test-4-output.json.gz"),
			"req_lookup_2",
			`{"capture_source":"shared_llm"}`,
			nil,
			"",
			"",
			nil,
			"request",
		).
		WillReturnResult(sqlmock.NewResult(1, 1))

	sink := &Sink{
		DB:            db,
		ArchiveRoot:   tmpDir,
		WorkspaceTZ:   time.UTC,
		NewID:         func() string { return "evt-test-4" },
		Now:           func() time.Time { return finishedAt },
		DefaultStatus: 0,
	}

	record := sharedllm.UsageCaptureRecord{
		UserID:            "usr_4",
		Provider:          sharedllm.ProviderID("deepseek"),
		BaseURL:           "https://api.deepseek.com/",
		APIKey:            "sk-live",
		ProfileName:       "deepseek-prod",
		ModelName:         "deepseek-chat",
		PromptName:        "extract-provisions-v1",
		RequestStartedAt:  startedAt,
		RequestFinishedAt: finishedAt,
		InputTokens:       9,
		OutputTokens:      4,
		TotalTokens:       13,
		ProviderRequestID: "req_lookup_2",
		InputBody:         []byte(`{"messages":[{"role":"user","content":"hi"}]}`),
		OutputBody:        []byte(`{"content":"hello"}`),
	}

	if _, err := sink.Capture(context.Background(), record); err != nil {
		t.Fatalf("Capture() error = %v", err)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("sql expectations: %v", err)
	}
}

func TestSinkCaptureResolvesAccountProfileByModelNameFallback(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New() error = %v", err)
	}
	defer db.Close()

	startedAt := time.Date(2026, 6, 19, 13, 30, 0, 0, time.UTC)
	finishedAt := startedAt.Add(2 * time.Second)
	tmpDir := t.TempDir()

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT id, provider
FROM llm_account
WHERE LOWER(TRIM(TRAILING '/' FROM base_url)) = LOWER(TRIM(TRAILING '/' FROM $1))
  AND api_key_ref = $2
ORDER BY created_at ASC, id ASC
LIMIT 1`)).
		WithArgs("https://api.deepseek.com", "sk-live").
		WillReturnRows(sqlmock.NewRows([]string{"id", "provider"}).AddRow("acct_44", "deepseek"))
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT id
FROM llm_account_model_profile
WHERE account_id = $1
  AND LOWER(profile_name) = LOWER($2)
LIMIT 1`)).
		WithArgs("acct_44", "missing-profile").
		WillReturnRows(sqlmock.NewRows([]string{"id"}))

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT id
FROM llm_account_model_profile
WHERE account_id = $1
  AND LOWER(model_name) = LOWER($2)
LIMIT 1`)).
		WithArgs("acct_44", "deepseek-v4-flash").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow("prof_55"))

	mock.ExpectExec(regexp.QuoteMeta(`INSERT INTO llm_usage_event (
    id, account_id, profile_id, user_id, provider, model_name, prompt_name,
    request_started_at, request_finished_at, workspace_day,
    input_tokens, output_tokens, total_tokens, prompt_cache_hit_tokens, prompt_cache_miss_tokens, latency_ms, http_status,
    error_message, raw_response, input_body_ref, output_body_ref, provider_request_id, metadata_json,
    record_id, call_reason, call_loc, run_id, event_kind
) VALUES (
    $1, $2, $3, $4, $5, $6, $7,
    $8, $9, $10,
    $11, $12, $13, $14, $15, $16, $17,
    $18, $19, $20, $21, $22, $23::jsonb,
    $24, $25, $26, $27, $28
)`)).
		WithArgs(
			"evt-test-5",
			"acct_44",
			"prof_55",
			"usr_5",
			"deepseek",
			"deepseek-v4-flash",
			"extract-products-v2",
			startedAt,
			finishedAt,
			time.Date(2026, 6, 19, 0, 0, 0, 0, time.UTC),
			int64(6),
			int64(7),
			int64(13),
			int64(0),
			int64(0),
			int64(2000),
			0,
			"",
			"",
			filepath.Join("2026", "2026-06", "2026-06-19", "account-acct_44", "bodies", "evt-test-5-input.json.gz"),
			filepath.Join("2026", "2026-06", "2026-06-19", "account-acct_44", "bodies", "evt-test-5-output.json.gz"),
			"req_lookup_3",
			`{"capture_source":"shared_llm"}`,
			nil,
			"",
			"",
			nil,
			"request",
		).
		WillReturnResult(sqlmock.NewResult(1, 1))

	sink := &Sink{
		DB:            db,
		ArchiveRoot:   tmpDir,
		WorkspaceTZ:   time.UTC,
		NewID:         func() string { return "evt-test-5" },
		Now:           func() time.Time { return finishedAt },
		DefaultStatus: 0,
	}

	record := sharedllm.UsageCaptureRecord{
		UserID:            "usr_5",
		Provider:          sharedllm.ProviderID("deepseek"),
		BaseURL:           "https://api.deepseek.com",
		APIKey:            "sk-live",
		ProfileName:       "missing-profile",
		ModelName:         "deepseek-v4-flash",
		PromptName:        "extract-products-v2",
		RequestStartedAt:  startedAt,
		RequestFinishedAt: finishedAt,
		InputTokens:       6,
		OutputTokens:      7,
		TotalTokens:       13,
		ProviderRequestID: "req_lookup_3",
		InputBody:         []byte(`{"messages":[{"role":"user","content":"hi"}]}`),
		OutputBody:        []byte(`{"content":"hello"}`),
	}

	if _, err := sink.Capture(context.Background(), record); err != nil {
		t.Fatalf("Capture() error = %v", err)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("sql expectations: %v", err)
	}
}

func TestBalanceProfileResolvesConfiguredProfileName(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectQuery("SELECT id, provider FROM llm_account").WithArgs("https://api.deepseek.com", "key").WillReturnRows(sqlmock.NewRows([]string{"id", "provider"}).AddRow("acct", "deepseek"))
	mock.ExpectQuery("SELECT id FROM llm_account_model_profile.*LOWER\\(model_name\\)").WithArgs("acct", "deepseek-flash-processor").WillReturnError(sql.ErrNoRows)
	mock.ExpectQuery("SELECT id FROM llm_account_model_profile.*LOWER\\(profile_name\\)").WithArgs("acct", "deepseek-flash-processor").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow("profile"))
	sink := &Sink{DB: db}
	_, profile, _, err := sink.resolveAccountProfileIDs(context.Background(), sharedllm.UsageCaptureRecord{BaseURL: "https://api.deepseek.com", APIKey: "key", ModelName: "deepseek-flash-processor", CallReason: "provider_balance"})
	if err != nil || profile != "profile" {
		t.Fatalf("profile = %q, error = %v", profile, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

// A usage write that runs out of time logs the pool's counts; the write error still reaches
// the caller unchanged (ChenWeb#13).
func TestSinkCaptureTimeoutLogsPoolStateAndReturnsError(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New() error = %v", err)
	}
	defer db.Close()

	startedAt := time.Date(2026, 11, 28, 9, 58, 0, 0, time.UTC)
	mock.ExpectExec(regexp.QuoteMeta(`INSERT INTO llm_usage_event (`)).
		WillReturnError(context.DeadlineExceeded)

	sink := &Sink{DB: db, WorkspaceTZ: time.UTC, NewID: func() string { return "evt-timeout" }}
	_, err = sink.Capture(context.Background(), sharedllm.UsageCaptureRecord{
		AccountID: "acct_1", ProfileID: "prof_1", UserID: "user_123", Provider: sharedllm.ProviderOpenAI,
		ModelName: "bge-m3", PromptName: "p", RequestStartedAt: startedAt, RequestFinishedAt: startedAt,
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Capture() error = %v, want context deadline exceeded", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("sql expectations: %v", err)
	}
}

func TestUsageWarningsIncludePersistedEventID(t *testing.T) {
	for _, saved := range []bool{true, false} {
		t.Run(fmt.Sprint(saved), func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			expect := mock.ExpectExec("INSERT INTO llm_usage_event")
			if saved {
				expect.WillReturnResult(sqlmock.NewResult(1, 1))
			} else {
				expect.WillReturnError(errors.New("database unavailable"))
			}
			var alerts []loggerutil.AlertRecord
			loggerutil.SetAlertSink(func(r loggerutil.AlertRecord) { alerts = append(alerts, r) })
			t.Cleanup(func() { loggerutil.SetAlertSink(nil) })
			sink := &Sink{DB: db, NewID: func() string { return "llm-test-saved" }}
			id, err := sink.Capture(context.Background(), sharedllm.UsageCaptureRecord{UserID: "test-user", ModelName: "test-model"})
			if (err == nil) != saved {
				t.Fatalf("unexpected capture error: %v", err)
			}
			if len(alerts) != 1 {
				t.Fatalf("got %d alerts, want linkage warning", len(alerts))
			}
			want := "public.llm_usage_event IDs: llm-test-saved"
			if !saved {
				want = "public.llm_usage_event ID: unavailable"
			}
			if !strings.Contains(alerts[0].Message, want) || alerts[0].Attrs["llm_usage_event_id"] != id {
				t.Errorf("warning lost persistence outcome: %+v", alerts[0])
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

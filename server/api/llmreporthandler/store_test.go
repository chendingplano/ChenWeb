package llmreporthandler

import (
	"context"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestStoreListDailyReports(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New() error = %v", err)
	}
	defer db.Close()

	rows := sqlmock.NewRows([]string{
		"account_id", "account_name", "workspace_day", "timezone_name", "opening_balance", "closing_balance",
		"spend_amount", "currency_code", "input_tokens", "output_tokens", "total_tokens",
		"request_count", "reconciliation_status",
	}).AddRow(
		"acct_1", "deepseek:api.deepseek.com", time.Date(2026, 6, 19, 0, 0, 0, 0, time.UTC), "America/Chicago",
		25.5, 19.25, 6.25, "USD", 1000, 250, 1250, 8, "provider_verified",
	)

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT report.account_id, acct.account_name, report.workspace_day, report.timezone_name, report.opening_balance, report.closing_balance,
spend_amount, currency_code, input_tokens, output_tokens, total_tokens, request_count, reconciliation_status
FROM llm_daily_account_report report
JOIN llm_account acct ON acct.id = report.account_id
ORDER BY report.workspace_day DESC, acct.account_name ASC
LIMIT $1`)).WithArgs(30).WillReturnRows(rows)

	store := NewStore(db)
	got, err := store.ListDailyReports(context.Background(), 30)
	if err != nil {
		t.Fatalf("ListDailyReports() error = %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("len(ListDailyReports()) = %d, want 1", len(got))
	}
	if got[0].SpendAmount != 6.25 || got[0].RequestCount != 8 || got[0].AccountName != "deepseek:api.deepseek.com" {
		t.Fatalf("unexpected report = %+v", got[0])
	}
}

func TestStoreListUsageEvents(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New() error = %v", err)
	}
	defer db.Close()

	rows := sqlmock.NewRows([]string{
		"id", "account_id", "account_name", "profile_id", "record_id", "provider", "model_name", "prompt_name", "call_reason", "call_loc",
		"request_started_at", "input_tokens", "output_tokens", "total_tokens", "prompt_cache_hit_tokens", "prompt_cache_miss_tokens", "latency_ms", "error_message",
		"event_kind",
	}).AddRow(
		"evt_1", "acct_1", "deepseek:api.deepseek.com", "prof_1", 88, "deepseek", "deepseek-v4-flash", "extract-products-v2", "extract_products", "MID-CWB-TEST",
		time.Date(2026, 6, 19, 12, 0, 0, 0, time.UTC), 100, 25, 125, 80, 20, 3200, "", "request",
	).AddRow(
		"evt_2", "acct_1", "deepseek:api.deepseek.com", "", nil, "deepseek", "deepseek-v4-flash", "extract-products-v2", "extract_products", "MID-CWB-TEST",
		time.Date(2026, 6, 19, 11, 0, 0, 0, time.UTC), 100, 25, 125, 80, 20, 3200, "", "request",
	)

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT evt.id, evt.account_id, acct.account_name, COALESCE(evt.profile_id, ''), evt.record_id, evt.provider, evt.model_name, evt.prompt_name,
evt.call_reason, evt.call_loc, request_started_at, input_tokens, output_tokens, total_tokens, prompt_cache_hit_tokens, prompt_cache_miss_tokens, latency_ms, error_message,
evt.event_kind
FROM llm_usage_event evt
JOIN llm_account acct ON acct.id = evt.account_id
ORDER BY evt.request_started_at DESC
LIMIT $1`)).WithArgs(50).WillReturnRows(rows)

	store := NewStore(db)
	got, err := store.ListUsageEvents(context.Background(), 50)
	if err != nil {
		t.Fatalf("ListUsageEvents() error = %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("len(ListUsageEvents()) = %d, want 2", len(got))
	}
	if got[0].ModelName != "deepseek-v4-flash" || got[0].TotalTokens != 125 || got[0].PromptCacheHitTokens != 80 || got[0].PromptCacheMissTokens != 20 || got[0].AccountName != "deepseek:api.deepseek.com" || got[0].RecordID == nil || *got[0].RecordID != 88 || got[0].CallLoc != "MID-CWB-TEST" {
		t.Fatalf("unexpected usage event = %+v", got[0])
	}
	if got[1].ProfileID != "" || got[1].RecordID != nil {
		t.Fatalf("unexpected unresolved usage event = %+v", got[1])
	}
}

func TestStoreListUsageEventsAdminNoFilters(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New() error = %v", err)
	}
	defer db.Close()

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT COUNT(*) FROM llm_usage_event evt`)).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))

	rows := sqlmock.NewRows([]string{
		"id", "account_id", "account_name", "profile_id", "record_id", "run_id", "provider", "model_name", "prompt_name", "call_reason", "call_loc",
		"request_started_at", "input_tokens", "output_tokens", "total_tokens", "prompt_cache_hit_tokens", "prompt_cache_miss_tokens", "latency_ms", "error_message",
		"input_body_ref", "output_body_ref", "metadata_json", "event_kind",
	}).AddRow(
		"evt_1", "acct_1", "deepseek:api.deepseek.com", "prof_1", 88, 902, "deepseek", "deepseek-v4-flash", "extract-products-v2", "extract_products", "MID-CWB-TEST",
		time.Date(2026, 6, 19, 12, 0, 0, 0, time.UTC), 100, 25, 125, 80, 20, 3200, "",
		"llm-abc-input.json.gz", "llm-abc-output.json.gz", []byte(`{"capture_source":"shared_llm"}`), "llm_hold",
	)

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT evt.id, evt.account_id, acct.account_name, evt.profile_id, evt.record_id, evt.run_id,
evt.provider, evt.model_name, evt.prompt_name, evt.call_reason, evt.call_loc,
evt.request_started_at, evt.input_tokens, evt.output_tokens, evt.total_tokens,
evt.prompt_cache_hit_tokens, evt.prompt_cache_miss_tokens, evt.latency_ms, evt.error_message,
COALESCE(evt.input_body_ref, ''), COALESCE(evt.output_body_ref, ''), COALESCE(evt.metadata_json, '{}'::jsonb),
evt.event_kind
FROM llm_usage_event evt
LEFT JOIN llm_account acct ON acct.id = evt.account_id
ORDER BY evt.request_started_at DESC
LIMIT $1 OFFSET $2`)).WithArgs(50, 0).WillReturnRows(rows)

	store := NewStore(db)
	got, total, err := store.ListUsageEventsAdmin(context.Background(), 1, 50, UsageEventAdminFilters{})
	if err != nil {
		t.Fatalf("ListUsageEventsAdmin() error = %v", err)
	}
	if total != 1 || len(got) != 1 {
		t.Fatalf("ListUsageEventsAdmin() total=%d len=%d, want 1/1", total, len(got))
	}
	if got[0].ModelName != "deepseek-v4-flash" || string(got[0].MetadataJSON) != `{"capture_source":"shared_llm"}` {
		t.Fatalf("unexpected admin usage event = %+v", got[0])
	}
	if got[0].EventKind != "llm_hold" {
		t.Fatalf("unexpected admin usage event kind = %q", got[0].EventKind)
	}
	if got[0].RunID == nil || *got[0].RunID != 902 {
		t.Fatalf("unexpected admin usage event RunID = %+v", got[0].RunID)
	}
}

func TestStoreListUsageEventsAdminWithFilters(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New() error = %v", err)
	}
	defer db.Close()

	inTokMin := int64(10)
	filters := UsageEventAdminFilters{
		Model:      "deepseek",
		CallReason: "extract_products",
		InTokMin:   &inTokMin,
		MetaKey:    "capture_source",
		MetaValue:  "shared_llm",
	}

	whereClause := ` WHERE evt.model_name ILIKE '%' || $1 || '%' AND evt.call_reason ILIKE '%' || $2 || '%' AND evt.input_tokens >= $3 AND evt.metadata_json ->> $4 ILIKE '%' || $5 || '%'`

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT COUNT(*) FROM llm_usage_event evt`+whereClause)).
		WithArgs("deepseek", "extract_products", inTokMin, "capture_source", "shared_llm").
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT evt.id, evt.account_id, acct.account_name, evt.profile_id, evt.record_id, evt.run_id,
evt.provider, evt.model_name, evt.prompt_name, evt.call_reason, evt.call_loc,
evt.request_started_at, evt.input_tokens, evt.output_tokens, evt.total_tokens,
evt.prompt_cache_hit_tokens, evt.prompt_cache_miss_tokens, evt.latency_ms, evt.error_message,
COALESCE(evt.input_body_ref, ''), COALESCE(evt.output_body_ref, ''), COALESCE(evt.metadata_json, '{}'::jsonb),
evt.event_kind
FROM llm_usage_event evt
LEFT JOIN llm_account acct ON acct.id = evt.account_id`+whereClause+`
ORDER BY evt.request_started_at DESC
LIMIT $6 OFFSET $7`)).
		WithArgs("deepseek", "extract_products", inTokMin, "capture_source", "shared_llm", 50, 0).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "account_id", "account_name", "profile_id", "record_id", "run_id", "provider", "model_name", "prompt_name", "call_reason", "call_loc",
			"request_started_at", "input_tokens", "output_tokens", "total_tokens", "prompt_cache_hit_tokens", "prompt_cache_miss_tokens", "latency_ms", "error_message",
			"input_body_ref", "output_body_ref", "metadata_json", "event_kind",
		}))

	store := NewStore(db)
	got, total, err := store.ListUsageEventsAdmin(context.Background(), 1, 50, filters)
	if err != nil {
		t.Fatalf("ListUsageEventsAdmin() error = %v", err)
	}
	if total != 0 || len(got) != 0 {
		t.Fatalf("ListUsageEventsAdmin() total=%d len=%d, want 0/0", total, len(got))
	}
}

func TestBuildUsageEventAdminOrderBy(t *testing.T) {
	tests := []struct {
		sortBy  string
		sortDir string
		want    string
	}{
		{"", "", "ORDER BY evt.request_started_at DESC"},
		{"invalid_col", "asc", "ORDER BY evt.request_started_at DESC"},
		{"started_at", "asc", "ORDER BY evt.request_started_at ASC"},
		{"started_at", "desc", "ORDER BY evt.request_started_at DESC"},
		{"latency", "desc", "ORDER BY evt.latency_ms DESC, evt.request_started_at DESC"},
		{"in_tok", "asc", "ORDER BY evt.input_tokens ASC, evt.request_started_at DESC"},
		{"run_id", "desc", "ORDER BY evt.run_id DESC NULLS LAST, evt.request_started_at DESC"},
	}
	for _, tc := range tests {
		if got := buildUsageEventAdminOrderBy(tc.sortBy, tc.sortDir); got != tc.want {
			t.Errorf("buildUsageEventAdminOrderBy(%q, %q) = %q, want %q", tc.sortBy, tc.sortDir, got, tc.want)
		}
	}
}

func TestStoreListModelActivityReports(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New() error = %v", err)
	}
	defer db.Close()

	rows := sqlmock.NewRows([]string{
		"provider", "model_name", "api_key_ref", "currency_code", "workspace_day", "spend_amount", "prompt_cache_hit_tokens", "prompt_cache_miss_tokens", "output_tokens", "total_tokens",
		"prompt_cache_hit_tokens_peak", "prompt_cache_hit_tokens_offpeak", "prompt_cache_miss_tokens_peak", "prompt_cache_miss_tokens_offpeak", "output_tokens_peak", "output_tokens_offpeak",
		"request_count",
	}).AddRow(
		"deepseek", "deepseek-v4-flash", "sk-deepseek", "CNY", "2026-06-20", 11.88, int64(1200000), int64(1725804), int64(3975685), int64(6901489),
		int64(700000), int64(500000), int64(1000000), int64(725804), int64(2200000), int64(1775685),
		int64(1380),
	)

	mock.ExpectQuery(`WITH recent_days AS`).WithArgs(30, nil, nil, "", nil).WillReturnRows(rows)

	store := NewStore(db)
	got, err := store.ListModelActivityReports(context.Background(), 30, ModelActivityReportFilters{})
	if err != nil {
		t.Fatalf("ListModelActivityReports() error = %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("len(ListModelActivityReports()) = %d, want 1", len(got))
	}
	if got[0].ModelName != "deepseek-v4-flash" || got[0].APIKeyName != "sk-deepseek" || got[0].PromptCacheHitTokens != 1200000 || got[0].PromptCacheMissTokens != 1725804 || got[0].WorkspaceDay != "2026-06-20" || got[0].SpendAmount != 11.88 || got[0].RequestCount != 1380 {
		t.Fatalf("unexpected model report = %+v", got[0])
	}
}

func TestStoreListModelActivityReportsHourly(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New() error = %v", err)
	}
	defer db.Close()

	rows := sqlmock.NewRows([]string{
		"provider", "model_name", "api_key_ref", "currency_code", "workspace_day", "spend_amount", "prompt_cache_hit_tokens", "prompt_cache_miss_tokens", "output_tokens", "total_tokens",
		"prompt_cache_hit_tokens_peak", "prompt_cache_hit_tokens_offpeak", "prompt_cache_miss_tokens_peak", "prompt_cache_miss_tokens_offpeak", "output_tokens_peak", "output_tokens_offpeak", "request_count",
	}).AddRow(
		"deepseek", "deepseek-v4-flash", "sk-deepseek", "USD", "2026-06-20 14:00:00", 0, int64(100), int64(20), int64(30), int64(150),
		int64(0), int64(100), int64(0), int64(20), int64(0), int64(30), int64(1),
	)

	from := time.Date(2026, 6, 20, 0, 0, 0, 0, time.UTC)
	mock.ExpectQuery(`(?s)WITH recent_days AS.*AND evt\.event_kind = 'request'`).WithArgs(30, from, from, "", nil, "").WillReturnRows(rows)

	store := NewStore(db)
	got, err := store.ListModelActivityReports(context.Background(), 30, ModelActivityReportFilters{
		From: &from, To: &from, Frequency: "hourly",
	})
	if err != nil {
		t.Fatalf("ListModelActivityReports() error = %v", err)
	}
	if len(got) != 1 || got[0].WorkspaceDay != "2026-06-20 14:00:00" {
		t.Fatalf("unexpected hourly report = %+v", got)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("sqlmock expectations: %v", err)
	}
}

func TestStoreListCurrentBalances(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New() error = %v", err)
	}
	defer db.Close()

	rows := sqlmock.NewRows([]string{
		"account_id", "account_name", "provider", "workspace_day", "captured_at", "balance_amount", "currency_code",
	}).AddRow(
		"acct_1", "deepseek:api.deepseek.com", "deepseek",
		time.Date(2026, 6, 20, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 6, 20, 15, 42, 19, 0, time.UTC),
		475.59, "CNY",
	)

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT snap.account_id, acct.account_name, acct.provider, snap.workspace_day,
snap.captured_at, snap.balance_amount, snap.currency_code
FROM llm_balance_snapshot snap
JOIN llm_account acct ON acct.id = snap.account_id
JOIN (
    SELECT account_id, MAX(captured_at) AS max_captured_at
    FROM llm_balance_snapshot
    GROUP BY account_id
) latest ON latest.account_id = snap.account_id AND latest.max_captured_at = snap.captured_at
ORDER BY snap.captured_at DESC, acct.account_name ASC
LIMIT $1`)).WithArgs(20).WillReturnRows(rows)

	store := NewStore(db)
	got, err := store.ListCurrentBalances(context.Background(), 20)
	if err != nil {
		t.Fatalf("ListCurrentBalances() error = %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("len(ListCurrentBalances()) = %d, want 1", len(got))
	}
	if got[0].BalanceAmount != 475.59 || got[0].CurrencyCode != "CNY" {
		t.Fatalf("unexpected balance row = %+v", got[0])
	}
}

func TestStoreGetTodaySummary(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New() error = %v", err)
	}
	defer db.Close()

	workspaceDay := time.Date(2026, 6, 20, 0, 0, 0, 0, time.UTC)

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT
COALESCE(SUM(spend_amount), 0),
COALESCE(MAX(NULLIF(currency_code, '')), 'USD')
FROM llm_daily_account_report
WHERE workspace_day = $1`)).
		WithArgs(workspaceDay).
		WillReturnRows(sqlmock.NewRows([]string{"spend_amount", "currency_code"}).AddRow(12.34, "CNY"))

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT
COALESCE(COUNT(*), 0),
COALESCE(SUM(total_tokens), 0),
COALESCE(SUM(CASE WHEN NULLIF(error_message, '') IS NOT NULL AND error_message NOT LIKE 'correcting call: %' THEN 1 ELSE 0 END), 0)
FROM llm_usage_event
WHERE workspace_day = $1
  AND event_kind = 'request'`)).
		WithArgs(workspaceDay).
		WillReturnRows(sqlmock.NewRows([]string{"request_count", "total_tokens", "error_count"}).AddRow(7, 4567, 2))

	store := NewStore(db)
	got, err := store.GetTodaySummary(context.Background(), workspaceDay, "America/Chicago")
	if err != nil {
		t.Fatalf("GetTodaySummary() error = %v", err)
	}
	if got.SpendAmount != 12.34 || got.CurrencyCode != "CNY" || got.RequestCount != 7 || got.TotalTokens != 4567 || got.ErrorCount != 2 {
		t.Fatalf("unexpected summary = %+v", got)
	}
	if got.WorkspaceDay != "2026-06-20" || got.TimezoneName != "America/Chicago" {
		t.Fatalf("unexpected summary metadata = %+v", got)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("sql expectations: %v", err)
	}
}

func TestStoreGenerateDailyUsageReport(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New() error = %v", err)
	}
	defer db.Close()

	workspaceDay := time.Date(2026, 6, 19, 0, 0, 0, 0, time.UTC)
	mock.ExpectExec(regexp.QuoteMeta(`INSERT INTO llm_daily_account_report (
    account_id, workspace_day, timezone_name, opening_balance, closing_balance, spend_amount, currency_code,
    input_tokens, output_tokens, total_tokens, request_count, reconciliation_status, source_kind
)
SELECT
    account_id,
    $1,
    $2,
    0,
    0,
    0,
    'USD',
    COALESCE(SUM(input_tokens), 0),
    COALESCE(SUM(output_tokens), 0),
    COALESCE(SUM(total_tokens), 0),
    COUNT(*),
    'usage_aggregated',
    'usage_events'
FROM llm_usage_event
WHERE workspace_day = $1
  AND account_id IS NOT NULL
  AND event_kind = 'request'
GROUP BY account_id
ON CONFLICT (account_id, workspace_day) DO UPDATE SET
    timezone_name = EXCLUDED.timezone_name,
    input_tokens = EXCLUDED.input_tokens,
    output_tokens = EXCLUDED.output_tokens,
    total_tokens = EXCLUDED.total_tokens,
    request_count = EXCLUDED.request_count,
    reconciliation_status = CASE
        WHEN llm_daily_account_report.reconciliation_status = 'provider_verified'
            THEN llm_daily_account_report.reconciliation_status
        ELSE EXCLUDED.reconciliation_status
    END,
    source_kind = CASE
        WHEN llm_daily_account_report.reconciliation_status = 'provider_verified'
            THEN llm_daily_account_report.source_kind
        ELSE EXCLUDED.source_kind
    END,
    updated_at = NOW()`)).
		WithArgs(workspaceDay, "America/Chicago").
		WillReturnResult(sqlmock.NewResult(0, 2))

	store := NewStore(db)
	got, err := store.GenerateDailyUsageReport(context.Background(), workspaceDay, "America/Chicago")
	if err != nil {
		t.Fatalf("GenerateDailyUsageReport() error = %v", err)
	}
	if got != 2 {
		t.Fatalf("GenerateDailyUsageReport() = %d, want 2", got)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("sql expectations: %v", err)
	}
}

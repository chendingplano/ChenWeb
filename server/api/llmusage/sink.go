package llmusage

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/chendingplano/deepdoc/server/cmd/config"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	sharedllm "github.com/chendingplano/shared/go/api/llm"
	"github.com/chendingplano/shared/go/api/loggerutil"
)

var sinkLogger = loggerutil.CreateDefaultLogger("LMU_07050001")

type Sink struct {
	DB            *sql.DB
	ArchiveRoot   string
	WorkspaceTZ   *time.Location
	NewID         func() string
	Now           func() time.Time
	DefaultStatus int
}

// newUsageEventID returns "llm-" plus 128 random bits. The previous 32-bit ID
// (ApiUtils.GenerateRequestID) collided on llm_usage_event_pkey once the table passed
// ~65k rows, losing the usage event (ChenWeb#12).
func newUsageEventID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "llm-" + strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return "llm-" + hex.EncodeToString(b[:])
}

func (s *Sink) Capture(ctx context.Context, record sharedllm.UsageCaptureRecord) (savedEventID string, resultErr error) {
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	finishedAt := record.RequestFinishedAt
	if finishedAt.IsZero() {
		finishedAt = now().UTC()
	}

	workspaceTZ := time.UTC
	if s.WorkspaceTZ != nil {
		workspaceTZ = s.WorkspaceTZ
	}
	startedAt := record.RequestStartedAt
	if startedAt.IsZero() {
		startedAt = finishedAt
	}
	workspaceDay := startedAt.In(workspaceTZ)
	workspaceDay = time.Date(workspaceDay.Year(), workspaceDay.Month(), workspaceDay.Day(), 0, 0, 0, 0, workspaceTZ)

	newID := newUsageEventID
	if s.NewID != nil {
		newID = s.NewID
	}
	eventID := newID()

	if s.DB != nil && (record.AccountID == "" || record.ProfileID == "") {
		accountID, profileID, provider, err := s.resolveAccountProfileIDs(ctx, record)
		if err != nil {
			s.logPoolStateOnTimeout(err, record)
			return "", err
		}
		if record.AccountID == "" {
			record.AccountID = accountID
		}
		if record.ProfileID == "" {
			record.ProfileID = profileID
		}
		if accountID != "" && provider != "" {
			record.Provider = sharedllm.ProviderID(provider)
		}
	}

	defer func() {
		if (record.AccountID == "" || record.ProfileID == "") && !isLocalModelHost(record.Metadata["host"]) {
			sinkLogger.Warn("llm usage event account/profile not fully resolved; event will be logged with available linkage (ChenWeb#25) (MID-20261214-90)",
				"llm_usage_event_id", savedEventID,
				"account_id", record.AccountID,
				"profile_id", record.ProfileID,
				"provider", string(record.Provider),
				"base_url", record.BaseURL,
				"model", record.ModelName,
				"profile_name", record.ProfileName,
				"prompt_name", record.PromptName,
				"call_loc", record.CallLoc,
			)
		}
	}()

	if s.DB == nil {
		return "", nil
	}

	paths := sharedllm.BuildUsageArchivePaths(s.ArchiveRoot, workspaceDay, record.AccountID, eventID)
	inputRef := ""
	outputRef := ""

	if len(record.InputBody) > 0 {
		if err := sharedllm.WriteGzipFile(paths.InputBodyPath, record.InputBody); err != nil {
			return "", err
		}
		inputRef = archiveRef(s.ArchiveRoot, paths.InputBodyPath)
	}
	if len(record.OutputBody) > 0 {
		if err := sharedllm.WriteGzipFile(paths.OutputBodyPath, record.OutputBody); err != nil {
			return "", err
		}
		outputRef = archiveRef(s.ArchiveRoot, paths.OutputBodyPath)
	}

	latencyMS := finishedAt.Sub(startedAt).Milliseconds()
	metadata := map[string]any{
		"capture_source": "shared_llm",
	}
	if strings.TrimSpace(record.PromptName) == "" {
		metadata["prompt_name_missing"] = true
	}
	maps.Copy(metadata, record.Metadata)
	metadataJSON, err := json.Marshal(metadata)
	if err != nil {
		return "", err
	}

	const stmt = `INSERT INTO llm_usage_event (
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
)`

	var recordID any
	if record.RecordID > 0 {
		recordID = record.RecordID
	}
	var runID any
	if record.RunID > 0 {
		runID = record.RunID
	}
	var accountID any
	if record.AccountID != "" {
		accountID = record.AccountID
	}
	var profileID any
	if record.ProfileID != "" {
		profileID = record.ProfileID
	}
	var userID any
	if strings.TrimSpace(record.UserID) != "" {
		userID = strings.TrimSpace(record.UserID)
	}

	_, err = s.DB.ExecContext(
		ctx,
		stmt,
		eventID,
		accountID,
		profileID,
		userID,
		string(record.Provider),
		record.ModelName,
		record.PromptName,
		startedAt,
		finishedAt,
		workspaceDay,
		int64(record.InputTokens),
		int64(record.OutputTokens),
		int64(record.TotalTokens),
		int64(record.PromptCacheHitTokens),
		int64(record.PromptCacheMissTokens),
		latencyMS,
		s.DefaultStatus,
		record.ErrorMessage,
		record.RawResponse,
		inputRef,
		outputRef,
		record.ProviderRequestID,
		string(metadataJSON),
		recordID,
		record.CallReason,
		record.CallLoc,
		runID,
		usageEventKind(record.EventKind),
	)
	if err != nil {
		s.logPoolStateOnTimeout(err, record)
		return "", err
	}
	if userID == nil {
		s.alarmForMissingUserID(ctx, record, eventID)
	}
	return eventID, nil
}

// logPoolStateOnTimeout records the state of the database connection pool when a usage
// write ran out of time. A timeout that is a full pool and one that is a blocked
// database look the same in the error, so the pool's counts are the evidence that
// tells them apart (ChenWeb#13). Other errors are left to the caller's own log.
func (s *Sink) logPoolStateOnTimeout(err error, record sharedllm.UsageCaptureRecord) {
	if s.DB == nil || !errors.Is(err, context.DeadlineExceeded) {
		return
	}
	st := s.DB.Stats()
	sinkLogger.Warn("llm usage write timed out; database pool state (ChenWeb#13) (MID-20261129-21)",
		"llm_usage_event_id", "",
		"model", record.ModelName,
		"call_loc", record.CallLoc,
		"pool_max_open", st.MaxOpenConnections,
		"pool_open", st.OpenConnections,
		"pool_in_use", st.InUse,
		"pool_idle", st.Idle,
		"pool_wait_count", st.WaitCount,
		"pool_wait_ms", st.WaitDuration.Milliseconds())
}

// usageEventKind is the llm_usage_event.event_kind of a captured record: a
// provider request unless the record names a lifecycle kind.
func usageEventKind(kind string) string {
	if kind = strings.TrimSpace(kind); kind != "" {
		return kind
	}
	return "request"
}

func isLocalModelHost(host any) bool {
	value, ok := host.(string)
	return ok && strings.TrimSpace(value) != "" && !strings.EqualFold(strings.TrimSpace(value), "cloud")
}

// alarmForMissingUserID raises an operator alarm (alarms_errors, surfaced
// alongside every other alarm on /semos/admin/alarms) whenever a row is
// inserted into llm_usage_event with no user_id -- the backstop for every
// caller, known or not yet audited, that still fails to supply one upstream
// (doc-processing's own generators are expected to have already alarmed at
// publish time, see docprocessing.RoutingAlarmKindMissingUserID). Dedup'd by
// run_id/record_id where available, same as routing alarms, so a hot loop of
// unattributed calls in one run doesn't flood the alarms table. Write
// failures are logged only -- an alarms-table outage must not affect usage
// capture, which has already succeeded by this point.
func (s *Sink) alarmForMissingUserID(ctx context.Context, record sharedllm.UsageCaptureRecord, eventID string) {
	if s.DB == nil {
		return
	}
	const kind = "missing_user_id"
	message := "llm_usage_event inserted with no user_id; call_loc=" + record.CallLoc + " call_reason=" + record.CallReason + "; public.llm_usage_event.id: " + eventID + " (MID-20261214-65)"
	var err error
	switch {
	case record.RunID != 0:
		_, err = s.DB.ExecContext(ctx, `INSERT INTO alarms_errors (severity, message, run_id, kind) VALUES ('warning',$1,$2,$3)
ON CONFLICT (run_id, kind) WHERE run_id IS NOT NULL AND kind IS NOT NULL DO NOTHING`, message, record.RunID, kind)
	case record.RecordID != 0:
		_, err = s.DB.ExecContext(ctx, `INSERT INTO alarms_errors (severity, message, record_id, kind) VALUES ('warning',$1,$2,$3)
ON CONFLICT (record_id, kind) WHERE run_id IS NULL AND record_id IS NOT NULL AND kind IS NOT NULL DO NOTHING`, message, record.RecordID, kind)
	default:
		_, err = s.DB.ExecContext(ctx, `INSERT INTO alarms_errors (severity, message, kind) VALUES ('warning',$1,$2)`, message, kind)
	}
	if err != nil {
		sinkLogger.Warn("failed writing missing-user-id alarm (MID-20261214-78)", "llm_usage_event_id", eventID, "error", err, "call_loc", record.CallLoc)
	}
}

func (s *Sink) resolveAccountProfileIDs(ctx context.Context, record sharedllm.UsageCaptureRecord) (accountID string, profileID string, provider string, err error) {
	if s.DB == nil {
		return "", "", "", nil
	}
	baseURL := strings.TrimSpace(record.BaseURL)
	apiKey := strings.TrimSpace(record.APIKey)
	profileName := strings.TrimSpace(record.ProfileName)
	modelName := strings.TrimSpace(record.ModelName)
	if baseURL == "" {
		return "", "", "", nil
	}

	const accountQuery = `SELECT id, provider
FROM llm_account
WHERE LOWER(TRIM(TRAILING '/' FROM base_url)) = LOWER(TRIM(TRAILING '/' FROM $1))
  AND api_key_ref = $2
ORDER BY created_at ASC, id ASC
LIMIT 1`
	if err := s.DB.QueryRowContext(ctx, accountQuery, baseURL, apiKey).Scan(&accountID, &provider); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", "", "", nil
		}
		return "", "", "", err
	}
	if profileName == "" && modelName == "" {
		return accountID, "", provider, nil
	}

	const profileNameQuery = `SELECT id
FROM llm_account_model_profile
WHERE account_id = $1
  AND LOWER(profile_name) = LOWER($2)
LIMIT 1`

	if profileName != "" {
		if err := s.DB.QueryRowContext(ctx, profileNameQuery, accountID, profileName).Scan(&profileID); err == nil {
			return accountID, profileID, provider, nil
		} else if !errors.Is(err, sql.ErrNoRows) {
			return accountID, "", provider, err
		}
	}

	if modelName == "" {
		return accountID, "", provider, nil
	}

	const modelQuery = `SELECT id
FROM llm_account_model_profile
WHERE account_id = $1
  AND LOWER(model_name) = LOWER($2)
LIMIT 1`

	if err := s.DB.QueryRowContext(ctx, modelQuery, accountID, modelName).Scan(&profileID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			// Balance attribution is configured with a model reference, which may
			// be a profile name rather than the provider's model name.
			if record.CallReason == "provider_balance" && profileName == "" {
				if err := s.DB.QueryRowContext(ctx, profileNameQuery, accountID, modelName).Scan(&profileID); err != nil && !errors.Is(err, sql.ErrNoRows) {
					return accountID, "", provider, err
				}
				return accountID, profileID, provider, nil
			}
			return accountID, "", provider, nil
		}
		return accountID, "", provider, err
	}
	return accountID, profileID, provider, nil
}

func InstallDefaultSink() error {
	llmCfg := config.GetLLMConfig()
	loc, err := time.LoadLocation(llmCfg.WorkspaceTimezone)
	if err != nil {
		return err
	}
	sharedllm.DefaultUsageCaptureSink = &Sink{
		DB:            ApiTypes.ProjectDBHandle,
		ArchiveRoot:   llmCfg.ArchiveRoot,
		WorkspaceTZ:   loc,
		DefaultStatus: 0,
	}
	return nil
}

func archiveRef(root, fullPath string) string {
	if root == "" {
		return filepath.Clean(fullPath)
	}
	rel, err := filepath.Rel(root, fullPath)
	if err != nil {
		return filepath.Clean(fullPath)
	}
	return filepath.Clean(rel)
}

package docreviews

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	docprocessing "github.com/chendingplano/deepdoc/server/api/doc-processing"
	"github.com/chendingplano/deepdoc/server/api/docactivity"
	"github.com/chendingplano/deepdoc/server/api/llmrun"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	llmclients "github.com/chendingplano/shared/go/api/llm"
	"github.com/chendingplano/shared/go/api/loggerutil"
)

var logger = loggerutil.CreateDefaultLogger("MID-20261210-01")

func isAlreadyHandledReviewStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "running", "completed", "stopped":
		return true
	default:
		return false
	}
}

// DocReviewController manages the review request lifecycle.
type DocReviewController struct {
	DB         *sql.DB
	Translator FindingTranslator
}

// NewDocReviewController creates a DocReviewController.
func NewDocReviewController() *DocReviewController {
	return &DocReviewController{DB: ApiTypes.ProjectDBHandle}
}

// AcceptRequest validates input, resolves requester, stores the request as "accepted"
// and creates the first run row, returning both IDs.
func (c *DocReviewController) AcceptRequest(ctx context.Context, input SubmitRequestInput) (*SubmitResult, error) {
	if err := validateSelectedReviewReferences(input.ReferenceDocs); err != nil {
		return nil, err
	}
	if input.ReviewDepth == 0 {
		input.ReviewDepth = 1
	}
	if input.ReviewDepth < 1 || input.ReviewDepth > 3 {
		return nil, &RequestError{Status: http.StatusUnprocessableEntity, Message: "review_depth must be between 1 and 3"}
	}

	// Validate document exists.
	var exists bool
	err := c.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM kb.inputs WHERE id = $1)`, input.InputRecordID).Scan(&exists)
	if err != nil {
		return nil, fmt.Errorf("check document %d: %w", input.InputRecordID, err)
	}
	if !exists {
		return nil, &RequestError{Status: http.StatusUnprocessableEntity, Message: fmt.Sprintf("Document %d not found", input.InputRecordID)}
	}

	// If requester_id is provided (non-zero), optionally validate it exists.
	if input.RequesterID > 0 {
		var userExists bool
		err = c.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM identities WHERE id = $1)`, input.RequesterID).Scan(&userExists)
		if err != nil {
			err = c.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM kratos.identities WHERE id = $1::text)`, fmt.Sprintf("%d", input.RequesterID)).Scan(&userExists)
		}
		if !userExists {
			logger.Warn("requester_id not found in identities table, proceeding anyway (MID-20261210-02)", "requester_id", input.RequesterID, "requester_name", input.RequesterName)
		}
	}

	// Resolve aspect list.
	var aspects []string
	if input.Tier == "custom" {
		aspects = input.Aspects
	} else {
		aspects = ResolveAspectsForTier(input.Tier)
	}
	if len(aspects) == 0 {
		return nil, &RequestError{Status: http.StatusUnprocessableEntity, Message: "At least one aspect must be selected"}
	}

	// The compliance aspect works from extracted metrics and provisions. Reject the request now
	// instead of failing the whole run after it starts.
	if slices.Contains(aspects, "compliance") {
		problems, err := complianceSQLStore{db: c.DB}.ProcessorProblems(ctx, input.InputRecordID)
		if err != nil {
			return nil, err
		}
		if reqErr := complianceMissingRequestError(input.InputRecordID, problems); reqErr != nil {
			return nil, reqErr
		}
	}

	// Enforce idempotency: if a request exists for this document that is still running/active, reject.
	var activeID int64
	err = c.DB.QueryRowContext(ctx,
		`SELECT id FROM kb.doc_review_requests WHERE input_record_id = $1 AND status IN ('accepted','running') LIMIT 1`,
		input.InputRecordID,
	).Scan(&activeID)
	if err == nil {
		return nil, &RequestError{
			Status:  http.StatusConflict,
			Message: fmt.Sprintf("A review request (ID %d) is already active for this document. Stop it first or wait for completion.", activeID),
		}
	} else if err != sql.ErrNoRows {
		return nil, fmt.Errorf("check active request: %w", err)
	}

	refDocsJSON, err := json.Marshal(input.ReferenceDocs)
	if err != nil {
		return nil, fmt.Errorf("marshal reference docs: %w", err)
	}
	aspectsJSON, err := json.Marshal(aspects)
	if err != nil {
		return nil, fmt.Errorf("marshal aspects: %w", err)
	}
	overridesJSON, err := json.Marshal(input.ModelOverrides)
	if err != nil {
		return nil, fmt.Errorf("marshal model overrides: %w", err)
	}

	var requestID int64
	err = c.DB.QueryRowContext(ctx, `
		INSERT INTO kb.doc_review_requests
			(input_record_id, review_depth, tier, aspects, reference_docs, notes, model_overrides,
			 requester_name, requester_id, report_template, doc_template, status)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,'accepted')
		RETURNING id`,
		input.InputRecordID, input.ReviewDepth, input.Tier, aspectsJSON, refDocsJSON, input.Notes, overridesJSON,
		input.RequesterName, input.RequesterID, input.ReportTemplate, input.DocTemplate,
	).Scan(&requestID)
	if err != nil {
		return nil, fmt.Errorf("insert review request: %w", err)
	}

	runID, err := c.createRun(ctx, requestID, input.InputRecordID, aspects, input.ModelOverrides, input.Notes, input.RequesterName)
	if err != nil {
		return nil, fmt.Errorf("create run for request %d: %w", requestID, err)
	}

	if err := c.seedAspectStatuses(ctx, requestID, input.InputRecordID, runID, aspects); err != nil {
		logger.Warn("failed to seed aspect statuses (MID-20261210-03)", "request_id", requestID, "run_id", runID, "error", err)
	}

	logger.Info("review request created", "request_id", requestID, "run_id", runID, "record_id", input.InputRecordID, "tier", input.Tier)

	return &SubmitResult{RequestID: requestID, RunID: runID, Status: "accepted"}, nil
}

// createRun inserts a new kb.doc_review_runs row and returns its id.
func (c *DocReviewController) createRun(ctx context.Context, requestID, recordID int64, aspects []string, modelOverrides map[string]ModelOverride, notes, createdBy string) (int64, error) {
	var runCount int
	_ = c.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM kb.doc_review_runs WHERE request_id = $1`, requestID).Scan(&runCount)

	aspectsJSON, err := json.Marshal(aspects)
	if err != nil {
		return 0, fmt.Errorf("marshal aspects: %w", err)
	}
	overridesJSON, err := json.Marshal(modelOverrides)
	if err != nil {
		return 0, fmt.Errorf("marshal model overrides: %w", err)
	}

	// With no initiating user (recovery of a run created before user_id
	// existed, or an unauthenticated request), attribute the run's LLM usage
	// to the document's owner, as doc-processing does for automatic triggers.
	userID := strings.TrimSpace(docprocessing.LLMUserIDFromContext(ctx))
	if userID == "" {
		var owner sql.NullString
		if err := c.DB.QueryRowContext(ctx, `SELECT user_id FROM kb.inputs WHERE id = $1`, recordID).Scan(&owner); err != nil && err != sql.ErrNoRows {
			return 0, fmt.Errorf("load owner of record %d: %w", recordID, err)
		}
		// NULL, empty and the legacy "-" sentinel all mean unset.
		if o := strings.TrimSpace(owner.String); o != "-" {
			userID = o
		}
		if userID == "" {
			logger.Warn("doc-review run has no initiating user and its document has no owner; LLM usage will be unattributed (MID-20261210-04)",
				"request_id", requestID, "record_id", recordID)
		}
	}

	var runID int64
	err = c.DB.QueryRowContext(ctx, `
		INSERT INTO kb.doc_review_runs
			(request_id, input_record_id, run_number, aspects, model_overrides, notes, status, created_by, llm_run_id, user_id)
		VALUES ($1, $2, $3, $4, $5, $6, 'pending', $7, $8, $9)
		RETURNING id`,
		requestID, recordID, runCount+1, aspectsJSON, overridesJSON, notes, nullableStr(createdBy), llmrun.Next(ctx), nullableStr(userID),
	).Scan(&runID)
	return runID, err
}

// RunReview transitions the run to "running", delegates to ReviewProcessor, then completes.
func (c *DocReviewController) RunReview(ctx context.Context, requestID, runID int64) error {
	// Load request.
	req, err := c.loadRequest(ctx, requestID, 0)
	if err != nil {
		return fmt.Errorf("load request %d: %w", requestID, err)
	}
	if isAlreadyHandledReviewStatus(req.Status) {
		logger.Info("review request already handled; skipping duplicate run",
			"request_id", requestID,
			"status", req.Status,
		)
		return nil
	}
	if req.Status != "accepted" {
		return fmt.Errorf("request %d is in status %q, expected 'accepted'", requestID, req.Status)
	}

	// The run row carries the decision made at creation, including zero.
	var executionID sql.NullInt64
	var userID sql.NullString
	if err := c.DB.QueryRowContext(ctx, `SELECT llm_run_id, user_id FROM kb.doc_review_runs WHERE id = $1 AND request_id = $2`, runID, requestID).Scan(&executionID, &userID); err != nil {
		return fmt.Errorf("load review LLM execution ID for run %d: %w", runID, err)
	}
	ctx = docprocessing.WithLLMUserID(ctx, userID.String)

	// Transition run -> running (atomic: only one worker wins).
	res, err := c.DB.ExecContext(ctx,
		`UPDATE kb.doc_review_runs SET status = 'running', start_time = NOW()
		 WHERE id = $1 AND status IN ('pending', 'accepted')`,
		runID,
	)
	if err != nil {
		return fmt.Errorf("update run %d to running: %w", runID, err)
	}
	rowsAffected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("check running transition for run %d: %w", runID, err)
	}
	if rowsAffected == 0 {
		// Another worker claimed this run.
		logger.Info("run already claimed by another worker; skipping", "run_id", runID, "request_id", requestID)
		return nil
	}

	// Mirror on the request row.
	if _, err := c.DB.ExecContext(ctx, `UPDATE kb.doc_review_requests SET status = 'running' WHERE id = $1 AND status = 'accepted'`, requestID); err != nil {
		return c.failReviewRun(ctx, requestID, runID, fmt.Errorf("mark request running: %w", err))
	}

	if err := c.markAspectsRunning(ctx, runID); err != nil {
		return c.failReviewRun(ctx, requestID, runID, err)
	}
	logger.Info("review run started", "request_id", requestID, "run_id", runID)

	llmClient := &llmclients.OpenAIJSONClient{
		HTTPClient: &http.Client{Timeout: 100 * time.Second},
	}
	inputStore := docprocessing.DocMetadataSQLStore{DB: c.DB}
	entityStore := docprocessing.EntityRelationSQLStore{DB: c.DB}
	findingsStore := ReviewFindingsSQLStore{DB: c.DB, Languages: docReviewReportLanguagesFromEnv()}
	reviewLogsStore := ReviewLogsSQLStore{DB: c.DB}
	statusStore := ReviewStatusSQLStore{DB: c.DB}

	processor := NewReviewProcessor(inputStore, entityStore, findingsStore, llmClient, nil)
	processor.RunID = runID

	processor.LLMRunID = executionID.Int64
	processor.ReviewDepth = req.ReviewDepth
	processor.RequestedAspects = append([]string(nil), req.Aspects...)
	processor.ReviewLogsStore = reviewLogsStore
	processor.StatusStore = statusStore
	// Requests accepted before supporting-document selection was disabled must
	// fail explicitly instead of silently reviewing only the primary document.
	err = validateSelectedReviewReferences(req.ReferenceDocs)
	if err == nil {
		err = processor.PostProcessIndex(ctx, req.InputRecordID)
	}
	if err != nil {
		return c.failReviewRun(ctx, requestID, runID, fmt.Errorf("review failed for record %d: %w", req.InputRecordID, err))
	}

	if err := c.completeReviewRun(ctx, requestID, runID, req.InputRecordID); err != nil {
		return c.failReviewRun(ctx, requestID, runID, err)
	}
	return nil
}

func (c *DocReviewController) completeReviewRun(ctx context.Context, requestID, runID, recordID int64) error {
	var status string
	if err := c.DB.QueryRowContext(ctx, `SELECT status FROM kb.doc_review_requests WHERE id = $1`, requestID).Scan(&status); err != nil {
		return fmt.Errorf("check request before completion: %w", err)
	}
	if status == "stopped" {
		logger.Info("review request was stopped; skipping completion", "request_id", requestID)
		return nil
	}
	if status != "running" {
		return fmt.Errorf("request %d is in status %q before completion", requestID, status)
	}
	if err := c.finalizeAspectsSuccess(ctx, runID, recordID); err != nil {
		return err
	}
	// A concurrent stop must remain terminal even between these writes.
	if _, err := c.DB.ExecContext(ctx, `UPDATE kb.doc_review_runs SET status = 'completed', end_time = NOW() WHERE id = $1 AND status = 'running'`, runID); err != nil {
		return fmt.Errorf("complete review run %d: %w", runID, err)
	}
	if _, err := c.DB.ExecContext(ctx, `UPDATE kb.doc_review_requests SET status = 'completed' WHERE id = $1 AND status = 'running'`, requestID); err != nil {
		return fmt.Errorf("complete review request %d: %w", requestID, err)
	}
	logger.Info("review run completed", "request_id", requestID, "run_id", runID)
	return nil
}

// Failure accounting must survive a cancelled review context. Every cleanup
// write is attempted, and persistence errors remain visible to the caller.
func (c *DocReviewController) failReviewRun(ctx context.Context, requestID, runID int64, reviewErr error) error {
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	var persistenceErrs []error
	if _, err := c.DB.ExecContext(cleanupCtx,
		`UPDATE kb.doc_review_runs SET status = 'failed', end_time = NOW(), error_message = $1 WHERE id = $2 AND status <> 'stopped'`,
		reviewErr.Error(), runID); err != nil {
		persistenceErrs = append(persistenceErrs, fmt.Errorf("mark review run failed: %w", err))
	}
	if _, err := c.DB.ExecContext(cleanupCtx, `UPDATE kb.doc_review_requests SET status = 'failed' WHERE id = $1 AND status <> 'stopped'`, requestID); err != nil {
		persistenceErrs = append(persistenceErrs, fmt.Errorf("mark review request failed: %w", err))
	}
	if err := c.failOpenAspects(cleanupCtx, runID, reviewErr.Error()); err != nil {
		persistenceErrs = append(persistenceErrs, err)
	}
	err := errors.Join(append([]error{reviewErr}, persistenceErrs...)...)
	logger.Error("review run failed (MID-20261210-05)", "request_id", requestID, "run_id", runID, "error", err)
	return err
}

// RunReviewAndReport runs the review and, on success, builds + persists the report.
// Intended to be launched in a background goroutine (with a detached context) so
// the submit HTTP request can return immediately and the live monitor (DR15) can
// observe the job while it runs.
func (c *DocReviewController) RunReviewAndReport(ctx context.Context, requestID, runID int64) {
	if err := c.RunReview(ctx, requestID, runID); err != nil {
		logger.Warn("background review run failed (MID-20261210-06)", "request_id", requestID, "run_id", runID, "error", err)
		return
	}
	req, err := c.GetRequestWithFindings(ctx, requestID, RequestFindingsOptions{})
	if err != nil || req == nil || req.Request.Status != "completed" {
		return
	}
	// The request's compliance findings are compact entries; the report needs their full text.
	findings, _, err := loadReportFindingsWithMetadata(ctx, c.DB, &req.Request)
	if err != nil {
		logger.Warn("background report findings load failed (MID-20261210-07)", "request_id", requestID, "error", err)
		return
	}
	gen := NewDocReviewReportGenerator()
	report, buildErr := gen.Build(ctx, &req.Request, findings)
	if buildErr != nil {
		logger.Warn("background report build failed (MID-20261210-08)", "request_id", requestID, "error", buildErr)
		return
	}
	if _, perr := gen.Persist(ctx, &req.Request, report); perr != nil {
		logger.Warn("background report persist failed (MID-20261210-09)", "request_id", requestID, "error", perr)
		return
	}
	if typErr := GenerateTypstReport(ctx, requestID, report, &req.Request); typErr != nil {
		logger.Warn("typst PDF generation failed (MID-20261210-10)", "request_id", requestID, "error", typErr)
	}
}

// GetRequest returns the request status row.
func (c *DocReviewController) GetRequest(ctx context.Context, requestID int64) (*RequestStatus, error) {
	return c.loadRequest(ctx, requestID, 0)
}

// GetRequestWithFindings returns the request with its findings.
func (c *DocReviewController) GetRequestWithFindings(ctx context.Context, requestID int64, opts RequestFindingsOptions) (*RequestWithFindings, error) {
	req, err := c.loadRequest(ctx, requestID, opts.RunID)
	if err != nil {
		return nil, err
	}
	result := &RequestWithFindings{Request: *req, Packages: configuredPackageOrder()}
	languageCode := supportedLanguageCode(opts.Language)
	passFilter := strings.TrimSpace(opts.Pass)
	aspectFilter := strings.TrimSpace(opts.Aspect)

	// Load per-aspect statuses for the latest run.
	if req.LatestRunID > 0 {
		statusRows, err := c.DB.QueryContext(ctx, `
			SELECT aspect, COALESCE(pass,''), status, COALESCE(progress,0), COALESCE(finding_count,0),
			       COALESCE(error_message,''), COALESCE(start_time::text,''), COALESCE(end_time::text,'')
			FROM kb.doc_review_status
			WHERE run_id = $1
			ORDER BY id`, req.LatestRunID)
		if err != nil {
			return nil, fmt.Errorf("load aspect statuses: %w", err)
		}
		defer statusRows.Close()
		for statusRows.Next() {
			var s AspectStatus
			if err := statusRows.Scan(&s.Aspect, &s.Pass, &s.Status, &s.Progress, &s.FindingCount,
				&s.ErrorMessage, &s.StartTime, &s.EndTime); err != nil {
				return nil, fmt.Errorf("scan aspect status: %w", err)
			}
			result.AspectStatuses = append(result.AspectStatuses, s)
		}
		if err := statusRows.Err(); err != nil {
			return nil, fmt.Errorf("iterate aspect statuses: %w", err)
		}
	}

	// Only return findings if completed. Compliance findings are compact entries: identity,
	// title, severity, statuses and source range, without description, evidence, suggestion
	// or metadata (openspec compliance-review-storage); their details load on demand.
	if effectiveRequestRunStatus(req) == "completed" && req.LatestRunID > 0 {
		rows, err := c.DB.QueryContext(ctx, `
			SELECT id, pass, aspect, severity, finding_type, title,
			       CASE WHEN aspect = 'compliance' THEN '' ELSE description END,
			       CASE WHEN aspect = 'compliance' THEN '' ELSE COALESCE(evidence,'') END,
			       COALESCE(location,''),
			       CASE WHEN aspect = 'compliance' THEN '' ELSE COALESCE(suggestion,'') END,
			       COALESCE(confidence,0), COALESCE(review_status,'pending'),
			       CASE WHEN aspect = 'compliance' THEN '' ELSE COALESCE(metadata, '{}'::jsonb)::text END,
			       COALESCE(artifact_id,''),
			       CASE WHEN aspect = 'compliance' THEN '' ELSE COALESCE(reference_doc, '{}'::jsonb)::text END,
			       COALESCE(line_start, 0), COALESCE(line_end, 0), COALESCE(proc_status, ''), storage_version
			FROM kb.doc_review_findings
			WHERE input_record_id = $1 AND run_id = $2
			  AND ($3 = '' OR pass = $3)
			  AND ($4 = '' OR aspect = $4)
			ORDER BY CASE severity WHEN 'high' THEN 1 WHEN 'medium' THEN 2 WHEN 'low' THEN 3 ELSE 4 END, id ASC`,
			req.InputRecordID, req.LatestRunID, passFilter, aspectFilter)
		if err != nil {
			return nil, fmt.Errorf("load findings: %w", err)
		}
		defer rows.Close()
		var localized []FindingItem
		metadataByFindingID := map[int64][]byte{}
		for rows.Next() {
			var f FindingItem
			var metadata, referenceDoc string
			if err := rows.Scan(&f.ID, &f.Pass, &f.Aspect, &f.Severity, &f.FindingType,
				&f.Title, &f.Description, &f.Evidence, &f.Location, &f.Suggestion,
				&f.Confidence, &f.ReviewStatus, &metadata, &f.ArtifactID, &referenceDoc,
				&f.LineStart, &f.LineEnd, &f.ProcStatus, &f.StorageVersion); err != nil {
				return nil, fmt.Errorf("scan finding: %w", err)
			}
			if f.Aspect == "compliance" {
				f.RunID = req.LatestRunID
				if f.LineStart == 0 {
					f.LineStart, f.LineEnd = parseLineRange(f.Location)
				}
				localized = append(localized, f)
				continue
			}
			f.LineStart, f.LineEnd, f.ProcStatus, f.StorageVersion = 0, 0, "", 0
			metadataByFindingID[f.ID] = []byte(metadata)
			applyFindingMetadata(&f, []byte(metadata))
			f.Metadata = json.RawMessage(metadata)
			f.ReferenceDoc = json.RawMessage(referenceDoc)
			localized = append(localized, f)
		}
		if err := rows.Err(); err != nil {
			return nil, fmt.Errorf("iterate findings: %w", err)
		}
		if languageCode != "" {
			localized, err = c.localizeFindings(ctx, languageCode, localized, metadataByFindingID)
			if err != nil {
				return nil, err
			}
		}
		result.Findings = localized
	}
	return result, nil
}

func effectiveRequestRunStatus(req *RequestStatus) string {
	if req == nil {
		return ""
	}
	if strings.TrimSpace(req.RunStatus) != "" {
		return req.RunStatus
	}
	return req.Status
}

// StopRequest transitions an accepted or running request to stopped.
func (c *DocReviewController) StopRequest(ctx context.Context, requestID int64) error {
	res, err := c.DB.ExecContext(ctx,
		`UPDATE kb.doc_review_requests SET status = 'stopped' WHERE id = $1 AND status IN ('accepted', 'running')`,
		requestID,
	)
	if err != nil {
		return fmt.Errorf("stop request %d: %w", requestID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("check stopped request %d: %w", requestID, err)
	}
	if n == 0 {
		return fmt.Errorf("request %d is not in a stoppable state (accepted or running)", requestID)
	}
	// Drive the active run and its aspects to a terminal state.
	var runID int64
	err = c.DB.QueryRowContext(ctx,
		`SELECT id FROM kb.doc_review_runs WHERE request_id = $1 AND status IN ('pending','running') ORDER BY id DESC LIMIT 1`,
		requestID,
	).Scan(&runID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("load active run while stopping request %d: %w", requestID, err)
	}
	if runID > 0 {
		if _, err := c.DB.ExecContext(ctx, `UPDATE kb.doc_review_runs SET status = 'stopped', end_time = NOW() WHERE id = $1`, runID); err != nil {
			return fmt.Errorf("stop review run %d: %w", runID, err)
		}
		if err := c.failOpenAspects(ctx, runID, "stopped"); err != nil {
			return err
		}
	}
	logger.Info("review request stopped", "request_id", requestID, "run_id", runID)
	return nil
}

// RestartRequest re-arms an existing review request for a fresh run. It keeps
// prior runs intact for history, creates a brand-new run row with the saved
// request configuration, and moves the request back to accepted so the same
// request can be run again from scratch.
// Returns the run_id so the caller can re-publish the JetStream event.
func (c *DocReviewController) RestartRequest(ctx context.Context, requestID int64) (int64, error) {
	req, err := c.loadRequest(ctx, requestID, 0)
	if err != nil {
		return 0, err
	}
	if len(req.Aspects) == 0 {
		return 0, &RequestError{
			Status:  http.StatusConflict,
			Message: fmt.Sprintf("request %d has no configured aspects to rerun", requestID),
		}
	}

	// Find the latest run for this request.
	var previousRunID int64
	var runStatus string
	var previousUserID sql.NullString
	err = c.DB.QueryRowContext(ctx,
		`SELECT id, status, user_id FROM kb.doc_review_runs WHERE request_id = $1 ORDER BY id DESC LIMIT 1`,
		requestID,
	).Scan(&previousRunID, &runStatus, &previousUserID)
	if err == sql.ErrNoRows {
		return 0, &RequestError{
			Status:  http.StatusConflict,
			Message: fmt.Sprintf("request %d has no rerunnable run", requestID),
		}
	}
	if err != nil {
		return 0, fmt.Errorf("find latest run for request %d: %w", requestID, err)
	}

	// Preserve completed/failed/stopped history. When re-arming a stale active
	// run, close it out so the new run becomes the canonical in-flight attempt.
	switch runStatus {
	case "pending", "running", "accepted":
		if _, err := c.DB.ExecContext(ctx,
			`UPDATE kb.doc_review_runs
			 SET status = 'stopped',
			     end_time = COALESCE(end_time, NOW()),
			     error_message = COALESCE(NULLIF(error_message, ''), 'superseded by rerun')
			 WHERE id = $1`,
			previousRunID,
		); err != nil {
			return 0, fmt.Errorf("close superseded run %d: %w", previousRunID, err)
		}
		if err := c.failOpenAspects(ctx, previousRunID, "stopped"); err != nil {
			return 0, err
		}
	}

	if docprocessing.LLMUserIDFromContext(ctx) == "" {
		ctx = docprocessing.WithLLMUserID(ctx, previousUserID.String)
	}
	runID, err := c.createRun(ctx, requestID, req.InputRecordID, req.Aspects, req.ModelOverrides, req.Notes, req.RequesterName)
	if err != nil {
		return 0, fmt.Errorf("create rerun for request %d: %w", requestID, err)
	}
	if _, err := c.DB.ExecContext(ctx,
		`UPDATE kb.doc_review_requests SET status = 'accepted' WHERE id = $1`,
		requestID,
	); err != nil {
		return 0, fmt.Errorf("reset request %d to accepted: %w", requestID, err)
	}
	if err := c.seedAspectStatuses(ctx, requestID, req.InputRecordID, runID, req.Aspects); err != nil {
		return 0, fmt.Errorf("seed rerun aspect statuses for run %d: %w", runID, err)
	}

	logger.Info("review request restarted", "request_id", requestID, "previous_run_id", previousRunID, "run_id", runID)
	return runID, nil
}

// RecoverStalledReviews finds review requests left unfinished by a previous process
// and re-arms each for a fresh run. Returns the (requestID, runID) pairs that were
// recovered so the caller can re-trigger them.
func (c *DocReviewController) RecoverStalledReviews(ctx context.Context) ([]StalledRun, error) {
	rows, err := c.DB.QueryContext(ctx,
		`SELECT id FROM kb.doc_review_requests WHERE status IN ('accepted','running') ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list stalled reviews: %w", err)
	}
	defer rows.Close()
	var requestIDs []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan stalled review id: %w", err)
		}
		requestIDs = append(requestIDs, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate stalled reviews: %w", err)
	}

	var recovered []StalledRun
	for _, id := range requestIDs {
		runID, err := c.RestartRequest(ctx, id)
		if err != nil {
			logger.Warn("failed to re-arm stalled review (MID-20261210-11)", "request_id", id, "error", err)
			continue
		}
		recovered = append(recovered, StalledRun{RequestID: id, RunID: runID})
	}
	if len(recovered) > 0 {
		logger.Info("recovered stalled doc-review requests", "count", len(recovered))
	}
	return recovered, nil
}

// UpdateFinding updates review_status and reviewed_by on a finding.
func (c *DocReviewController) UpdateFinding(ctx context.Context, findingID int64, reviewStatus string, reviewedBy string) error {
	allowed := map[string]bool{
		"pending": true, "accepted": true, "rejected": true, "deferred": true,
		"deleted": true, "fixed": true, "corrected": true,
	}
	if !allowed[reviewStatus] {
		return fmt.Errorf("invalid review_status: %q (must be pending/accepted/rejected/deferred/deleted/fixed/corrected)", reviewStatus)
	}
	// Capture finding context before the update so a delete can be logged with the
	// original finding details (non-fatal if it cannot be loaded).
	var fctx *findingContext
	if reviewStatus == "deleted" {
		fctx, _ = c.loadFindingContext(ctx, findingID)
	}

	res, err := c.DB.ExecContext(ctx,
		`UPDATE kb.doc_review_findings SET review_status = $1, reviewed_by = $2 WHERE id = $3`,
		reviewStatus, reviewedBy, findingID,
	)
	if err != nil {
		return fmt.Errorf("update finding %d: %w", findingID, err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("finding %d not found", findingID)
	}
	logger.Info("finding updated", "finding_id", findingID, "review_status", reviewStatus, "reviewed_by", reviewedBy)

	if reviewStatus == "deleted" && fctx != nil {
		docactivity.Log(ctx, c.DB, docactivity.Activity{
			ActivityType:  docactivity.TypeFindingDelete,
			InputRecordID: fctx.InputRecordID,
			RunID:         fctx.RunID,
			ReportID:      c.resolveReportID(ctx, fctx.RunID),
			FindingID:     fctx.ID,
			Location:      fctx.Location,
			OldContent:    fctx.Title,
			Actor:         reviewedBy,
			Detail: map[string]any{
				"title":       fctx.Title,
				"aspect":      fctx.Aspect,
				"severity":    fctx.Severity,
				"description": fctx.Description,
				"suggestion":  fctx.Suggestion,
			},
		})
	}
	return nil
}

// loadRequest fetches one request row, joining to either the requested run or
// the latest run for timing/report fields.
func (c *DocReviewController) loadRequest(ctx context.Context, id int64, selectedRunID int64) (*RequestStatus, error) {
	var req RequestStatus
	var aspectsJSON, refDocsJSON, overridesJSON sql.NullString
	var notes, reportTmpl, docTmpl sql.NullString
	var latestRunID sql.NullInt64
	var startTime, endTime, errorMsg, runStatus sql.NullString

	runJoin := `
		LEFT JOIN LATERAL (
		    SELECT id, status, start_time, end_time, error_message
		    FROM kb.doc_review_runs
		    WHERE request_id = r.id
		    ORDER BY id DESC
		    LIMIT 1
		) lr ON true`
	args := []any{id}
	if selectedRunID > 0 {
		args = append(args, selectedRunID)
		runJoin = `
		LEFT JOIN LATERAL (
		    SELECT id, status, start_time, end_time, error_message
		    FROM kb.doc_review_runs
		    WHERE request_id = r.id AND id = $2
		    LIMIT 1
		) lr ON true`
	}

	query := fmt.Sprintf(`
		SELECT r.id, r.input_record_id, r.review_depth, r.tier, r.aspects::text,
		       COALESCE(r.reference_docs::text,''), COALESCE(r.notes,''), COALESCE(r.model_overrides::text,''),
		       r.requester_name, r.requester_id, COALESCE(r.report_template,''), COALESCE(r.doc_template,''),
		       r.status, r.create_time::text,
		       lr.id, COALESCE(lr.status,''), COALESCE(lr.start_time::text,''), COALESCE(lr.end_time::text,''), COALESCE(lr.error_message,'')
		FROM kb.doc_review_requests r
		%s
		WHERE r.id = $1`, runJoin)

	err := c.DB.QueryRowContext(ctx, query, args...).Scan(&req.ID, &req.InputRecordID, &req.ReviewDepth, &req.Tier, &aspectsJSON,
		&refDocsJSON, &notes, &overridesJSON,
		&req.RequesterName, &req.RequesterID, &reportTmpl, &docTmpl,
		&req.Status, &req.CreateTime,
		&latestRunID, &runStatus, &startTime, &endTime, &errorMsg)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("request %d not found", id)
		}
		return nil, fmt.Errorf("load request %d: %w", id, err)
	}

	if latestRunID.Valid {
		req.LatestRunID = latestRunID.Int64
	}
	if runStatus.Valid && runStatus.String != "" {
		req.RunStatus = runStatus.String
	}
	req.Notes = notes.String
	req.ReportTemplate = reportTmpl.String
	req.DocTemplate = docTmpl.String
	req.StartTime = startTime.String
	req.EndTime = endTime.String
	req.ErrorMessage = errorMsg.String

	// Surface the selected/latest run's report id (if any) so the GUI can link
	// to the exact run being viewed.
	var reportID sql.NullInt64
	if req.LatestRunID > 0 {
		_ = c.DB.QueryRowContext(ctx,
			`SELECT id FROM kb.doc_review_reports WHERE run_id = $1 ORDER BY id DESC LIMIT 1`, req.LatestRunID,
		).Scan(&reportID)
	}
	if reportID.Valid {
		req.ReportID = reportID.Int64
	}

	if aspectsJSON.Valid {
		json.Unmarshal([]byte(aspectsJSON.String), &req.Aspects)
	}
	if refDocsJSON.Valid && refDocsJSON.String != "" {
		json.Unmarshal([]byte(refDocsJSON.String), &req.ReferenceDocs)
	}
	if overridesJSON.Valid && overridesJSON.String != "" {
		json.Unmarshal([]byte(overridesJSON.String), &req.ModelOverrides)
	}
	return &req, nil
}

// ── DR15: per-aspect status tracking & live monitor ──────────────────────────

// aspectPassMap returns aspect name -> pass ("P1".."P6") from the aspect catalog.
func aspectPassMap() map[string]string {
	m := make(map[string]string)
	for _, a := range ListAspects() {
		m[a.Name] = a.Group
	}
	return m
}

// seedAspectStatuses inserts one kb.doc_review_status row per aspect (status
// 'pending') for a freshly-created run.
func (c *DocReviewController) seedAspectStatuses(ctx context.Context, requestID, recordID int64, runID int64, aspects []string) error {
	if len(aspects) == 0 {
		return nil
	}
	passByName := aspectPassMap()
	for _, aspect := range aspects {
		_, err := c.DB.ExecContext(ctx, `
			INSERT INTO kb.doc_review_status (request_id, input_record_id, run_id, aspect, pass, status)
			VALUES ($1, $2, $3, $4, $5, 'pending')
			ON CONFLICT (run_id, aspect) DO NOTHING`,
			requestID, recordID, runID, aspect, nullableStr(passByName[aspect]),
		)
		if err != nil {
			return fmt.Errorf("seed aspect %q: %w", aspect, err)
		}
	}
	return nil
}

// markAspectsRunning flips every pending aspect of a run to 'running'.
func (c *DocReviewController) markAspectsRunning(ctx context.Context, runID int64) error {
	_, err := c.DB.ExecContext(ctx, `
		UPDATE kb.doc_review_status
		SET status = 'running', start_time = NOW(), progress = 0, modify_time = NOW()
		WHERE run_id = $1 AND status = 'pending'`, runID)
	if err != nil {
		return fmt.Errorf("mark aspects running for run %d: %w", runID, err)
	}
	return nil
}

// finalizeAspectsSuccess marks every non-finished aspect of a run 'success',
// stamping each aspect's finding count from kb.doc_review_findings.
func (c *DocReviewController) finalizeAspectsSuccess(ctx context.Context, runID int64, recordID int64) error {
	_, err := c.DB.ExecContext(ctx, `
		UPDATE kb.doc_review_status s
		SET status = 'success',
		    progress = 1,
		    end_time = NOW(),
		    modify_time = NOW(),
		    finding_count = COALESCE((
		        SELECT COUNT(*) FROM kb.doc_review_findings f
		        WHERE f.run_id = $1 AND f.input_record_id = $2 AND f.aspect = s.aspect
		    ), 0)
		WHERE s.run_id = $1 AND s.status NOT IN ('success', 'failed')`,
		runID, recordID)
	if err != nil {
		return fmt.Errorf("finalize aspects success for run %d: %w", runID, err)
	}
	return nil
}

// failOpenAspects drives every non-finished aspect of a run to 'failed' with the
// given message (used on whole-run failure and on stop).
func (c *DocReviewController) failOpenAspects(ctx context.Context, runID int64, errMsg string) error {
	_, err := c.DB.ExecContext(ctx, `
		UPDATE kb.doc_review_status
		SET status = 'failed', error_message = $2, end_time = NOW(), modify_time = NOW()
		WHERE run_id = $1 AND status NOT IN ('success', 'failed')`,
		runID, errMsg)
	if err != nil {
		logger.Warn("fail open aspects failed (MID-20261210-12)", "run_id", runID, "error", err)
		return fmt.Errorf("fail open aspects for run %d: %w", runID, err)
	}
	return nil
}

// ListActiveJobs returns every review request that still has at least one
// unfinished aspect (status NOT IN 'success','failed'), each with its full
// per-aspect status list.
func (c *DocReviewController) ListActiveJobs(ctx context.Context) ([]ActiveJob, error) {
	rows, err := c.DB.QueryContext(ctx, `
		SELECT r.id, r.input_record_id, COALESCE(lr.id, 0), r.tier, r.status,
		       r.requester_name, COALESCE(i.title, i.file_name, ''),
		       r.create_time::text, COALESCE(lr.start_time::text, '')
		FROM kb.doc_review_requests r
		LEFT JOIN LATERAL (
		    SELECT id, start_time
		    FROM kb.doc_review_runs
		    WHERE request_id = r.id
		    ORDER BY id DESC
		    LIMIT 1
		) lr ON true
		LEFT JOIN kb.inputs i ON i.id = r.input_record_id
		WHERE r.status NOT IN ('stopped', 'completed', 'failed')
		AND EXISTS (
		    SELECT 1 FROM kb.doc_review_status s
		    WHERE s.request_id = r.id AND s.status NOT IN ('success', 'failed')
		)
		ORDER BY r.create_time DESC`)
	if err != nil {
		return nil, fmt.Errorf("list active jobs: %w", err)
	}
	defer rows.Close()

	var jobs []ActiveJob
	for rows.Next() {
		var j ActiveJob
		if err := rows.Scan(&j.RequestID, &j.InputRecordID, &j.RunID, &j.Tier, &j.Status,
			&j.RequesterName, &j.DocTitle, &j.CreateTime, &j.StartTime); err != nil {
			return nil, fmt.Errorf("scan active job: %w", err)
		}
		jobs = append(jobs, j)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate active jobs: %w", err)
	}

	// Attach per-aspect status to each job.
	for i := range jobs {
		if jobs[i].RunID > 0 {
			aspects, err := c.loadAspectStatuses(ctx, jobs[i].RunID)
			if err != nil {
				return nil, err
			}
			jobs[i].Aspects = aspects
		}
	}
	return jobs, nil
}

// ListRuns returns document-review runs matching the given filter, newest first.
func (c *DocReviewController) ListRuns(ctx context.Context, f ReviewRunListFilter) ([]ReviewRunListItem, error) {
	var conds []string
	var args []any

	if f.RunID != "" {
		if id, err := strconv.ParseInt(strings.TrimSpace(f.RunID), 10, 64); err == nil {
			args = append(args, id)
			conds = append(conds, fmt.Sprintf("rn.id = $%d", len(args)))
		}
	}
	if t := strings.TrimSpace(f.DocTitle); t != "" {
		args = append(args, "%"+t+"%")
		conds = append(conds, fmt.Sprintf("(COALESCE(i.title,'') ILIKE $%d OR COALESCE(i.file_name,'') ILIKE $%d)", len(args), len(args)))
	}
	if rq := strings.TrimSpace(f.RequesterName); rq != "" {
		args = append(args, "%"+rq+"%")
		conds = append(conds, fmt.Sprintf("r.requester_name ILIKE $%d", len(args)))
	}
	if f.Tier != "" && f.Tier != "all" {
		args = append(args, f.Tier)
		conds = append(conds, fmt.Sprintf("r.tier = $%d", len(args)))
	}
	if f.Status != "" && f.Status != "all" {
		args = append(args, f.Status)
		conds = append(conds, fmt.Sprintf("rn.status = $%d", len(args)))
	}
	if f.CreateStart != "" {
		args = append(args, f.CreateStart)
		conds = append(conds, fmt.Sprintf("rn.create_time >= $%d::timestamptz", len(args)))
	}
	if f.CreateEnd != "" {
		args = append(args, f.CreateEnd)
		conds = append(conds, fmt.Sprintf("rn.create_time <= $%d::timestamptz", len(args)))
	}

	limit := f.Limit
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	args = append(args, limit)
	limitClause := fmt.Sprintf("LIMIT $%d", len(args))

	where := ""
	if len(conds) > 0 {
		where = "WHERE " + strings.Join(conds, " AND ")
	}

	query := fmt.Sprintf(`
		SELECT rn.id, rn.request_id, rn.input_record_id, COALESCE(i.title, i.file_name, ''),
		       r.tier, rn.status, r.requester_name, COALESCE(jsonb_array_length(rn.aspects), 0),
		       rn.create_time::text, COALESCE(rn.start_time::text, ''), COALESCE(rn.end_time::text, ''),
		       COALESCE((SELECT rep.id FROM kb.doc_review_reports rep WHERE rep.run_id = rn.id ORDER BY rep.id DESC LIMIT 1), 0),
		       COALESCE((SELECT COUNT(*) FROM kb.doc_review_findings f WHERE f.run_id = rn.id), 0)
		FROM kb.doc_review_runs rn
		JOIN kb.doc_review_requests r ON r.id = rn.request_id
		LEFT JOIN kb.inputs i ON i.id = r.input_record_id
		%s
		ORDER BY rn.create_time DESC, rn.id DESC
		%s`, where, limitClause)

	rows, err := c.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list runs: %w", err)
	}
	defer rows.Close()

	var items []ReviewRunListItem
	for rows.Next() {
		var it ReviewRunListItem
		if err := rows.Scan(&it.RunID, &it.RequestID, &it.InputRecordID, &it.DocTitle, &it.Tier, &it.Status,
			&it.RequesterName, &it.AspectCount, &it.CreateTime, &it.StartTime, &it.EndTime,
			&it.ReportID, &it.TotalFindings); err != nil {
			return nil, fmt.Errorf("scan run list item: %w", err)
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate run list: %w", err)
	}
	return items, nil
}

// loadAspectStatuses returns the kb.doc_review_status rows for a run, ordered by id.
func (c *DocReviewController) loadAspectStatuses(ctx context.Context, runID int64) ([]AspectStatus, error) {
	rows, err := c.DB.QueryContext(ctx, `
		SELECT aspect, COALESCE(pass,''), status, COALESCE(progress,0), finding_count, COALESCE(error_message,''),
		       COALESCE(start_time::text,''), COALESCE(end_time::text,'')
		FROM kb.doc_review_status
		WHERE run_id = $1
		ORDER BY id`, runID)
	if err != nil {
		return nil, fmt.Errorf("load aspect statuses: %w", err)
	}
	defer rows.Close()
	var out []AspectStatus
	for rows.Next() {
		var a AspectStatus
		if err := rows.Scan(&a.Aspect, &a.Pass, &a.Status, &a.Progress, &a.FindingCount, &a.ErrorMessage,
			&a.StartTime, &a.EndTime); err != nil {
			return nil, fmt.Errorf("scan aspect status: %w", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// nullableStr returns a NULL-able string (empty -> NULL) for optional columns.
func nullableStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// RequestError is an HTTP-level error with status code.
type RequestError struct {
	Status  int
	Message string
}

func (e *RequestError) Error() string { return e.Message }

// Selected references are retained on historical requests for reporting, but
// existing reviewer inputs do not consume them. Refuse new selections until
// their evidence and authorization boundary is implemented end to end.
func validateSelectedReviewReferences(refs []ReferenceDoc) error {
	if len(refs) == 0 {
		return nil
	}
	return &RequestError{
		Status:  http.StatusUnprocessableEntity,
		Message: "Supporting-document selection is currently unavailable: reviewers cannot include selected documents in their evidence. Remove reference_docs to review the primary document.",
	}
}

// complianceMissingRequestError turns the extraction steps that have not succeeded (as
// ProcessorProblems describes them) into a 422 the user can act on, or nil when there are none.
func complianceMissingRequestError(recordID int64, problems []string) *RequestError {
	if len(problems) == 0 {
		return nil
	}
	return &RequestError{Status: http.StatusUnprocessableEntity, Message: fmt.Sprintf(
		"Compliance Review needs the document's metrics and provisions, but on document %d %s. Run %s and %s on the document successfully first, or deselect Compliance Review. (ChenWeb#125) (MID-20261213-54)",
		recordID, strings.Join(problems, "; "), complianceMetricsProcessor, complianceProvisionsProcessor)}
}

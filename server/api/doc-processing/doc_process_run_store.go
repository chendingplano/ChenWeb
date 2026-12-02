package docprocessing

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/idmanager"
)

// DocProcessRunSequence is the shared ID manager sequence (shared.id_mgr) that issues
// kb.doc_process_runs.id, and therefore kb.doc_proc_logs.run_id.
const DocProcessRunSequence = "doc_process_run"

// docProcessRunIDAllocator returns the next run ID. Tests replace it; production uses the
// shared ID manager on the shared database.
var docProcessRunIDAllocator = nextDocProcessRunID

var docProcessRunManagers sync.Map

func nextDocProcessRunID(ctx context.Context) (int64, error) {
	db := ApiTypes.SharedDBHandle
	if db == nil {
		return 0, errors.New("shared database unavailable for doc process run IDs")
	}
	cached, ok := docProcessRunManagers.Load(db)
	if !ok {
		host, _ := os.Hostname()
		manager, err := idmanager.New(db, fmt.Sprintf("chenweb@%s:%d", host, os.Getpid()))
		if err != nil {
			return 0, err
		}
		cached, _ = docProcessRunManagers.LoadOrStore(db, manager)
	}
	return cached.(*idmanager.Manager).Next(ctx, DocProcessRunSequence)
}

// ProvisionDocProcessRunSequence registers the doc_process_run sequence in shared.id_mgr at
// startup. It starts above every run ID already stored, and repeated startups keep the
// existing row, so the sequence never moves backwards.
func ProvisionDocProcessRunSequence(ctx context.Context, projectDB, sharedDB *sql.DB) error {
	if projectDB == nil || sharedDB == nil {
		return errors.New("doc process run sequence provisioning needs the project and shared databases")
	}
	var maxID sql.NullInt64
	if err := projectDB.QueryRowContext(ctx, `SELECT MAX(id) FROM kb.doc_process_runs`).Scan(&maxID); err != nil {
		return fmt.Errorf("read existing doc process run IDs: %w", err)
	}
	start := maxID.Int64 + 1
	_, err := sharedDB.ExecContext(ctx, `INSERT INTO shared.id_mgr
    (id_name, id_desc, next_id, start_id, max_id, allocate_size, allow_reuse, creator)
VALUES ($1, 'Doc processing run IDs (kb.doc_process_runs.id)', $2, $2, 9223372036854775806, 100, FALSE, 'chenweb-startup')
ON CONFLICT (id_name) DO NOTHING`, DocProcessRunSequence, start)
	if err != nil {
		return fmt.Errorf("provision doc process run sequence: %w", err)
	}
	return nil
}

// DocProcessRunRecord describes one kb.doc_process_runs row to be created —
// one row per handleEvent invocation (one pipeline execution for one record).
// See ADR 2026071201.
type DocProcessRunRecord struct {
	LLMRunID   int64 // shared llm_run_id sequence; zero is a durable allocation failure
	RecordID   int64
	EventID    string // empty -> NULL (not every invocation traces back to a kb.events row)
	Mode       string // "auto" | "dev"
	Processors []string
	Parameters map[string]any
}

// DocProcessRunStore creates and closes kb.doc_process_runs rows.
type DocProcessRunStore interface {
	CreateDocProcessRun(ctx context.Context, rec DocProcessRunRecord) (int64, error)
	CloseDocProcessRun(ctx context.Context, runID int64, status string, errMsg *string) error
}

// CreateDocProcessRun inserts a new run row, assigning run_number as the next
// sequential value for the record (1, 2, 3...), and returns the new row's id.
func (s SQLStore) CreateDocProcessRun(ctx context.Context, rec DocProcessRunRecord) (int64, error) {
	if s.DB == nil {
		return 0, errors.New("db is nil")
	}
	if rec.RecordID <= 0 {
		return 0, errors.New("record_id is required")
	}
	if strings.TrimSpace(rec.Mode) == "" {
		return 0, errors.New("mode is required")
	}

	processors := rec.Processors
	if processors == nil {
		processors = []string{}
	}
	processorsJSON, err := json.Marshal(processors)
	if err != nil {
		return 0, err
	}

	parameters := rec.Parameters
	if parameters == nil {
		parameters = map[string]any{}
	}
	parametersJSON, err := json.Marshal(parameters)
	if err != nil {
		return 0, err
	}

	var eventID *string
	if trimmed := strings.TrimSpace(rec.EventID); trimmed != "" {
		eventID = &trimmed
	}

	// The run ID is allocated before the insert so it is unique across the system; the table
	// has no default for id, so the row is written with the allocated value.
	id, err := docProcessRunIDAllocator(ctx)
	if err != nil {
		return 0, fmt.Errorf("allocate doc process run ID: %w", err)
	}

	const stmt = `
INSERT INTO kb.doc_process_runs (id, record_id, event_id, mode, run_number, processors, parameters, llm_run_id)
VALUES ($1, $2, $3, $4, (SELECT COALESCE(MAX(run_number), 0) + 1 FROM kb.doc_process_runs WHERE record_id = $2), $5::jsonb, $6::jsonb, $7)`

	if _, err := s.DB.ExecContext(ctx, stmt,
		id,
		rec.RecordID,
		eventID,
		rec.Mode,
		string(processorsJSON),
		string(parametersJSON),
		rec.LLMRunID,
	); err != nil {
		return 0, err
	}
	return id, nil
}

// CloseDocProcessRun sets the run's terminal status, error message, and end_time.
func (s SQLStore) CloseDocProcessRun(ctx context.Context, runID int64, status string, errMsg *string) error {
	if s.DB == nil {
		return errors.New("db is nil")
	}
	const stmt = `
UPDATE kb.doc_process_runs
SET status = $2, error_message = $3, end_time = NOW()
WHERE id = $1`
	_, err := s.DB.ExecContext(ctx, stmt, runID, status, errMsg)
	return err
}

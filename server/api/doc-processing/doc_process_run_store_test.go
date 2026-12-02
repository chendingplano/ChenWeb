package docprocessing

import (
	"context"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

// stubRunIDAllocator replaces the shared ID manager with a fixed value for one test.
func stubRunIDAllocator(t *testing.T, id int64) {
	t.Helper()
	old := docProcessRunIDAllocator
	docProcessRunIDAllocator = func(context.Context) (int64, error) { return id, nil }
	t.Cleanup(func() { docProcessRunIDAllocator = old })
}

func TestCreateDocProcessRun_InsertsAllocatedID(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New failed: %v", err)
	}
	defer db.Close()
	stubRunIDAllocator(t, 5)

	insertQuery := regexp.QuoteMeta(`
INSERT INTO kb.doc_process_runs (id, record_id, event_id, mode, run_number, processors, parameters, llm_run_id)
VALUES ($1, $2, $3, $4, (SELECT COALESCE(MAX(run_number), 0) + 1 FROM kb.doc_process_runs WHERE record_id = $2), $5::jsonb, $6::jsonb, $7)`)

	eventID := "evt-abc123"
	mock.ExpectExec(insertQuery).
		WithArgs(int64(5), int64(4821), &eventID, "auto", `["extract_metrics","generate_topics"]`, `{"force":true,"force_clear":false}`, int64(901)).
		WillReturnResult(sqlmock.NewResult(0, 1))

	store := SQLStore{DB: db}
	runID, err := store.CreateDocProcessRun(context.Background(), DocProcessRunRecord{
		RecordID:   4821,
		EventID:    eventID,
		Mode:       "auto",
		Processors: []string{"extract_metrics", "generate_topics"},
		Parameters: map[string]any{"force": true, "force_clear": false},
		LLMRunID:   901,
	})
	if err != nil {
		t.Fatalf("CreateDocProcessRun: %v", err)
	}
	if runID != 5 {
		t.Fatalf("runID=%d, want 5", runID)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet expectations: %v", err)
	}
}

func TestCreateDocProcessRun_NullEventIDAndEmptyParametersDefaultToEmptyObject(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New failed: %v", err)
	}
	defer db.Close()
	stubRunIDAllocator(t, 1)

	insertQuery := regexp.QuoteMeta(`
INSERT INTO kb.doc_process_runs (id, record_id, event_id, mode, run_number, processors, parameters, llm_run_id)
VALUES ($1, $2, $3, $4, (SELECT COALESCE(MAX(run_number), 0) + 1 FROM kb.doc_process_runs WHERE record_id = $2), $5::jsonb, $6::jsonb, $7)`)

	mock.ExpectExec(insertQuery).
		WithArgs(int64(1), int64(11), nil, "dev", `[]`, `{}`, int64(0)).
		WillReturnResult(sqlmock.NewResult(0, 1))

	store := SQLStore{DB: db}
	runID, err := store.CreateDocProcessRun(context.Background(), DocProcessRunRecord{
		RecordID: 11,
		Mode:     "dev",
	})
	if err != nil {
		t.Fatalf("CreateDocProcessRun: %v", err)
	}
	if runID != 1 {
		t.Fatalf("runID=%d, want 1", runID)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet expectations: %v", err)
	}
}

func TestCreateDocProcessRun_RequiresRecordIDAndMode(t *testing.T) {
	store := SQLStore{DB: nil}
	if _, err := store.CreateDocProcessRun(context.Background(), DocProcessRunRecord{Mode: "auto"}); err == nil {
		t.Fatal("expected error for missing record_id")
	}

	db, _, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New failed: %v", err)
	}
	defer db.Close()
	store = SQLStore{DB: db}
	if _, err := store.CreateDocProcessRun(context.Background(), DocProcessRunRecord{RecordID: 1}); err == nil {
		t.Fatal("expected error for missing mode")
	}
}

func TestCloseDocProcessRun_UpdatesStatusAndErrorMessage(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New failed: %v", err)
	}
	defer db.Close()

	updateQuery := regexp.QuoteMeta(`
UPDATE kb.doc_process_runs
SET status = $2, error_message = $3, end_time = NOW()
WHERE id = $1`)

	errMsg := "boom"
	mock.ExpectExec(updateQuery).
		WithArgs(int64(5), "failed", &errMsg).
		WillReturnResult(sqlmock.NewResult(0, 1))

	store := SQLStore{DB: db}
	if err := store.CloseDocProcessRun(context.Background(), 5, "failed", &errMsg); err != nil {
		t.Fatalf("CloseDocProcessRun: %v", err)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet expectations: %v", err)
	}
}

func TestCloseDocProcessRun_NilErrorMessageOnSuccess(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New failed: %v", err)
	}
	defer db.Close()

	updateQuery := regexp.QuoteMeta(`
UPDATE kb.doc_process_runs
SET status = $2, error_message = $3, end_time = NOW()
WHERE id = $1`)

	mock.ExpectExec(updateQuery).
		WithArgs(int64(9), "success", nil).
		WillReturnResult(sqlmock.NewResult(0, 1))

	store := SQLStore{DB: db}
	if err := store.CloseDocProcessRun(context.Background(), 9, "success", nil); err != nil {
		t.Fatalf("CloseDocProcessRun: %v", err)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet expectations: %v", err)
	}
}

func TestProvisionDocProcessRunSequence_StartsAboveExistingRunIDs(t *testing.T) {
	projectDB, projectMock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New failed: %v", err)
	}
	defer projectDB.Close()
	sharedDB, sharedMock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New failed: %v", err)
	}
	defer sharedDB.Close()

	projectMock.ExpectQuery(regexp.QuoteMeta(`SELECT MAX(id) FROM kb.doc_process_runs`)).
		WillReturnRows(sqlmock.NewRows([]string{"max"}).AddRow(int64(294)))
	sharedMock.ExpectExec(regexp.QuoteMeta(`ON CONFLICT (id_name) DO NOTHING`)).
		WithArgs(DocProcessRunSequence, int64(295)).
		WillReturnResult(sqlmock.NewResult(0, 1))

	if err := ProvisionDocProcessRunSequence(context.Background(), projectDB, sharedDB); err != nil {
		t.Fatalf("ProvisionDocProcessRunSequence: %v", err)
	}
	if err := projectMock.ExpectationsWereMet(); err != nil {
		t.Fatalf("project db expectations: %v", err)
	}
	if err := sharedMock.ExpectationsWereMet(); err != nil {
		t.Fatalf("shared db expectations: %v", err)
	}
}

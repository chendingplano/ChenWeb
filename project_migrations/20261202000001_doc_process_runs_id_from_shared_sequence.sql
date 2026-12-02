-- +goose Up
-- kb.doc_process_runs.id is the run ID that kb.doc_proc_logs.run_id refers to. It now comes from
-- the shared ID manager (shared.id_mgr, sequence 'doc_process_run'), so it is unique across the
-- system and not tied to this table's own BIGSERIAL. Existing ids are kept; the shared sequence
-- starts above the current maximum (see ProvisionDocProcessRunSequence).
ALTER TABLE kb.doc_process_runs ALTER COLUMN id DROP DEFAULT;
DROP SEQUENCE IF EXISTS kb.doc_process_runs_id_seq;

-- +goose Down
CREATE SEQUENCE IF NOT EXISTS kb.doc_process_runs_id_seq OWNED BY kb.doc_process_runs.id;
SELECT setval('kb.doc_process_runs_id_seq', COALESCE((SELECT MAX(id) FROM kb.doc_process_runs), 0) + 1, false);
ALTER TABLE kb.doc_process_runs ALTER COLUMN id SET DEFAULT nextval('kb.doc_process_runs_id_seq');

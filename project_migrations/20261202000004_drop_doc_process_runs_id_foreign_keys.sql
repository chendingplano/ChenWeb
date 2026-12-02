-- +goose Up
-- kb.doc_process_runs.id is issued by the shared ID manager (shared.id_mgr, sequence
-- 'doc_process_run'). The foreign keys that referred to it are removed; the run_id columns stay.
ALTER TABLE kb.doc_proc_logs DROP CONSTRAINT IF EXISTS doc_proc_logs_run_id_fkey;
ALTER TABLE kb.doc_process_plans DROP CONSTRAINT IF EXISTS fk_doc_process_plans_run;
ALTER TABLE kb.metrics_dropped DROP CONSTRAINT IF EXISTS metrics_dropped_run_id_fkey;

-- +goose Down
ALTER TABLE kb.doc_proc_logs
    ADD CONSTRAINT doc_proc_logs_run_id_fkey FOREIGN KEY (run_id) REFERENCES kb.doc_process_runs (id);
ALTER TABLE kb.doc_process_plans
    ADD CONSTRAINT fk_doc_process_plans_run FOREIGN KEY (run_id) REFERENCES kb.doc_process_runs (id) ON DELETE CASCADE;
ALTER TABLE kb.metrics_dropped
    ADD CONSTRAINT metrics_dropped_run_id_fkey FOREIGN KEY (run_id) REFERENCES kb.doc_process_runs (id);

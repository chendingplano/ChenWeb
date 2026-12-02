-- +goose Up
-- Backfill kb.doc_proc_logs.record_id where the record is recorded elsewhere. Only rows that
-- record_id is missing from are updated, and each source is unambiguous:
--   1. the row's run (kb.doc_process_runs.record_id), when run_id is set;
--   2. the event named by an 'evt-…' llm_call_id, when the event payload carries a numeric record_id.
-- Rows with neither source keep NULL: their record cannot be recovered from stored data.
UPDATE kb.doc_proc_logs l
SET record_id = r.record_id
FROM kb.doc_process_runs r
WHERE r.id = l.run_id
  AND l.record_id IS NULL;

UPDATE kb.doc_proc_logs l
SET record_id = (e.event_payload->>'record_id')::bigint
FROM kb.events e
WHERE l.record_id IS NULL
  AND l.run_id IS NULL
  AND l.llm_call_id ~ '^evt-[0-9a-f]+'
  AND e.event_id = substring(l.llm_call_id from '^(evt-[0-9a-f]+)')
  AND e.event_payload->>'record_id' ~ '^[0-9]+$';

-- +goose Down
-- The backfilled values cannot be told apart from values written by the processors, so the
-- down step keeps them.

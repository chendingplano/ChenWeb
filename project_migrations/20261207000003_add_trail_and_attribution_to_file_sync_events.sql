-- The activity log (openspec cloud-file-sync-service, file-sync-history): old_path for a rename or
-- move, so a file's history can follow it; and who made a change the file watch found: the Chat
-- assistant and session, and how sure that is (exact, likely or unknown; empty when not found by
-- the watch). Earlier move entries kept the old path in reason as "from <path>"; it moves to old_path.
-- +goose Up
ALTER TABLE kb.file_sync_events ADD COLUMN IF NOT EXISTS old_path    TEXT NOT NULL DEFAULT '';
ALTER TABLE kb.file_sync_events ADD COLUMN IF NOT EXISTS assistant   TEXT NOT NULL DEFAULT '';
ALTER TABLE kb.file_sync_events ADD COLUMN IF NOT EXISTS session_id  TEXT NOT NULL DEFAULT '';
ALTER TABLE kb.file_sync_events ADD COLUMN IF NOT EXISTS attribution TEXT NOT NULL DEFAULT '';
UPDATE kb.file_sync_events SET old_path = substr(reason, 6), reason = ''
    WHERE kind = 'move' AND old_path = '' AND reason LIKE 'from %';
-- Renames and moves of the folders above a file are looked up when its history is read.
CREATE INDEX IF NOT EXISTS idx_kb_file_sync_events_moves
    ON kb.file_sync_events (file_root_dir_id, id) WHERE kind IN ('rename', 'move');

-- +goose Down
DROP INDEX IF EXISTS kb.idx_kb_file_sync_events_moves;
UPDATE kb.file_sync_events SET reason = 'from ' || old_path WHERE kind IN ('move', 'rename') AND old_path <> '';
UPDATE kb.file_sync_events SET kind = 'move' WHERE kind = 'rename';
ALTER TABLE kb.file_sync_events DROP COLUMN IF EXISTS attribution;
ALTER TABLE kb.file_sync_events DROP COLUMN IF EXISTS session_id;
ALTER TABLE kb.file_sync_events DROP COLUMN IF EXISTS assistant;
ALTER TABLE kb.file_sync_events DROP COLUMN IF EXISTS old_path;

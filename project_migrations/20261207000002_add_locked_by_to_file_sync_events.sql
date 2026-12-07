-- The holder of the lock a file carried when the server's file watch found it changed, so the sync
-- history can say the file changed while locked (openspec cloud-file-sync-service, file-sync-history).
-- Empty when the file was not locked.
-- +goose Up
ALTER TABLE kb.file_sync_events ADD COLUMN IF NOT EXISTS locked_by TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE kb.file_sync_events DROP COLUMN IF EXISTS locked_by;

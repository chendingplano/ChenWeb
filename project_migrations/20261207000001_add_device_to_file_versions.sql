-- The device that wrote a version (source 'device'), so a device's quick repeated uploads replace
-- that device's newest version instead of adding one (openspec cloud-file-sync-service).
-- +goose Up
ALTER TABLE kb.file_versions ADD COLUMN IF NOT EXISTS device_id BIGINT;

-- +goose Down
ALTER TABLE kb.file_versions DROP COLUMN IF EXISTS device_id;

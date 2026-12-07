-- +goose Up
-- openspec cloud-file-sync-service: the sync service's tables. kb.files is the server's index of
-- what is in the user and shared file roots; kb.file_changes is the append-only change log whose
-- id is the cursor devices read from; then devices, one-time sign-in codes, the sync history,
-- locks and each user's choice of shared folders to sync. Paths are relative to the file root's
-- folder, '/'-separated, as in kb.file_versions.

-- One file or folder in a file root: its fingerprint, size and modified time as last recorded.
-- not_allowed_reason is empty, or says why the name breaks the naming rules (such files are
-- never offered to devices).
CREATE TABLE IF NOT EXISTS kb.files (
    id                 BIGSERIAL   PRIMARY KEY,
    file_root_dir_id   BIGINT      NOT NULL REFERENCES kb.file_root_dirs(id) ON DELETE CASCADE,
    path               TEXT        NOT NULL,
    is_folder          BOOLEAN     NOT NULL DEFAULT FALSE,
    fingerprint        TEXT        NOT NULL DEFAULT '',
    size               BIGINT      NOT NULL DEFAULT 0,
    modified_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    not_allowed_reason TEXT        NOT NULL DEFAULT '',
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (file_root_dir_id, path)
);

-- The change log. Its id only grows and is the cursor. old_path is set for a move. device_id is
-- the device that made the change, if any. Rows older than history_days are removed.
CREATE TABLE IF NOT EXISTS kb.file_changes (
    id               BIGSERIAL   PRIMARY KEY,
    file_root_dir_id BIGINT      NOT NULL REFERENCES kb.file_root_dirs(id) ON DELETE CASCADE,
    path             TEXT        NOT NULL,
    old_path         TEXT        NOT NULL DEFAULT '',
    kind             TEXT        NOT NULL CHECK (kind IN ('put', 'delete', 'move')),
    is_folder        BOOLEAN     NOT NULL DEFAULT FALSE,
    fingerprint      TEXT        NOT NULL DEFAULT '',
    size             BIGINT      NOT NULL DEFAULT 0,
    device_id        BIGINT,
    user_id          TEXT        NOT NULL DEFAULT '',
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_kb_file_changes_root_id ON kb.file_changes (file_root_dir_id, id);
CREATE INDEX IF NOT EXISTS idx_kb_file_changes_created ON kb.file_changes (created_at);

-- A computer on which the driver is signed in. Only the hash of its key is kept.
CREATE TABLE IF NOT EXISTS kb.file_sync_devices (
    id           BIGSERIAL   PRIMARY KEY,
    user_id      TEXT        NOT NULL,
    name         TEXT        NOT NULL,
    os           TEXT        NOT NULL DEFAULT '',
    key_hash     TEXT        NOT NULL UNIQUE,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_seen_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_kb_file_sync_devices_user ON kb.file_sync_devices (user_id);

-- A one-time sign-in code handed to a driver after the user approved it in the browser. Only the
-- hash of the code is kept; challenge is the driver's PKCE challenge.
CREATE TABLE IF NOT EXISTS kb.file_sync_codes (
    id         BIGSERIAL   PRIMARY KEY,
    user_id    TEXT        NOT NULL,
    code_hash  TEXT        NOT NULL UNIQUE,
    challenge  TEXT        NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    used_at    TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- The sync history. kind is one of: send, fetch, move, delete, restore, conflict, refused, lock,
-- extend, unlock, force_release, sign_in, device_removed. source says where it came from:
-- device, explorer, watcher. Rows older than history_days are removed.
CREATE TABLE IF NOT EXISTS kb.file_sync_events (
    id               BIGSERIAL   PRIMARY KEY,
    user_id          TEXT        NOT NULL DEFAULT '',
    device_id        BIGINT,
    file_root_dir_id BIGINT      REFERENCES kb.file_root_dirs(id) ON DELETE CASCADE,
    path             TEXT        NOT NULL DEFAULT '',
    kind             TEXT        NOT NULL,
    source           TEXT        NOT NULL DEFAULT 'device',
    reason           TEXT        NOT NULL DEFAULT '',
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_kb_file_sync_events_file ON kb.file_sync_events (file_root_dir_id, path, id);
CREATE INDEX IF NOT EXISTS idx_kb_file_sync_events_user ON kb.file_sync_events (user_id, id);
CREATE INDEX IF NOT EXISTS idx_kb_file_sync_events_created ON kb.file_sync_events (created_at);

-- A lock on a shared file. Active while released_at is empty and expires_at is in the future;
-- a file has at most one row with released_at empty (an expired one is released by the sweep).
CREATE TABLE IF NOT EXISTS kb.file_locks (
    id               BIGSERIAL   PRIMARY KEY,
    file_root_dir_id BIGINT      NOT NULL REFERENCES kb.file_root_dirs(id) ON DELETE CASCADE,
    path             TEXT        NOT NULL,
    user_id          TEXT        NOT NULL,
    expires_at       TIMESTAMPTZ NOT NULL,
    warned           BOOLEAN     NOT NULL DEFAULT FALSE,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    released_at      TIMESTAMPTZ,
    released_by      TEXT        NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_kb_file_locks_active
    ON kb.file_locks (file_root_dir_id, path) WHERE released_at IS NULL;

-- Whether a user syncs a shared folder to their computers; no row means the default
-- (shared_sync_default). One choice for all of the user's devices.
CREATE TABLE IF NOT EXISTS kb.file_sync_folder_choices (
    user_id          TEXT        NOT NULL,
    file_root_dir_id BIGINT      NOT NULL REFERENCES kb.file_root_dirs(id) ON DELETE CASCADE,
    path             TEXT        NOT NULL,
    enabled          BOOLEAN     NOT NULL,
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, file_root_dir_id, path)
);

-- A version written by a device has source 'device'.
ALTER TABLE kb.file_versions DROP CONSTRAINT IF EXISTS file_versions_source_check;
ALTER TABLE kb.file_versions ADD CONSTRAINT file_versions_source_check
    CHECK (source IN ('explorer', 'upload', 'restore', 'server', 'device'));

-- +goose Down
DELETE FROM kb.file_versions WHERE source = 'device';
ALTER TABLE kb.file_versions DROP CONSTRAINT IF EXISTS file_versions_source_check;
ALTER TABLE kb.file_versions ADD CONSTRAINT file_versions_source_check
    CHECK (source IN ('explorer', 'upload', 'restore', 'server'));
DROP TABLE IF EXISTS kb.file_sync_folder_choices;
DROP INDEX IF EXISTS kb.uq_kb_file_locks_active;
DROP TABLE IF EXISTS kb.file_locks;
DROP INDEX IF EXISTS kb.idx_kb_file_sync_events_created;
DROP INDEX IF EXISTS kb.idx_kb_file_sync_events_user;
DROP INDEX IF EXISTS kb.idx_kb_file_sync_events_file;
DROP TABLE IF EXISTS kb.file_sync_events;
DROP TABLE IF EXISTS kb.file_sync_codes;
DROP INDEX IF EXISTS kb.idx_kb_file_sync_devices_user;
DROP TABLE IF EXISTS kb.file_sync_devices;
DROP INDEX IF EXISTS kb.idx_kb_file_changes_created;
DROP INDEX IF EXISTS kb.idx_kb_file_changes_root_id;
DROP TABLE IF EXISTS kb.file_changes;
DROP TABLE IF EXISTS kb.files;

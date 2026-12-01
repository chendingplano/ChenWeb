-- +goose Up
-- openspec chat-file-explorer: file roots, each user's Cloud Files folder, grants on shared
-- folders and files, Explorer drafts, file versions and the trash. Paths are relative to the
-- file root's folder, '/'-separated, '' for the root folder itself. Files stay on disk; these
-- tables only describe them.

-- A folder on the server where SemOS keeps files: kind 'user' holds one Cloud Files folder per
-- user, kind 'shared' holds Shared Files. One user root is the one new users get a folder in.
CREATE TABLE IF NOT EXISTS kb.file_root_dirs (
    id            BIGSERIAL   PRIMARY KEY,
    name          TEXT        NOT NULL,
    folder        TEXT        NOT NULL,
    kind          TEXT        NOT NULL CHECK (kind IN ('user', 'shared')),
    for_new_users BOOLEAN     NOT NULL DEFAULT FALSE,
    created_by    TEXT        NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (NOT for_new_users OR kind = 'user')
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_kb_file_root_dirs_name ON kb.file_root_dirs (lower(name));
CREATE UNIQUE INDEX IF NOT EXISTS uq_kb_file_root_dirs_folder ON kb.file_root_dirs (folder);
CREATE UNIQUE INDEX IF NOT EXISTS uq_kb_file_root_dirs_for_new_users
    ON kb.file_root_dirs (for_new_users) WHERE for_new_users;

-- Which user root holds a user's Cloud Files folder, recorded on first use so a later change of
-- the root for new users does not move anyone. A root with users cannot be removed.
CREATE TABLE IF NOT EXISTS kb.cloud_file_users (
    user_id          TEXT        PRIMARY KEY,
    file_root_dir_id BIGINT      NOT NULL REFERENCES kb.file_root_dirs(id) ON DELETE RESTRICT,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- A grant on a shared folder or file. principal_type 'user' names a user ID, 'role' a role key.
-- A folder grant covers the folder and the files directly in it; include_subfolders covers
-- everything below it.
CREATE TABLE IF NOT EXISTS kb.file_access_controls (
    id                 BIGSERIAL   PRIMARY KEY,
    file_root_dir_id   BIGINT      NOT NULL REFERENCES kb.file_root_dirs(id) ON DELETE CASCADE,
    path               TEXT        NOT NULL,
    principal_type     TEXT        NOT NULL CHECK (principal_type IN ('user', 'role')),
    principal          TEXT        NOT NULL,
    access_level       TEXT        NOT NULL CHECK (access_level IN ('view', 'edit', 'own')),
    include_subfolders BOOLEAN     NOT NULL DEFAULT FALSE,
    created_by         TEXT        NOT NULL,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (file_root_dir_id, path, principal_type, principal)
);
CREATE INDEX IF NOT EXISTS idx_kb_file_access_controls_principal
    ON kb.file_access_controls (principal_type, principal);

-- A user's unsynced edits to one file in the Explorer. base_fingerprint is the file's
-- fingerprint when the draft began; editor_id names the editor window that may save it.
CREATE TABLE IF NOT EXISTS kb.file_drafts (
    id               BIGSERIAL   PRIMARY KEY,
    user_id          TEXT        NOT NULL,
    file_root_dir_id BIGINT      NOT NULL REFERENCES kb.file_root_dirs(id) ON DELETE CASCADE,
    path             TEXT        NOT NULL,
    body             TEXT        NOT NULL,
    base_fingerprint TEXT        NOT NULL,
    editor_id        TEXT        NOT NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (user_id, file_root_dir_id, path)
);
CREATE INDEX IF NOT EXISTS idx_kb_file_drafts_root_path ON kb.file_drafts (file_root_dir_id, path);

-- One kept copy of a file's content. The content is stored once per fingerprint in the storage
-- folder. source: 'explorer' (Sync Changes), 'upload', 'restore', or 'server' (found on disk).
CREATE TABLE IF NOT EXISTS kb.file_versions (
    id               BIGSERIAL   PRIMARY KEY,
    file_root_dir_id BIGINT      NOT NULL REFERENCES kb.file_root_dirs(id) ON DELETE CASCADE,
    path             TEXT        NOT NULL,
    fingerprint      TEXT        NOT NULL,
    size             BIGINT      NOT NULL,
    source           TEXT        NOT NULL CHECK (source IN ('explorer', 'upload', 'restore', 'server')),
    user_id          TEXT        NOT NULL DEFAULT '',
    kept             BOOLEAN     NOT NULL DEFAULT FALSE,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_kb_file_versions_root_path
    ON kb.file_versions (file_root_dir_id, path, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_kb_file_versions_fingerprint ON kb.file_versions (fingerprint);

-- An item moved to the trash. Its content is in the storage folder under trash/<id>/.
CREATE TABLE IF NOT EXISTS kb.file_trash_items (
    id               BIGSERIAL   PRIMARY KEY,
    file_root_dir_id BIGINT      NOT NULL REFERENCES kb.file_root_dirs(id) ON DELETE CASCADE,
    path             TEXT        NOT NULL,
    is_folder        BOOLEAN     NOT NULL,
    file_count       INTEGER     NOT NULL DEFAULT 1,
    size             BIGINT      NOT NULL DEFAULT 0,
    deleted_by       TEXT        NOT NULL,
    deleted_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_kb_file_trash_items_root_deleted
    ON kb.file_trash_items (file_root_dir_id, deleted_at);

-- +goose Down
DROP INDEX IF EXISTS kb.idx_kb_file_trash_items_root_deleted;
DROP TABLE IF EXISTS kb.file_trash_items;
DROP INDEX IF EXISTS kb.idx_kb_file_versions_fingerprint;
DROP INDEX IF EXISTS kb.idx_kb_file_versions_root_path;
DROP TABLE IF EXISTS kb.file_versions;
DROP INDEX IF EXISTS kb.idx_kb_file_drafts_root_path;
DROP TABLE IF EXISTS kb.file_drafts;
DROP INDEX IF EXISTS kb.idx_kb_file_access_controls_principal;
DROP TABLE IF EXISTS kb.file_access_controls;
DROP TABLE IF EXISTS kb.cloud_file_users;
DROP INDEX IF EXISTS kb.uq_kb_file_root_dirs_for_new_users;
DROP INDEX IF EXISTS kb.uq_kb_file_root_dirs_folder;
DROP INDEX IF EXISTS kb.uq_kb_file_root_dirs_name;
DROP TABLE IF EXISTS kb.file_root_dirs;

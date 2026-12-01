-- +goose Up
-- openspec chat-workspaces: workspace roots hold users' workspaces; a host workspace (a SemOS
-- developer's code folder, named in that computer's configuration) is a file root of its own.
-- One root per kind is the one for new users (kind user) or new workspaces (kind workspace).
ALTER TABLE kb.file_root_dirs DROP CONSTRAINT IF EXISTS file_root_dirs_kind_check;
ALTER TABLE kb.file_root_dirs ADD CONSTRAINT file_root_dirs_kind_check
    CHECK (kind IN ('user', 'shared', 'workspace', 'host'));
ALTER TABLE kb.file_root_dirs DROP CONSTRAINT IF EXISTS file_root_dirs_check;
ALTER TABLE kb.file_root_dirs ADD CONSTRAINT file_root_dirs_for_new_check
    CHECK (NOT for_new_users OR kind IN ('user', 'workspace'));
DROP INDEX IF EXISTS kb.uq_kb_file_root_dirs_for_new_users;
CREATE UNIQUE INDEX IF NOT EXISTS uq_kb_file_root_dirs_for_new ON kb.file_root_dirs (kind) WHERE for_new_users;

-- A workspace: the folder a Chat session works in. path is relative to the root's folder:
-- '<user id>/ws-<id>' for a server workspace, '' for a host workspace.
CREATE TABLE IF NOT EXISTS kb.workspaces (
    id               BIGSERIAL   PRIMARY KEY,
    user_id          TEXT        NOT NULL,
    name             TEXT        NOT NULL,
    file_root_dir_id BIGINT      NOT NULL REFERENCES kb.file_root_dirs(id) ON DELETE CASCADE,
    path             TEXT        NOT NULL DEFAULT '',
    workspace_kind   TEXT        NOT NULL CHECK (workspace_kind IN ('server', 'host')),
    size_bytes       BIGINT      NOT NULL DEFAULT 0,
    measured_at      TIMESTAMPTZ,
    last_used_at     TIMESTAMPTZ,
    -- Set when the workspace is deleted: its folder is in the trash until restored or purged.
    deleted_at       TIMESTAMPTZ,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_kb_workspaces_user_name ON kb.workspaces (user_id, lower(name)) WHERE deleted_at IS NULL;

-- +goose Down
DROP INDEX IF EXISTS kb.uq_kb_workspaces_user_name;
DROP TABLE IF EXISTS kb.workspaces;
DELETE FROM kb.file_root_dirs WHERE kind IN ('workspace', 'host');
DROP INDEX IF EXISTS kb.uq_kb_file_root_dirs_for_new;
CREATE UNIQUE INDEX IF NOT EXISTS uq_kb_file_root_dirs_for_new_users ON kb.file_root_dirs (for_new_users) WHERE for_new_users;
ALTER TABLE kb.file_root_dirs DROP CONSTRAINT IF EXISTS file_root_dirs_for_new_check;
ALTER TABLE kb.file_root_dirs ADD CONSTRAINT file_root_dirs_check CHECK (NOT for_new_users OR kind = 'user');
ALTER TABLE kb.file_root_dirs DROP CONSTRAINT IF EXISTS file_root_dirs_kind_check;
ALTER TABLE kb.file_root_dirs ADD CONSTRAINT file_root_dirs_kind_check CHECK (kind IN ('user', 'shared'));

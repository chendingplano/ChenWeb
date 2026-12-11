-- +goose Up
CREATE TABLE IF NOT EXISTS research.diary_autosaves (
    diary_id    BIGINT      NOT NULL REFERENCES research.research_diaries(id) ON DELETE CASCADE,
    user_id     TEXT        NOT NULL,
    title       TEXT        NOT NULL DEFAULT '',
    summary     TEXT        NOT NULL DEFAULT '',
    keywords    JSONB       NOT NULL DEFAULT '[]'::jsonb,
    content     TEXT        NOT NULL DEFAULT '',
    diary_type  TEXT        NOT NULL DEFAULT 'diary',
    action      TEXT        NOT NULL DEFAULT 'none',
    document_id TEXT        NOT NULL DEFAULT '',
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (diary_id, user_id)
);

CREATE INDEX IF NOT EXISTS idx_diary_autosaves_user_id
    ON research.diary_autosaves(user_id);

CREATE TABLE IF NOT EXISTS research.diary_versions (
    id          BIGSERIAL   PRIMARY KEY,
    diary_id    BIGINT      NOT NULL REFERENCES research.research_diaries(id) ON DELETE CASCADE,
    version_num INT         NOT NULL,
    title       TEXT        NOT NULL DEFAULT '',
    summary     TEXT        NOT NULL DEFAULT '',
    keywords    JSONB       NOT NULL DEFAULT '[]'::jsonb,
    content     TEXT        NOT NULL DEFAULT '',
    diary_type  TEXT        NOT NULL DEFAULT 'diary',
    action      TEXT        NOT NULL DEFAULT 'none',
    document_id TEXT        NOT NULL DEFAULT '',
    source      TEXT        NOT NULL DEFAULT 'page',
    user_id     TEXT        NOT NULL DEFAULT '',
    kept        BOOLEAN     NOT NULL DEFAULT FALSE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_diary_versions_diary_id_created
    ON research.diary_versions(diary_id, created_at DESC, id DESC);

CREATE TABLE IF NOT EXISTS research.dev_plan_autosaves (
    dev_plan_id BIGINT      NOT NULL REFERENCES research.dev_plans(id) ON DELETE CASCADE,
    user_id     TEXT        NOT NULL,
    name        TEXT        NOT NULL DEFAULT '',
    title       TEXT        NOT NULL DEFAULT '',
    subtitle    TEXT        NOT NULL DEFAULT '',
    plan_type   TEXT        NOT NULL DEFAULT 'feature',
    category    TEXT        NOT NULL DEFAULT '',
    description TEXT        NOT NULL DEFAULT '',
    priority    TEXT        NOT NULL DEFAULT 'medium',
    source      TEXT        NOT NULL DEFAULT '',
    status      TEXT        NOT NULL DEFAULT 'thoughts',
    semos_url   TEXT        NOT NULL DEFAULT '',
    creator     TEXT        NOT NULL DEFAULT '',
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (dev_plan_id, user_id)
);

CREATE INDEX IF NOT EXISTS idx_dev_plan_autosaves_user_id
    ON research.dev_plan_autosaves(user_id);

CREATE TABLE IF NOT EXISTS research.dev_plan_versions (
    id            BIGSERIAL   PRIMARY KEY,
    dev_plan_id   BIGINT      NOT NULL REFERENCES research.dev_plans(id) ON DELETE CASCADE,
    version_num   INT         NOT NULL,
    name          TEXT        NOT NULL DEFAULT '',
    title         TEXT        NOT NULL DEFAULT '',
    subtitle      TEXT        NOT NULL DEFAULT '',
    plan_type     TEXT        NOT NULL DEFAULT 'feature',
    category      TEXT        NOT NULL DEFAULT '',
    description   TEXT        NOT NULL DEFAULT '',
    priority      TEXT        NOT NULL DEFAULT 'medium',
    source        TEXT        NOT NULL DEFAULT '',
    status        TEXT        NOT NULL DEFAULT 'thoughts',
    semos_url     TEXT        NOT NULL DEFAULT '',
    creator       TEXT        NOT NULL DEFAULT '',
    change_source TEXT        NOT NULL DEFAULT 'page',
    user_id       TEXT        NOT NULL DEFAULT '',
    kept          BOOLEAN     NOT NULL DEFAULT FALSE,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_dev_plan_versions_plan_id_created
    ON research.dev_plan_versions(dev_plan_id, created_at DESC, id DESC);

-- +goose Down
DROP INDEX IF EXISTS research.idx_dev_plan_versions_plan_id_created;
DROP TABLE IF EXISTS research.dev_plan_versions;
DROP INDEX IF EXISTS research.idx_dev_plan_autosaves_user_id;
DROP TABLE IF EXISTS research.dev_plan_autosaves;
DROP INDEX IF EXISTS research.idx_diary_versions_diary_id_created;
DROP TABLE IF EXISTS research.diary_versions;
DROP INDEX IF EXISTS research.idx_diary_autosaves_user_id;
DROP TABLE IF EXISTS research.diary_autosaves;

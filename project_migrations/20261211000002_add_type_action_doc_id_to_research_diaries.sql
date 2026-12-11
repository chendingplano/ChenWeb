-- +goose Up
ALTER TABLE research.research_diaries
    ADD COLUMN IF NOT EXISTS diary_type  TEXT NOT NULL DEFAULT 'diary',
    ADD COLUMN IF NOT EXISTS action      TEXT NOT NULL DEFAULT 'none',
    ADD COLUMN IF NOT EXISTS document_id TEXT NOT NULL DEFAULT '';

CREATE UNIQUE INDEX IF NOT EXISTS idx_research_diaries_document_id_unique
    ON research.research_diaries(document_id)
    WHERE document_id <> '';

CREATE INDEX IF NOT EXISTS idx_research_diaries_diary_type
    ON research.research_diaries(diary_type);

CREATE INDEX IF NOT EXISTS idx_research_diaries_action
    ON research.research_diaries(action);

CREATE TABLE IF NOT EXISTS research.diary_types (
    code       TEXT        PRIMARY KEY,
    label      TEXT        NOT NULL,
    sort_order INT         NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

INSERT INTO research.diary_types (code, label, sort_order) VALUES
    ('diary',       'Diary',                1),
    ('rqmt',        'Requirement',          2),
    ('design',      'Design',               3),
    ('devdoc',      'Development Document', 4),
    ('user-manual', 'User''s Manual',       5)
ON CONFLICT (code) DO NOTHING;

CREATE TABLE IF NOT EXISTS research.diary_actions (
    code       TEXT        PRIMARY KEY,
    label      TEXT        NOT NULL,
    sort_order INT         NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

INSERT INTO research.diary_actions (code, label, sort_order) VALUES
    ('none',         'none',         1),
    ('to-read',      'to-read',      2),
    ('put-on-hold',  'put-on-hold',  3),
    ('review-later', 'review-later', 4)
ON CONFLICT (code) DO NOTHING;

-- +goose Down
DROP TABLE IF EXISTS research.diary_actions;
DROP TABLE IF EXISTS research.diary_types;
DROP INDEX IF EXISTS research.idx_research_diaries_action;
DROP INDEX IF EXISTS research.idx_research_diaries_diary_type;
DROP INDEX IF EXISTS research.idx_research_diaries_document_id_unique;

ALTER TABLE research.research_diaries
    DROP COLUMN IF EXISTS document_id,
    DROP COLUMN IF EXISTS action,
    DROP COLUMN IF EXISTS diary_type;

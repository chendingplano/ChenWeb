-- +goose Up
CREATE SCHEMA IF NOT EXISTS research;

CREATE TABLE IF NOT EXISTS research.research_diaries (
    id         BIGSERIAL    PRIMARY KEY,
    user_id    TEXT         NOT NULL,
    title      TEXT         NOT NULL,
    summary    TEXT         NOT NULL DEFAULT '',
    keywords   JSONB        NOT NULL DEFAULT '[]'::jsonb,
    content    TEXT         NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_research_diaries_user_id ON research.research_diaries(user_id);
CREATE INDEX IF NOT EXISTS idx_research_diaries_updated_at ON research.research_diaries(updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_research_diaries_keywords ON research.research_diaries USING GIN (keywords);

-- +goose Down
DROP INDEX  IF EXISTS research.idx_research_diaries_keywords;
DROP INDEX  IF EXISTS research.idx_research_diaries_updated_at;
DROP INDEX  IF EXISTS research.idx_research_diaries_user_id;
DROP TABLE  IF EXISTS research.research_diaries;

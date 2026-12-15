-- +goose Up
-- Canonical topics linked to an agent doc, stored as a JSONB array of
-- {"term_id": "...", "label": "...", "status": "..."} objects (20261211-01-rqmt).
ALTER TABLE research.agent_docs
    ADD COLUMN IF NOT EXISTS topics JSONB NOT NULL DEFAULT '[]'::jsonb;

-- Versions and autosaves copy the document fields, so they carry topics too.
ALTER TABLE research.agent_doc_versions
    ADD COLUMN IF NOT EXISTS topics JSONB NOT NULL DEFAULT '[]'::jsonb;

ALTER TABLE research.agent_doc_autosaves
    ADD COLUMN IF NOT EXISTS topics JSONB NOT NULL DEFAULT '[]'::jsonb;

CREATE INDEX IF NOT EXISTS idx_agent_docs_topics
    ON research.agent_docs USING gin (topics);

-- +goose Down
DROP INDEX IF EXISTS research.idx_agent_docs_topics;
ALTER TABLE research.agent_doc_autosaves DROP COLUMN IF EXISTS topics;
ALTER TABLE research.agent_doc_versions DROP COLUMN IF EXISTS topics;
ALTER TABLE research.agent_docs DROP COLUMN IF EXISTS topics;

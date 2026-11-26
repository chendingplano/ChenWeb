-- +goose Up
-- Turn kb.harness_sessions / kb.harness_messages into a read-only index of every
-- harness's sessions (openspec change harness-sessions-index). The harness stays
-- the source of truth; ChenWeb fills these tables by reading the gateways.
ALTER TABLE kb.harness_sessions
    ADD COLUMN IF NOT EXISTS provider         TEXT        NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS first_prompt     TEXT        NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS message_count    INTEGER     NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS source_updated   TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS synced_at        TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS missing_listings INTEGER     NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS truncated        BOOLEAN     NOT NULL DEFAULT FALSE;

CREATE INDEX IF NOT EXISTS idx_harness_sessions_provider
    ON kb.harness_sessions (provider, source_updated DESC);
CREATE INDEX IF NOT EXISTS idx_harness_sessions_source_updated
    ON kb.harness_sessions (source_updated);

-- BM25 (ParadeDB pg_search, Jieba tokenizer, as kb.search_artifacts) so Chinese
-- and English text is searchable. Skipped when pg_search is not installed.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_available_extensions WHERE name = 'pg_search') THEN
        CREATE EXTENSION IF NOT EXISTS pg_search;
    ELSE
        RAISE NOTICE 'pg_search extension is not available; skipping BM25 indexes for kb.harness_messages and kb.harness_sessions';
    END IF;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'pg_search') THEN
        RETURN;
    END IF;
    EXECUTE $idx$
        CREATE INDEX IF NOT EXISTS idx_harness_messages_bm25
        ON kb.harness_messages
        USING bm25 (id, content_text)
        WITH (
            key_field = 'id',
            text_fields = '{"content_text": {"tokenizer": {"type": "jieba"}}}'
        )
    $idx$;
    EXECUTE $idx$
        CREATE INDEX IF NOT EXISTS idx_harness_sessions_bm25
        ON kb.harness_sessions
        USING bm25 (id, title, first_prompt)
        WITH (
            key_field = 'id',
            text_fields = '{"title": {"tokenizer": {"type": "jieba"}}, "first_prompt": {"tokenizer": {"type": "jieba"}}}'
        )
    $idx$;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP INDEX IF EXISTS kb.idx_harness_sessions_bm25;
DROP INDEX IF EXISTS kb.idx_harness_messages_bm25;
DROP INDEX IF EXISTS kb.idx_harness_sessions_source_updated;
DROP INDEX IF EXISTS kb.idx_harness_sessions_provider;
ALTER TABLE kb.harness_sessions
    DROP COLUMN IF EXISTS truncated,
    DROP COLUMN IF EXISTS missing_listings,
    DROP COLUMN IF EXISTS synced_at,
    DROP COLUMN IF EXISTS source_updated,
    DROP COLUMN IF EXISTS message_count,
    DROP COLUMN IF EXISTS first_prompt,
    DROP COLUMN IF EXISTS provider;

-- +goose Up
ALTER TABLE kb.crawl_processing_events ADD COLUMN IF NOT EXISTS next_attempt_at TIMESTAMPTZ;
ALTER TABLE kb.crawl_processing_events ADD COLUMN IF NOT EXISTS attempt_count INTEGER NOT NULL DEFAULT 0 CHECK (attempt_count >= 0);
CREATE TABLE IF NOT EXISTS kb.crawl_site_requests (
    id BIGSERIAL PRIMARY KEY,
    host TEXT NOT NULL UNIQUE,
    next_request_at TIMESTAMPTZ NOT NULL
);

-- +goose Down
DROP TABLE IF EXISTS kb.crawl_site_requests;
ALTER TABLE kb.crawl_processing_events DROP COLUMN IF EXISTS attempt_count;
ALTER TABLE kb.crawl_processing_events DROP COLUMN IF EXISTS next_attempt_at;

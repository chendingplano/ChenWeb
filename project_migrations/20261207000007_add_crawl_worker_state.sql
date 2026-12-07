-- +goose Up
ALTER TABLE kb.crawl_job_urls ADD COLUMN IF NOT EXISTS worker_slot INTEGER CHECK (worker_slot >= 0);
ALTER TABLE kb.crawl_job_urls ADD COLUMN IF NOT EXISTS attempt_count INTEGER NOT NULL DEFAULT 0 CHECK (attempt_count >= 0);
ALTER TABLE kb.crawl_job_urls ADD COLUMN IF NOT EXISTS requested_urls JSONB NOT NULL DEFAULT '[]'::jsonb CHECK (jsonb_typeof(requested_urls) = 'array');
CREATE INDEX IF NOT EXISTS idx_crawl_job_urls_pending ON kb.crawl_job_urls (id) WHERE state = 'pending';
CREATE INDEX IF NOT EXISTS idx_crawl_job_urls_worker ON kb.crawl_job_urls (worker_slot) WHERE state = 'running';

-- +goose Down
DROP INDEX IF EXISTS kb.idx_crawl_job_urls_worker;
DROP INDEX IF EXISTS kb.idx_crawl_job_urls_pending;
ALTER TABLE kb.crawl_job_urls DROP COLUMN IF EXISTS requested_urls;
ALTER TABLE kb.crawl_job_urls DROP COLUMN IF EXISTS attempt_count;
ALTER TABLE kb.crawl_job_urls DROP COLUMN IF EXISTS worker_slot;

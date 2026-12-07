-- +goose Up
CREATE TABLE IF NOT EXISTS kb.crawl_jobs (
    id BIGINT PRIMARY KEY,
    knowledge_store_id BIGINT NOT NULL REFERENCES kb.knowledge_stores(id),
    user_id TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'running', 'completed')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    completed_at TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_crawl_jobs_user_created ON kb.crawl_jobs (user_id, created_at DESC);

CREATE TABLE IF NOT EXISTS kb.crawl_job_urls (
    id BIGSERIAL PRIMARY KEY,
    crawl_job_id BIGINT NOT NULL REFERENCES kb.crawl_jobs(id) ON DELETE CASCADE,
    requested_url TEXT NOT NULL,
    canonical_url TEXT NOT NULL,
    state TEXT NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'running', 'collected', 'unchanged', 'rejected', 'robots_blocked', 'failed')),
    reason TEXT NOT NULL DEFAULT '',
    input_id BIGINT REFERENCES kb.inputs(id) ON DELETE SET NULL,
    UNIQUE (crawl_job_id, canonical_url)
);

-- +goose Down
DROP TABLE IF EXISTS kb.crawl_job_urls;
DROP INDEX IF EXISTS kb.idx_crawl_jobs_user_created;
DROP TABLE IF EXISTS kb.crawl_jobs;

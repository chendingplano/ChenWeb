-- +goose Up
ALTER TABLE kb.inputs DROP CONSTRAINT IF EXISTS inputs_doc_origin_check;
ALTER TABLE kb.inputs ADD CONSTRAINT inputs_doc_origin_check CHECK (doc_origin IN ('local', 'remote', 'web'));

CREATE TABLE IF NOT EXISTS kb.crawl_pages (
    id BIGSERIAL PRIMARY KEY,
    knowledge_store_id BIGINT NOT NULL REFERENCES kb.knowledge_stores(id),
    canonical_url TEXT NOT NULL,
    input_id BIGINT NOT NULL REFERENCES kb.inputs(id) ON DELETE CASCADE,
    fingerprint VARCHAR(64) NOT NULL,
    last_fetched_at TIMESTAMPTZ NOT NULL,
    UNIQUE (knowledge_store_id, canonical_url)
);
CREATE INDEX IF NOT EXISTS idx_crawl_pages_input ON kb.crawl_pages(input_id);

CREATE TABLE IF NOT EXISTS kb.crawl_fetches (
    id BIGSERIAL PRIMARY KEY,
    crawl_page_id BIGINT NOT NULL REFERENCES kb.crawl_pages(id) ON DELETE CASCADE,
    crawl_job_id BIGINT NOT NULL REFERENCES kb.crawl_jobs(id),
    crawl_job_url_id BIGINT NOT NULL UNIQUE REFERENCES kb.crawl_job_urls(id),
    state TEXT NOT NULL CHECK (state IN ('collected', 'unchanged')),
    requested_url TEXT NOT NULL,
    final_url TEXT NOT NULL,
    fetched_at TIMESTAMPTZ NOT NULL,
    fingerprint VARCHAR(64) NOT NULL,
    html_filename TEXT NOT NULL DEFAULT '',
    markdown_filename TEXT NOT NULL DEFAULT '',
    document_filename TEXT NOT NULL DEFAULT '',
    provenance JSONB NOT NULL DEFAULT '{}'::jsonb
);
CREATE INDEX IF NOT EXISTS idx_crawl_fetches_page_time ON kb.crawl_fetches(crawl_page_id, fetched_at DESC);

CREATE TABLE IF NOT EXISTS kb.crawl_processing_events (
    id BIGSERIAL PRIMARY KEY,
    input_id BIGINT NOT NULL REFERENCES kb.inputs(id) ON DELETE CASCADE,
    crawl_fetch_id BIGINT NOT NULL UNIQUE REFERENCES kb.crawl_fetches(id) ON DELETE CASCADE,
    subject TEXT NOT NULL,
    payload JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    published_at TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_crawl_processing_events_pending ON kb.crawl_processing_events(id) WHERE published_at IS NULL;

-- +goose Down
DROP TABLE IF EXISTS kb.crawl_processing_events;
DROP TABLE IF EXISTS kb.crawl_fetches;
DROP TABLE IF EXISTS kb.crawl_pages;
-- Restoring the old origin vocabulary preserves document records and files.
UPDATE kb.inputs SET doc_origin = 'local' WHERE doc_origin = 'web';
ALTER TABLE kb.inputs DROP CONSTRAINT IF EXISTS inputs_doc_origin_check;
ALTER TABLE kb.inputs ADD CONSTRAINT inputs_doc_origin_check CHECK (doc_origin IN ('local', 'remote'));

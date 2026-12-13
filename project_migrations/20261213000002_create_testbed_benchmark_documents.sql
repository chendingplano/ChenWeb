-- +goose Up
-- Benchmark documents (openspec benchmark-documents): made-up documents with planted statements and
-- known answers, made for one reviewer against reference documents in the knowledge base by the
-- create-benchmark-document skill. Files live in $DATA_HOME_DIR/benchmark/<reviewer>/<id>/.
CREATE SCHEMA IF NOT EXISTS testbed;

CREATE TABLE IF NOT EXISTS testbed.benchmark_documents (
    id                   BIGSERIAL   PRIMARY KEY,
    reviewer             TEXT        NOT NULL CHECK (reviewer <> ''),
    reference_record_ids BIGINT[]    NOT NULL DEFAULT '{}',
    title                TEXT        NOT NULL,
    doc_lang             TEXT        NOT NULL,
    folder               TEXT        NOT NULL DEFAULT '',
    files                JSONB       NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(files) = 'object'),
    item_counts          JSONB       NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(item_counts) = 'object'),
    status               TEXT        NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'ready', 'retired')),
    input_record_id      BIGINT      REFERENCES kb.inputs(id) ON DELETE SET NULL,
    notes                TEXT        NOT NULL DEFAULT '',
    created_by           TEXT        NOT NULL,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_benchmark_documents_reviewer
    ON testbed.benchmark_documents (reviewer);
CREATE INDEX IF NOT EXISTS idx_benchmark_documents_reference_record_ids
    ON testbed.benchmark_documents USING GIN (reference_record_ids);

COMMENT ON TABLE testbed.benchmark_documents IS
    'Made-up documents with planted statements and known answers, one row per document, made for one reviewer '
    '(reviewer = the [reviewers.<name>] key) against reference_record_ids. files: per file name, its sha256, md5 '
    'and size; Compliance Review excludes kb.inputs records with these md5s from its search.';
COMMENT ON COLUMN testbed.benchmark_documents.folder IS 'Folder relative to $DATA_HOME_DIR/benchmark/';
COMMENT ON COLUMN testbed.benchmark_documents.item_counts IS 'Statements per expected answer';
COMMENT ON COLUMN testbed.benchmark_documents.input_record_id IS 'The kb.inputs record once imported';

CREATE TABLE IF NOT EXISTS testbed.benchmark_document_items (
    id                    BIGSERIAL PRIMARY KEY,
    benchmark_document_id BIGINT    NOT NULL REFERENCES testbed.benchmark_documents(id) ON DELETE CASCADE,
    item_key              TEXT      NOT NULL CHECK (item_key <> ''),
    statement             TEXT      NOT NULL CHECK (statement <> ''),
    expected              TEXT      NOT NULL CHECK (expected <> ''),
    reference_record_id   BIGINT    REFERENCES kb.inputs(id) ON DELETE SET NULL,
    reference_clause      TEXT      NOT NULL DEFAULT '',
    reference_quote       TEXT      NOT NULL DEFAULT '',
    reason                TEXT      NOT NULL,
    UNIQUE (benchmark_document_id, item_key)
);

COMMENT ON TABLE testbed.benchmark_document_items IS
    'One planted statement of a benchmark document: its clause number (item_key), exact text, expected answer '
    '(allowed values per reviewer, checked by the skill) and the reference clause and quote that decide it.';

-- +goose Down
DROP TABLE IF EXISTS testbed.benchmark_document_items;
DROP INDEX IF EXISTS testbed.idx_benchmark_documents_reference_record_ids;
DROP INDEX IF EXISTS testbed.idx_benchmark_documents_reviewer;
DROP TABLE IF EXISTS testbed.benchmark_documents;

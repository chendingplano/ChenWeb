-- +goose Up
-- Canonical Keywords Ontology (20261211-02-rqmt)
-- Extends kb.ontology_terms (term_kind = 'keyword') and kb.keyword_occurrences
-- with per-tenant scoping and semantic auto-link audit metadata, matching
-- Canonical Topics (20261211-01-rqmt).

-- 1. Allow term_kind = 'keyword' in kb.ontology_terms
ALTER TABLE kb.ontology_terms
    DROP CONSTRAINT IF EXISTS ontology_terms_term_kind_check;
ALTER TABLE kb.ontology_terms
    ADD CONSTRAINT ontology_terms_term_kind_check
    CHECK (term_kind = ANY (ARRAY[
        'class'::text, 'property'::text, 'individual'::text, 'concept'::text,
        'metric_definition'::text, 'quantity_kind'::text, 'unit'::text,
        'dimension'::text, 'topic'::text, 'keyword'::text
    ]));

-- 2. Extend kb.keyword_occurrences with per-tenant canonical keyword binding & semantic auto-link fields
ALTER TABLE kb.keyword_occurrences
    ADD COLUMN IF NOT EXISTS tenant_id             TEXT             NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS match_method          TEXT             NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS is_semantic_auto_link BOOLEAN          NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS match_score           DOUBLE PRECISION,
    ADD COLUMN IF NOT EXISTS reviewed_by           TEXT,
    ADD COLUMN IF NOT EXISTS reviewed_at           TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS updated_at            TIMESTAMPTZ      NOT NULL DEFAULT NOW();

CREATE INDEX IF NOT EXISTS idx_kb_keyword_occurrences_tenant_term
    ON kb.keyword_occurrences (tenant_id, term_id)
    WHERE term_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_kb_keyword_occurrences_semantic_auto_link
    ON kb.keyword_occurrences (tenant_id, is_semantic_auto_link, updated_at DESC)
    WHERE is_semantic_auto_link = TRUE;

-- +goose Down
DROP INDEX IF EXISTS kb.idx_kb_keyword_occurrences_semantic_auto_link;
DROP INDEX IF EXISTS kb.idx_kb_keyword_occurrences_tenant_term;

ALTER TABLE kb.keyword_occurrences
    DROP COLUMN IF EXISTS updated_at,
    DROP COLUMN IF EXISTS reviewed_at,
    DROP COLUMN IF EXISTS reviewed_by,
    DROP COLUMN IF EXISTS match_score,
    DROP COLUMN IF EXISTS is_semantic_auto_link,
    DROP COLUMN IF EXISTS match_method,
    DROP COLUMN IF EXISTS tenant_id;

ALTER TABLE kb.ontology_terms
    DROP CONSTRAINT IF EXISTS ontology_terms_term_kind_check;
ALTER TABLE kb.ontology_terms
    ADD CONSTRAINT ontology_terms_term_kind_check
    CHECK (term_kind = ANY (ARRAY[
        'class'::text, 'property'::text, 'individual'::text, 'concept'::text,
        'metric_definition'::text, 'quantity_kind'::text, 'unit'::text,
        'dimension'::text, 'topic'::text
    ]));

-- +goose Up
-- Canonical Topics Ontology (20261211-01-rqmt)
-- Extends kb.ontology_terms (term_kind = 'topic'), kb.ontology_term_labels,
-- kb.ontology_term_redirects, and kb.topics with per-tenant scoping,
-- normalized multi-lingual labels, embeddings, hierarchy schema shapes
-- (broader/narrower, inactive in v1), and revision history.

-- 1. Extend kb.ontology_terms, kb.ontology_term_headers, kb.ontology_term_revisions
ALTER TABLE kb.ontology_terms
    ADD COLUMN IF NOT EXISTS tenant_id       TEXT        NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS broader_term_id TEXT,
    ADD COLUMN IF NOT EXISTS source          TEXT        NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS reviewed_by     TEXT,
    ADD COLUMN IF NOT EXISTS reviewed_at     TIMESTAMPTZ;

ALTER TABLE kb.ontology_term_headers
    ADD COLUMN IF NOT EXISTS tenant_id       TEXT        NOT NULL DEFAULT '';

ALTER TABLE kb.ontology_term_revisions
    ADD COLUMN IF NOT EXISTS tenant_id       TEXT        NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS broader_term_id TEXT,
    ADD COLUMN IF NOT EXISTS source          TEXT        NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS reviewed_by     TEXT,
    ADD COLUMN IF NOT EXISTS reviewed_at     TIMESTAMPTZ;

ALTER TABLE kb.ontology_terms
    DROP CONSTRAINT IF EXISTS ontology_terms_term_kind_check;
ALTER TABLE kb.ontology_terms
    ADD CONSTRAINT ontology_terms_term_kind_check
    CHECK (term_kind = ANY (ARRAY[
        'class'::text, 'property'::text, 'individual'::text, 'concept'::text,
        'metric_definition'::text, 'quantity_kind'::text, 'unit'::text,
        'dimension'::text, 'topic'::text
    ]));

ALTER TABLE kb.ontology_terms
    DROP CONSTRAINT IF EXISTS ontology_terms_status_check;
ALTER TABLE kb.ontology_terms
    ADD CONSTRAINT ontology_terms_status_check
    CHECK (status = ANY (ARRAY[
        'draft'::text, 'in_review'::text, 'proposed'::text, 'approved'::text,
        'included_in_release'::text, 'auto-promoted'::text,
        'merged'::text, 'superseded'::text, 'rejected'::text, 'deprecated'::text
    ]));

CREATE INDEX IF NOT EXISTS idx_kb_ontology_terms_tenant_kind_status
    ON kb.ontology_terms (tenant_id, term_kind, status);

CREATE INDEX IF NOT EXISTS idx_kb_ontology_term_headers_tenant_kind
    ON kb.ontology_term_headers (tenant_id, term_kind);

CREATE INDEX IF NOT EXISTS idx_kb_ontology_term_revisions_tenant_kind_status
    ON kb.ontology_term_revisions (tenant_id, term_kind, status);

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION kb.sync_ontology_term_revision_after_insert()
 RETURNS trigger
 LANGUAGE plpgsql
AS $function$
BEGIN
    INSERT INTO kb.ontology_term_headers (
        term_id,
        term_kind,
        module_id,
        tenant_id,
        create_time,
        create_by
    )
    VALUES (
        NEW.term_id,
        NEW.term_kind,
        NEW.module_id,
        NEW.tenant_id,
        NEW.create_time,
        NEW.create_by
    )
    ON CONFLICT (term_id) DO NOTHING;

    INSERT INTO kb.ontology_term_revisions (
        term_id,
        revision,
        source_term_row_id,
        term_kind,
        module_id,
        status,
        definition,
        scope,
        properties,
        source_candidate_id,
        released_in_release_id,
        create_time,
        create_by,
        modify_time,
        modify_by,
        tenant_id,
        broader_term_id,
        source,
        reviewed_by,
        reviewed_at
    )
    VALUES (
        NEW.term_id,
        NEW.version,
        NEW.id,
        NEW.term_kind,
        NEW.module_id,
        NEW.status,
        NEW.definition,
        NEW.scope,
        NEW.properties,
        NEW.source_candidate_id,
        NEW.released_in_release_id,
        NEW.create_time,
        NEW.create_by,
        NEW.modify_time,
        NEW.modify_by,
        NEW.tenant_id,
        NEW.broader_term_id,
        NEW.source,
        NEW.reviewed_by,
        NEW.reviewed_at
    )
    ON CONFLICT (source_term_row_id) DO NOTHING;

    RETURN NEW;
END;
$function$;
-- +goose StatementEnd

CREATE OR REPLACE VIEW kb.ontology_terms_current AS
SELECT DISTINCT ON (term_id)
    source_term_row_id AS id,
    term_id,
    revision AS version,
    term_kind,
    module_id,
    status,
    definition,
    scope,
    source_candidate_id,
    create_time,
    create_by,
    modify_time,
    modify_by,
    released_in_release_id,
    properties,
    tenant_id,
    broader_term_id,
    source,
    reviewed_by,
    reviewed_at
FROM kb.ontology_term_revisions revision
ORDER BY term_id, revision DESC, revision.id DESC;

-- 2. Extend kb.ontology_term_labels
ALTER TABLE kb.ontology_term_labels
    ADD COLUMN IF NOT EXISTS tenant_id      TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS normalized_key TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS embedding      vector(1024);

ALTER TABLE kb.ontology_term_labels
    DROP CONSTRAINT IF EXISTS ontology_term_labels_status_check;
ALTER TABLE kb.ontology_term_labels
    ADD CONSTRAINT ontology_term_labels_status_check
    CHECK (status = ANY (ARRAY[
        'draft'::text, 'in_review'::text, 'proposed'::text, 'approved'::text,
        'included_in_release'::text, 'auto-promoted'::text,
        'merged'::text, 'superseded'::text, 'rejected'::text, 'deprecated'::text
    ]));

CREATE INDEX IF NOT EXISTS idx_kb_ontology_term_labels_tenant_norm
    ON kb.ontology_term_labels (tenant_id, normalized_key)
    WHERE normalized_key <> '';

CREATE INDEX IF NOT EXISTS idx_kb_ontology_term_labels_norm_trgm
    ON kb.ontology_term_labels USING gin (normalized_key gin_trgm_ops)
    WHERE normalized_key <> '';

CREATE INDEX IF NOT EXISTS idx_kb_ontology_term_labels_embedding_hnsw
    ON kb.ontology_term_labels USING hnsw (embedding vector_cosine_ops)
    WHERE embedding IS NOT NULL;

CREATE UNIQUE INDEX IF NOT EXISTS uq_kb_ontology_topic_active_pref_label
    ON kb.ontology_term_labels (tenant_id, term_id, lang)
    WHERE tenant_id <> ''
      AND label_role = 'prefLabel'
      AND status IN ('proposed', 'approved', 'included_in_release', 'auto-promoted');

-- 3. Extend kb.ontology_term_redirects with tenant_id
ALTER TABLE kb.ontology_term_redirects
    ADD COLUMN IF NOT EXISTS tenant_id TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_kb_ontology_term_redirects_tenant_source
    ON kb.ontology_term_redirects (tenant_id, source_term_id)
    WHERE active;

-- 4. Hierarchy relation shape (broader / narrower) — inactive in v1
CREATE TABLE IF NOT EXISTS kb.ontology_topic_relations (
    id              BIGSERIAL   PRIMARY KEY,
    tenant_id       TEXT        NOT NULL,
    subject_term_id TEXT        NOT NULL REFERENCES kb.ontology_term_headers(term_id) ON DELETE CASCADE,
    relation_kind   TEXT        NOT NULL CHECK (relation_kind IN ('broader', 'narrower')),
    object_term_id  TEXT        NOT NULL REFERENCES kb.ontology_term_headers(term_id) ON DELETE CASCADE,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    created_by      TEXT        NOT NULL DEFAULT '',
    CHECK (subject_term_id <> object_term_id)
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_kb_ontology_topic_relations_edge
    ON kb.ontology_topic_relations (tenant_id, subject_term_id, relation_kind, object_term_id);

CREATE INDEX IF NOT EXISTS idx_kb_ontology_topic_relations_object
    ON kb.ontology_topic_relations (tenant_id, object_term_id, relation_kind);

-- 5. Revision history for topic curation audit trail
CREATE TABLE IF NOT EXISTS kb.ontology_topic_revisions (
    id          BIGSERIAL   PRIMARY KEY,
    tenant_id   TEXT        NOT NULL,
    term_id     TEXT        NOT NULL REFERENCES kb.ontology_term_headers(term_id) ON DELETE CASCADE,
    action      TEXT        NOT NULL,
    actor       TEXT        NOT NULL DEFAULT '',
    reason      TEXT        NOT NULL DEFAULT '',
    detail      JSONB       NOT NULL DEFAULT '{}'::jsonb,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_kb_ontology_topic_revisions_tenant_term
    ON kb.ontology_topic_revisions (tenant_id, term_id, created_at DESC);

-- 6. Extend kb.topics to link document-level extracted topics to Canonical Topics
ALTER TABLE kb.topics
    ADD COLUMN IF NOT EXISTS tenant_id              TEXT             NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS canonical_topic_id     TEXT,
    ADD COLUMN IF NOT EXISTS match_method           TEXT             NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS is_semantic_auto_link  BOOLEAN          NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS match_score            DOUBLE PRECISION,
    ADD COLUMN IF NOT EXISTS extracted_surface_text TEXT             NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS reviewed_by            TEXT,
    ADD COLUMN IF NOT EXISTS reviewed_at            TIMESTAMPTZ;

CREATE INDEX IF NOT EXISTS idx_kb_topics_tenant_canonical
    ON kb.topics (tenant_id, canonical_topic_id)
    WHERE canonical_topic_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_kb_topics_semantic_auto_link
    ON kb.topics (tenant_id, is_semantic_auto_link, updated_at DESC)
    WHERE is_semantic_auto_link = TRUE;

-- +goose Down
DROP INDEX IF EXISTS kb.idx_kb_topics_semantic_auto_link;
DROP INDEX IF EXISTS kb.idx_kb_topics_tenant_canonical;

ALTER TABLE kb.topics
    DROP COLUMN IF EXISTS reviewed_at,
    DROP COLUMN IF EXISTS reviewed_by,
    DROP COLUMN IF EXISTS extracted_surface_text,
    DROP COLUMN IF EXISTS match_score,
    DROP COLUMN IF EXISTS is_semantic_auto_link,
    DROP COLUMN IF EXISTS match_method,
    DROP COLUMN IF EXISTS canonical_topic_id,
    DROP COLUMN IF EXISTS tenant_id;

DROP INDEX IF EXISTS kb.idx_kb_ontology_topic_revisions_tenant_term;
DROP TABLE IF EXISTS kb.ontology_topic_revisions;

DROP INDEX IF EXISTS kb.idx_kb_ontology_topic_relations_object;
DROP INDEX IF EXISTS kb.uq_kb_ontology_topic_relations_edge;
DROP TABLE IF EXISTS kb.ontology_topic_relations;

DROP INDEX IF EXISTS kb.idx_kb_ontology_term_redirects_tenant_source;
ALTER TABLE kb.ontology_term_redirects
    DROP COLUMN IF EXISTS tenant_id;

DROP INDEX IF EXISTS kb.uq_kb_ontology_topic_active_pref_label;
DROP INDEX IF EXISTS kb.idx_kb_ontology_term_labels_embedding_hnsw;
DROP INDEX IF EXISTS kb.idx_kb_ontology_term_labels_norm_trgm;
DROP INDEX IF EXISTS kb.idx_kb_ontology_term_labels_tenant_norm;

ALTER TABLE kb.ontology_term_labels
    DROP CONSTRAINT IF EXISTS ontology_term_labels_status_check;
ALTER TABLE kb.ontology_term_labels
    ADD CONSTRAINT ontology_term_labels_status_check
    CHECK (status = ANY (ARRAY[
        'draft'::text, 'in_review'::text, 'approved'::text,
        'included_in_release'::text, 'auto-promoted'::text,
        'superseded'::text, 'rejected'::text
    ]));

ALTER TABLE kb.ontology_term_labels
    DROP COLUMN IF EXISTS embedding,
    DROP COLUMN IF EXISTS normalized_key,
    DROP COLUMN IF EXISTS tenant_id;

DROP VIEW IF EXISTS kb.ontology_terms_current;
CREATE VIEW kb.ontology_terms_current AS
SELECT DISTINCT ON (term_id)
    source_term_row_id AS id,
    term_id,
    revision AS version,
    term_kind,
    module_id,
    status,
    definition,
    scope,
    source_candidate_id,
    create_time,
    create_by,
    modify_time,
    modify_by,
    released_in_release_id,
    properties
FROM kb.ontology_term_revisions revision
ORDER BY term_id, revision DESC, revision.id DESC;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION kb.sync_ontology_term_revision_after_insert()
 RETURNS trigger
 LANGUAGE plpgsql
AS $function$
BEGIN
    INSERT INTO kb.ontology_term_headers (
        term_id,
        term_kind,
        module_id,
        create_time,
        create_by
    )
    VALUES (
        NEW.term_id,
        NEW.term_kind,
        NEW.module_id,
        NEW.create_time,
        NEW.create_by
    )
    ON CONFLICT (term_id) DO NOTHING;

    INSERT INTO kb.ontology_term_revisions (
        term_id,
        revision,
        source_term_row_id,
        term_kind,
        module_id,
        status,
        definition,
        scope,
        properties,
        source_candidate_id,
        released_in_release_id,
        create_time,
        create_by,
        modify_time,
        modify_by
    )
    VALUES (
        NEW.term_id,
        NEW.version,
        NEW.id,
        NEW.term_kind,
        NEW.module_id,
        NEW.status,
        NEW.definition,
        NEW.scope,
        NEW.properties,
        NEW.source_candidate_id,
        NEW.released_in_release_id,
        NEW.create_time,
        NEW.create_by,
        NEW.modify_time,
        NEW.modify_by
    )
    ON CONFLICT (source_term_row_id) DO NOTHING;

    RETURN NEW;
END;
$function$;
-- +goose StatementEnd

DROP INDEX IF EXISTS kb.idx_kb_ontology_term_revisions_tenant_kind_status;
DROP INDEX IF EXISTS kb.idx_kb_ontology_term_headers_tenant_kind;
DROP INDEX IF EXISTS kb.idx_kb_ontology_terms_tenant_kind_status;

ALTER TABLE kb.ontology_terms
    DROP CONSTRAINT IF EXISTS ontology_terms_status_check;
ALTER TABLE kb.ontology_terms
    ADD CONSTRAINT ontology_terms_status_check
    CHECK (status = ANY (ARRAY[
        'draft'::text, 'in_review'::text, 'approved'::text,
        'included_in_release'::text, 'auto-promoted'::text,
        'superseded'::text, 'rejected'::text
    ]));

ALTER TABLE kb.ontology_terms
    DROP CONSTRAINT IF EXISTS ontology_terms_term_kind_check;
ALTER TABLE kb.ontology_terms
    ADD CONSTRAINT ontology_terms_term_kind_check
    CHECK (term_kind = ANY (ARRAY[
        'class'::text, 'property'::text, 'individual'::text, 'concept'::text,
        'metric_definition'::text, 'quantity_kind'::text, 'unit'::text,
        'dimension'::text
    ]));

ALTER TABLE kb.ontology_term_revisions
    DROP COLUMN IF EXISTS reviewed_at,
    DROP COLUMN IF EXISTS reviewed_by,
    DROP COLUMN IF EXISTS source,
    DROP COLUMN IF EXISTS broader_term_id,
    DROP COLUMN IF EXISTS tenant_id;

ALTER TABLE kb.ontology_term_headers
    DROP COLUMN IF EXISTS tenant_id;

ALTER TABLE kb.ontology_terms
    DROP COLUMN IF EXISTS reviewed_at,
    DROP COLUMN IF EXISTS reviewed_by,
    DROP COLUMN IF EXISTS source,
    DROP COLUMN IF EXISTS broader_term_id,
    DROP COLUMN IF EXISTS tenant_id;

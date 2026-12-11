-- +goose Up
-- 1. Topic-to-Artifact many-to-many bindings (20261211-03-rqmt)
CREATE TABLE IF NOT EXISTS kb.topic_artifact_links (
    id                    BIGSERIAL        PRIMARY KEY,
    tenant_id             TEXT             NOT NULL,
    canonical_topic_id    TEXT             NOT NULL REFERENCES kb.ontology_term_headers(term_id) ON DELETE CASCADE,
    artifact_type         TEXT             NOT NULL,
    artifact_id           TEXT             NOT NULL,
    input_record_id       BIGINT           NULL REFERENCES kb.inputs(id) ON DELETE CASCADE,
    role                  TEXT             NOT NULL DEFAULT 'secondary'
                          CHECK (role IN ('primary', 'secondary', 'mentioned')),
    relevance_score       DOUBLE PRECISION NOT NULL DEFAULT 1.0
                          CHECK (relevance_score >= 0.0 AND relevance_score <= 1.0),
    assignment_method     TEXT             NOT NULL DEFAULT 'manual'
                          CHECK (assignment_method IN (
                              'manual', 'line_span_inheritance', 'direct_llm',
                              'keyword_inference', 'semantic_embedding', 'rule_based'
                          )),
    is_semantic_auto_link BOOLEAN          NOT NULL DEFAULT FALSE,
    status                TEXT             NOT NULL DEFAULT 'active'
                          CHECK (status IN ('active', 'suppressed')),
    evidence              JSONB            NOT NULL DEFAULT '{}'::jsonb,
    assigned_by           TEXT             NOT NULL DEFAULT '',
    reviewed_by           TEXT             NULL,
    reviewed_at           TIMESTAMPTZ      NULL,
    created_at            TIMESTAMPTZ      NOT NULL DEFAULT NOW(),
    updated_at            TIMESTAMPTZ      NOT NULL DEFAULT NOW(),
    CONSTRAINT uq_kb_topic_artifact_link
        UNIQUE (tenant_id, canonical_topic_id, artifact_type, artifact_id)
);

CREATE INDEX IF NOT EXISTS idx_kb_tal_topic_collection
    ON kb.topic_artifact_links (tenant_id, canonical_topic_id, artifact_type, relevance_score DESC, id DESC)
    WHERE status = 'active';

CREATE INDEX IF NOT EXISTS idx_kb_tal_artifact_lookup
    ON kb.topic_artifact_links (tenant_id, artifact_type, artifact_id, relevance_score DESC)
    WHERE status = 'active';

CREATE INDEX IF NOT EXISTS idx_kb_tal_input_record
    ON kb.topic_artifact_links (input_record_id, artifact_type)
    WHERE input_record_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_kb_tal_semantic_auto_link
    ON kb.topic_artifact_links (tenant_id, is_semantic_auto_link, updated_at DESC)
    WHERE is_semantic_auto_link = TRUE AND status = 'active';

-- 2. Materialized per-topic, per-artifact-type active counts for fast faceting
CREATE TABLE IF NOT EXISTS kb.topic_artifact_counts (
    tenant_id          TEXT        NOT NULL,
    canonical_topic_id TEXT        NOT NULL REFERENCES kb.ontology_term_headers(term_id) ON DELETE CASCADE,
    artifact_type      TEXT        NOT NULL,
    active_count       BIGINT      NOT NULL DEFAULT 0 CHECK (active_count >= 0),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (tenant_id, canonical_topic_id, artifact_type)
);

CREATE INDEX IF NOT EXISTS idx_kb_tac_tenant_topic
    ON kb.topic_artifact_counts (tenant_id, canonical_topic_id);

-- 3. Extend kb.ontology_topic_relations to seven relation families with weights, context, provenance, and status
ALTER TABLE kb.ontology_topic_relations
    ADD COLUMN IF NOT EXISTS relation_family TEXT             NOT NULL DEFAULT 'taxonomic',
    ADD COLUMN IF NOT EXISTS context_key     TEXT             NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS weight          DOUBLE PRECISION NOT NULL DEFAULT 1.0,
    ADD COLUMN IF NOT EXISTS confidence      DOUBLE PRECISION NOT NULL DEFAULT 1.0,
    ADD COLUMN IF NOT EXISTS source          TEXT             NOT NULL DEFAULT 'manual',
    ADD COLUMN IF NOT EXISTS status          TEXT             NOT NULL DEFAULT 'active',
    ADD COLUMN IF NOT EXISTS evidence        JSONB            NOT NULL DEFAULT '{}'::jsonb,
    ADD COLUMN IF NOT EXISTS computed_at     TIMESTAMPTZ      NULL,
    ADD COLUMN IF NOT EXISTS expires_at      TIMESTAMPTZ      NULL,
    ADD COLUMN IF NOT EXISTS reviewed_by     TEXT             NULL,
    ADD COLUMN IF NOT EXISTS reviewed_at     TIMESTAMPTZ      NULL,
    ADD COLUMN IF NOT EXISTS updated_at      TIMESTAMPTZ      NOT NULL DEFAULT NOW();

ALTER TABLE kb.ontology_topic_relations
    DROP CONSTRAINT IF EXISTS ontology_topic_relations_relation_kind_check;

ALTER TABLE kb.ontology_topic_relations
    ADD CONSTRAINT ontology_topic_relations_relation_kind_check
    CHECK (relation_kind IN (
        'broader', 'narrower',
        'prerequisite_of', 'depends_on',
        'causes', 'caused_by',
        'part_of', 'has_part',
        'governs', 'governed_by',
        'supersedes', 'superseded_by',
        'contradicts', 'related',
        'next_step', 'previous_step', 'alternative_to', 'fallback_for',
        'shared_keywords',
        'semantically_similar',
        'co_occurs_with',
        'co_viewed_with', 'followed_by_view'
    ));

ALTER TABLE kb.ontology_topic_relations
    DROP CONSTRAINT IF EXISTS ontology_topic_relations_family_check;

ALTER TABLE kb.ontology_topic_relations
    ADD CONSTRAINT ontology_topic_relations_family_check
    CHECK (relation_family IN (
        'taxonomic', 'logical', 'workflow', 'lexical', 'semantic', 'co_occurrence', 'behavioral'
    ));

ALTER TABLE kb.ontology_topic_relations
    DROP CONSTRAINT IF EXISTS ontology_topic_relations_source_check;

ALTER TABLE kb.ontology_topic_relations
    ADD CONSTRAINT ontology_topic_relations_source_check
    CHECK (source IN (
        'manual', 'llm', 'import',
        'computed_keyword', 'computed_embedding', 'computed_cooccurrence', 'computed_behavioral'
    ));

ALTER TABLE kb.ontology_topic_relations
    DROP CONSTRAINT IF EXISTS ontology_topic_relations_status_check;

ALTER TABLE kb.ontology_topic_relations
    ADD CONSTRAINT ontology_topic_relations_status_check
    CHECK (status IN ('active', 'proposed', 'suppressed'));

ALTER TABLE kb.ontology_topic_relations
    DROP CONSTRAINT IF EXISTS ontology_topic_relations_weight_check;

ALTER TABLE kb.ontology_topic_relations
    ADD CONSTRAINT ontology_topic_relations_weight_check
    CHECK (weight >= 0.0 AND weight <= 1.0 AND confidence >= 0.0 AND confidence <= 1.0);

ALTER TABLE kb.ontology_topic_relations
    DROP CONSTRAINT IF EXISTS ontology_topic_relations_symmetric_order_check;

ALTER TABLE kb.ontology_topic_relations
    ADD CONSTRAINT ontology_topic_relations_symmetric_order_check
    CHECK (
        relation_kind NOT IN (
            'related', 'contradicts', 'alternative_to',
            'shared_keywords', 'semantically_similar', 'co_occurs_with', 'co_viewed_with'
        )
        OR subject_term_id < object_term_id
    );

DROP INDEX IF EXISTS kb.uq_kb_ontology_topic_relations_edge;

CREATE UNIQUE INDEX IF NOT EXISTS uq_kb_ontology_topic_relations_edge
    ON kb.ontology_topic_relations (tenant_id, subject_term_id, relation_kind, object_term_id, context_key);

CREATE INDEX IF NOT EXISTS idx_kb_otr_subject_active
    ON kb.ontology_topic_relations (tenant_id, subject_term_id, relation_family, weight DESC)
    WHERE status = 'active';

CREATE INDEX IF NOT EXISTS idx_kb_otr_object_active
    ON kb.ontology_topic_relations (tenant_id, object_term_id, relation_family, weight DESC)
    WHERE status = 'active';

-- +goose Down
DROP INDEX IF EXISTS kb.idx_kb_otr_object_active;
DROP INDEX IF EXISTS kb.idx_kb_otr_subject_active;
DROP INDEX IF EXISTS kb.uq_kb_ontology_topic_relations_edge;

DELETE FROM kb.ontology_topic_relations
WHERE relation_kind NOT IN ('broader', 'narrower');

CREATE UNIQUE INDEX IF NOT EXISTS uq_kb_ontology_topic_relations_edge
    ON kb.ontology_topic_relations (tenant_id, subject_term_id, relation_kind, object_term_id);

ALTER TABLE kb.ontology_topic_relations
    DROP CONSTRAINT IF EXISTS ontology_topic_relations_symmetric_order_check,
    DROP CONSTRAINT IF EXISTS ontology_topic_relations_weight_check,
    DROP CONSTRAINT IF EXISTS ontology_topic_relations_status_check,
    DROP CONSTRAINT IF EXISTS ontology_topic_relations_source_check,
    DROP CONSTRAINT IF EXISTS ontology_topic_relations_family_check,
    DROP CONSTRAINT IF EXISTS ontology_topic_relations_relation_kind_check;

ALTER TABLE kb.ontology_topic_relations
    ADD CONSTRAINT ontology_topic_relations_relation_kind_check
    CHECK (relation_kind IN ('broader', 'narrower'));

ALTER TABLE kb.ontology_topic_relations
    DROP COLUMN IF EXISTS updated_at,
    DROP COLUMN IF EXISTS reviewed_at,
    DROP COLUMN IF EXISTS reviewed_by,
    DROP COLUMN IF EXISTS expires_at,
    DROP COLUMN IF EXISTS computed_at,
    DROP COLUMN IF EXISTS evidence,
    DROP COLUMN IF EXISTS status,
    DROP COLUMN IF EXISTS source,
    DROP COLUMN IF EXISTS confidence,
    DROP COLUMN IF EXISTS weight,
    DROP COLUMN IF EXISTS context_key,
    DROP COLUMN IF EXISTS relation_family;

DROP INDEX IF EXISTS kb.idx_kb_tac_tenant_topic;
DROP TABLE IF EXISTS kb.topic_artifact_counts;

DROP INDEX IF EXISTS kb.idx_kb_tal_semantic_auto_link;
DROP INDEX IF EXISTS kb.idx_kb_tal_input_record;
DROP INDEX IF EXISTS kb.idx_kb_tal_artifact_lookup;
DROP INDEX IF EXISTS kb.idx_kb_tal_topic_collection;
DROP TABLE IF EXISTS kb.topic_artifact_links;

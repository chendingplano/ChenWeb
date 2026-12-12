-- +goose Up
CREATE TABLE IF NOT EXISTS kb.ontology_feature_statuses (
    tenant_id   TEXT        NOT NULL DEFAULT 'default',
    code        TEXT        NOT NULL,
    label       TEXT        NOT NULL,
    description TEXT        NOT NULL DEFAULT '',
    phase_group TEXT        NOT NULL DEFAULT 'ideation',
    is_system   BOOLEAN     NOT NULL DEFAULT FALSE,
    is_terminal BOOLEAN     NOT NULL DEFAULT FALSE,
    sort_order  INTEGER     NOT NULL DEFAULT 100,
    color       TEXT        NOT NULL DEFAULT '',
    created_by  TEXT        NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (tenant_id, code)
);

INSERT INTO kb.ontology_feature_statuses
    (tenant_id, code, label, description, phase_group, is_system, is_terminal, sort_order, color, created_by)
VALUES
    ('default', 'proposal',   'Proposal',     'Initial idea captured; under exploration or drafting.', 'ideation', TRUE, FALSE, 10, '#64748b', 'system'),
    ('default', 'review',     'Review',       'Under technical, product, or architectural review.',    'planning', TRUE, FALSE, 20, '#3b82f6', 'system'),
    ('default', 'approve',    'Approved',     'Approved for implementation; ready to schedule/spec.',  'planning', TRUE, FALSE, 30, '#8b5cf6', 'system'),
    ('default', 'implement',  'Implementing', 'Actively being built (code, migrations, UI).',          'delivery', TRUE, FALSE, 40, '#f59e0b', 'system'),
    ('default', 'test',       'Testing',      'Implemented; undergoing QA, staging, or evaluation.',   'delivery', TRUE, FALSE, 50, '#06b6d4', 'system'),
    ('default', 'production', 'Production',   'Live and available in production.',                     'live',     TRUE, FALSE, 60, '#10b981', 'system'),
    ('default', 'abandon',    'Abandoned',    'Dropped, rejected, or superseded; no further work.',    'closed',   TRUE, TRUE,  70, '#ef4444', 'system')
ON CONFLICT (tenant_id, code) DO NOTHING;

CREATE TABLE IF NOT EXISTS kb.ontology_feature_types (
    tenant_id   TEXT        NOT NULL DEFAULT 'default',
    code        TEXT        NOT NULL,
    label       TEXT        NOT NULL,
    description TEXT        NOT NULL DEFAULT '',
    is_system   BOOLEAN     NOT NULL DEFAULT FALSE,
    sort_order  INTEGER     NOT NULL DEFAULT 100,
    created_by  TEXT        NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (tenant_id, code)
);

INSERT INTO kb.ontology_feature_types
    (tenant_id, code, label, description, is_system, sort_order, created_by)
VALUES
    ('default', 'general',        'General',         'General system capability.',                 TRUE, 10,  'system'),
    ('default', 'core_platform',  'Core Platform',   'Core backend and platform infrastructure.',  TRUE, 20,  'system'),
    ('default', 'ui_ux',          'UI / UX',         'User interface and user experience.',        TRUE, 30,  'system'),
    ('default', 'data_pipeline',  'Data Pipeline',   'Document processing, ingestion, indexing.',  TRUE, 40,  'system'),
    ('default', 'ai_agent',       'AI / Agent',      'Agent workflows, skills, tools, LLM flows.', TRUE, 50,  'system'),
    ('default', 'ontology',       'Ontology',        'Ontology objects, relations, knowledge graph.', TRUE, 60, 'system'),
    ('default', 'integration',    'Integration',     'External service and API integrations.',     TRUE, 70,  'system'),
    ('default', 'security_auth',  'Security & Auth', 'Identity, permissions, and security.',       TRUE, 80,  'system'),
    ('default', 'observability',  'Observability',   'Telemetry, logging, monitoring, alerts.',    TRUE, 90,  'system'),
    ('default', 'developer_tool', 'Developer Tool',  'CLI tools, build workflows, dev utilities.', TRUE, 100, 'system')
ON CONFLICT (tenant_id, code) DO NOTHING;

CREATE TABLE IF NOT EXISTS kb.ontology_feature_subtypes (
    tenant_id   TEXT        NOT NULL DEFAULT 'default',
    type_code   TEXT        NOT NULL,
    code        TEXT        NOT NULL,
    label       TEXT        NOT NULL,
    description TEXT        NOT NULL DEFAULT '',
    is_system   BOOLEAN     NOT NULL DEFAULT FALSE,
    sort_order  INTEGER     NOT NULL DEFAULT 100,
    created_by  TEXT        NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (tenant_id, type_code, code),
    FOREIGN KEY (tenant_id, type_code) REFERENCES kb.ontology_feature_types(tenant_id, code) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS kb.ontology_features (
    id                BIGSERIAL   PRIMARY KEY,
    tenant_id         TEXT        NOT NULL DEFAULT 'default',
    feature_id        TEXT        NOT NULL,
    name              TEXT        NOT NULL,
    summary           TEXT        NOT NULL DEFAULT '',
    description       TEXT        NOT NULL DEFAULT '',
    keywords          JSONB       NOT NULL DEFAULT '[]'::jsonb,
    feature_type      TEXT        NOT NULL DEFAULT 'general',
    feature_subtype   TEXT        NOT NULL DEFAULT '',
    status            TEXT        NOT NULL DEFAULT 'proposal',
    status_reason     TEXT        NOT NULL DEFAULT '',
    priority          TEXT        NOT NULL DEFAULT '',
    target_apps       JSONB       NOT NULL DEFAULT '[]'::jsonb,
    parent_feature_id TEXT,
    creator_id        TEXT        NOT NULL DEFAULT '',
    owner_id          TEXT        NOT NULL DEFAULT '',
    source_type       TEXT        NOT NULL DEFAULT '',
    source_detail     TEXT        NOT NULL DEFAULT '',
    source_ref        TEXT        NOT NULL DEFAULT '',
    links             JSONB       NOT NULL DEFAULT '[]'::jsonb,
    metadata          JSONB       NOT NULL DEFAULT '{}'::jsonb,
    updated_by        TEXT        NOT NULL DEFAULT '',
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at        TIMESTAMPTZ,
    UNIQUE (tenant_id, feature_id)
);

CREATE INDEX IF NOT EXISTS idx_ontology_features_tenant_status
    ON kb.ontology_features (tenant_id, status) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_ontology_features_tenant_type
    ON kb.ontology_features (tenant_id, feature_type, feature_subtype) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_ontology_features_tenant_parent
    ON kb.ontology_features (tenant_id, parent_feature_id) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_ontology_features_tenant_updated
    ON kb.ontology_features (tenant_id, updated_at DESC) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_ontology_features_keywords_gin
    ON kb.ontology_features USING GIN (keywords);
CREATE INDEX IF NOT EXISTS idx_ontology_features_target_apps_gin
    ON kb.ontology_features USING GIN (target_apps);
CREATE INDEX IF NOT EXISTS idx_ontology_features_fts
    ON kb.ontology_features USING GIN (
        to_tsvector('simple', coalesce(feature_id, '') || ' ' || coalesce(name, '') || ' ' || coalesce(summary, '') || ' ' || coalesce(description, '') || ' ' || coalesce(source_detail, ''))
    );

CREATE TABLE IF NOT EXISTS kb.ontology_feature_documents (
    id         BIGSERIAL   PRIMARY KEY,
    tenant_id  TEXT        NOT NULL DEFAULT 'default',
    feature_id TEXT        NOT NULL,
    doc_kind   TEXT        NOT NULL DEFAULT 'agent_doc',
    doc_ref    TEXT        NOT NULL,
    doc_role   TEXT        NOT NULL DEFAULT 'reference',
    notes      TEXT        NOT NULL DEFAULT '',
    created_by TEXT        NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (tenant_id, feature_id, doc_kind, doc_ref),
    FOREIGN KEY (tenant_id, feature_id) REFERENCES kb.ontology_features(tenant_id, feature_id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_ontology_feature_docs_lookup
    ON kb.ontology_feature_documents (tenant_id, doc_kind, doc_ref);

CREATE TABLE IF NOT EXISTS kb.ontology_feature_modules (
    id            BIGSERIAL   PRIMARY KEY,
    tenant_id     TEXT        NOT NULL DEFAULT 'default',
    feature_id    TEXT        NOT NULL,
    module_id     TEXT        NOT NULL,
    relation_role TEXT        NOT NULL DEFAULT 'uses',
    notes         TEXT        NOT NULL DEFAULT '',
    created_by    TEXT        NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (tenant_id, feature_id, module_id),
    FOREIGN KEY (tenant_id, feature_id) REFERENCES kb.ontology_features(tenant_id, feature_id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_ontology_feature_modules_lookup
    ON kb.ontology_feature_modules (tenant_id, module_id);

CREATE TABLE IF NOT EXISTS kb.ontology_feature_relations (
    id                BIGSERIAL   PRIMARY KEY,
    tenant_id         TEXT        NOT NULL DEFAULT 'default',
    source_feature_id TEXT        NOT NULL,
    target_feature_id TEXT        NOT NULL,
    relation_type     TEXT        NOT NULL,
    notes             TEXT        NOT NULL DEFAULT '',
    created_by        TEXT        NOT NULL DEFAULT '',
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (tenant_id, source_feature_id, target_feature_id, relation_type),
    CHECK (source_feature_id <> target_feature_id),
    FOREIGN KEY (tenant_id, source_feature_id) REFERENCES kb.ontology_features(tenant_id, feature_id) ON DELETE CASCADE,
    FOREIGN KEY (tenant_id, target_feature_id) REFERENCES kb.ontology_features(tenant_id, feature_id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_ontology_feature_relations_source
    ON kb.ontology_feature_relations (tenant_id, source_feature_id);
CREATE INDEX IF NOT EXISTS idx_ontology_feature_relations_target
    ON kb.ontology_feature_relations (tenant_id, target_feature_id);

CREATE TABLE IF NOT EXISTS kb.ontology_feature_history (
    id           BIGSERIAL   PRIMARY KEY,
    tenant_id    TEXT        NOT NULL DEFAULT 'default',
    feature_id   TEXT        NOT NULL,
    event_type   TEXT        NOT NULL,
    actor_id     TEXT        NOT NULL DEFAULT '',
    actor_source TEXT        NOT NULL DEFAULT 'api',
    old_values   JSONB       NOT NULL DEFAULT '{}'::jsonb,
    new_values   JSONB       NOT NULL DEFAULT '{}'::jsonb,
    reason       TEXT        NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_ontology_feature_history_feature
    ON kb.ontology_feature_history (tenant_id, feature_id, created_at DESC);

-- +goose Down
DROP INDEX IF EXISTS kb.idx_ontology_feature_history_feature;
DROP TABLE IF EXISTS kb.ontology_feature_history;

DROP INDEX IF EXISTS kb.idx_ontology_feature_relations_target;
DROP INDEX IF EXISTS kb.idx_ontology_feature_relations_source;
DROP TABLE IF EXISTS kb.ontology_feature_relations;

DROP INDEX IF EXISTS kb.idx_ontology_feature_modules_lookup;
DROP TABLE IF EXISTS kb.ontology_feature_modules;

DROP INDEX IF EXISTS kb.idx_ontology_feature_docs_lookup;
DROP TABLE IF EXISTS kb.ontology_feature_documents;

DROP INDEX IF EXISTS kb.idx_ontology_features_fts;
DROP INDEX IF EXISTS kb.idx_ontology_features_target_apps_gin;
DROP INDEX IF EXISTS kb.idx_ontology_features_keywords_gin;
DROP INDEX IF EXISTS kb.idx_ontology_features_tenant_updated;
DROP INDEX IF EXISTS kb.idx_ontology_features_tenant_parent;
DROP INDEX IF EXISTS kb.idx_ontology_features_tenant_type;
DROP INDEX IF EXISTS kb.idx_ontology_features_tenant_status;
DROP TABLE IF EXISTS kb.ontology_features;

DROP TABLE IF EXISTS kb.ontology_feature_subtypes;
DROP TABLE IF EXISTS kb.ontology_feature_types;
DROP TABLE IF EXISTS kb.ontology_feature_statuses;

-- +goose Up
CREATE TABLE IF NOT EXISTS kb.harness_provider_state (
    harness_name TEXT PRIMARY KEY CHECK (harness_name IN ('claude-code', 'codex')),
    initialized BOOLEAN NOT NULL DEFAULT FALSE,
    sync_status TEXT NOT NULL DEFAULT 'pending',
    sync_error TEXT NOT NULL DEFAULT '',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE TABLE IF NOT EXISTS kb.harness_providers (
    id BIGSERIAL PRIMARY KEY,
    harness_name TEXT NOT NULL CHECK (harness_name IN ('claude-code', 'codex')),
    provider_id TEXT NOT NULL,
    display_name TEXT NOT NULL,
    api TEXT NOT NULL,
    enabled BOOLEAN NOT NULL DEFAULT FALSE,
    last_check JSONB,
    sort_order INTEGER NOT NULL DEFAULT 0,
    updated_by TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (harness_name, provider_id)
);
CREATE TABLE IF NOT EXISTS kb.harness_provider_plans (
    id BIGSERIAL PRIMARY KEY,
    provider_pk BIGINT NOT NULL REFERENCES kb.harness_providers(id) ON DELETE CASCADE,
    plan_id TEXT NOT NULL,
    label TEXT NOT NULL,
    billing TEXT NOT NULL CHECK (billing IN ('subscription', 'pay-as-you-go')),
    base_url TEXT NOT NULL,
    key_name TEXT NOT NULL,
    extra_env JSONB NOT NULL DEFAULT '{}'::jsonb,
    priority DOUBLE PRECISION,
    model_aliases JSONB,
    sort_order INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (provider_pk, plan_id)
);
CREATE TABLE IF NOT EXISTS kb.harness_provider_models (
    id BIGSERIAL PRIMARY KEY,
    provider_pk BIGINT NOT NULL REFERENCES kb.harness_providers(id) ON DELETE CASCADE,
    alias TEXT NOT NULL,
    display_name TEXT NOT NULL,
    model_id TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    context_window BIGINT,
    tier_mapping JSONB,
    reasoning_levels JSONB,
    sort_order INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (provider_pk, alias)
);
-- Seed editable placeholders. Upstream model IDs come from operator configuration,
-- imported from a running gateway on first connect, rather than code defaults.
INSERT INTO kb.harness_providers (harness_name, provider_id, display_name, api, sort_order, updated_by)
SELECT h.name, p.id, p.label, h.api, p.n, 'seed'
FROM (VALUES ('claude-code', 'anthropic-messages'), ('codex', 'responses')) AS h(name, api)
CROSS JOIN (VALUES ('deepseek','DeepSeek',0), ('qwen','Qwen',1), ('kimi','Kimi',2), ('zai','Z.ai',3)) AS p(id,label,n)
ON CONFLICT (harness_name, provider_id) DO NOTHING;
INSERT INTO kb.harness_provider_state (harness_name) VALUES ('claude-code'), ('codex') ON CONFLICT DO NOTHING;

INSERT INTO kb.page_config(page_key,entry_key,language,content,entry_desc,access_role,created_by,updated_by)
SELECT 'development','sysadmin-llm-harness-providers',l.language,'{}'::jsonb,
 '/development => System Admin => LLM => Harness Providers','["admin"]'::jsonb,'migration-20261128000001','migration-20261128000001'
FROM (VALUES ('en'),('zh-cn')) AS l(language)
ON CONFLICT(page_key,entry_key,language) DO NOTHING;

-- +goose Down
DELETE FROM kb.page_config WHERE page_key='development' AND entry_key='sysadmin-llm-harness-providers' AND created_by='migration-20261128000001';
DROP TABLE IF EXISTS kb.harness_provider_models;
DROP TABLE IF EXISTS kb.harness_provider_plans;
DROP TABLE IF EXISTS kb.harness_providers;
DROP TABLE IF EXISTS kb.harness_provider_state;

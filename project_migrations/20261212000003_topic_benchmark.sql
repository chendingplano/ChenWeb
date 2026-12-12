-- +goose Up
CREATE SCHEMA IF NOT EXISTS testbed;
CREATE TABLE IF NOT EXISTS testbed.topic_benchmark_runs (
    run_id text PRIMARY KEY,
    input_record_id bigint NOT NULL REFERENCES kb.inputs(id) ON DELETE CASCADE,
    skill_name text NOT NULL,
    skill_version text NOT NULL,
    model_name text NOT NULL,
    source_sha256 text NOT NULL,
    topics jsonb NOT NULL CHECK (jsonb_typeof(topics) = 'array' AND jsonb_array_length(topics) > 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (input_record_id, skill_version, model_name, source_sha256)
);

INSERT INTO kb.page_config (page_key, entry_key, language, access_role, accessible, enabled)
VALUES ('development','sysadmin-llm-topics-gold','en','["admin","root"]',true,true),
       ('development','sysadmin-llm-topics-gold','zh-cn','["admin","root"]',true,true)
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM kb.page_config WHERE page_key='development' AND entry_key='sysadmin-llm-topics-gold'
    AND language IN ('en','zh-cn');
DROP TABLE IF EXISTS testbed.topic_benchmark_runs;

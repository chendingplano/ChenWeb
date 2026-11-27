-- +goose Up
-- openspec knowledge-store-naming: one name per thing for knowledge stores. Plural table name,
-- no ks_ prefix on store fields, store references named after the store table, and no copy of
-- the store description on each document. The view kb.knowledge_store keeps the old names for
-- one release so a missed query keeps working; application code does not use it.
ALTER TABLE kb.knowledge_store RENAME TO knowledge_stores;
ALTER TABLE kb.knowledge_stores RENAME COLUMN ks_type TO store_type;
ALTER TABLE kb.knowledge_stores RENAME COLUMN ks_name TO name;
ALTER TABLE kb.knowledge_stores RENAME COLUMN ks_desc TO description;
ALTER TABLE kb.knowledge_stores RENAME COLUMN ks_sync_mode TO sync_mode;
ALTER TABLE kb.knowledge_stores RENAME COLUMN ks_sources TO sources;

ALTER TABLE kb.inputs RENAME COLUMN ks_store_id TO home_knowledge_store_id;
ALTER TABLE kb.inputs DROP COLUMN IF EXISTS ks_desc;
ALTER TABLE kb.pipeline_bindings RENAME COLUMN ks_store_id TO knowledge_store_id;
ALTER TABLE kb.doc_facets RENAME COLUMN ks_store_id TO knowledge_store_id;

ALTER INDEX IF EXISTS kb.idx_kb_inputs_ks_store_id RENAME TO idx_kb_inputs_home_knowledge_store_id;
ALTER INDEX IF EXISTS kb.idx_kb_doc_facets_ks_store_id RENAME TO idx_kb_doc_facets_knowledge_store_id;

-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'fk_kb_inputs_ks_store_id'
               AND conrelid = 'kb.inputs'::regclass) THEN
        ALTER TABLE kb.inputs RENAME CONSTRAINT fk_kb_inputs_ks_store_id
            TO fk_kb_inputs_home_knowledge_store_id;
    END IF;
    IF EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'pipeline_bindings_ks_store_id_fkey'
               AND conrelid = 'kb.pipeline_bindings'::regclass) THEN
        ALTER TABLE kb.pipeline_bindings RENAME CONSTRAINT pipeline_bindings_ks_store_id_fkey
            TO pipeline_bindings_knowledge_store_id_fkey;
    END IF;
END
$$;
-- +goose StatementEnd

CREATE OR REPLACE VIEW kb.knowledge_store AS
SELECT id, tenant_id, store_type AS ks_type, name AS ks_name, description AS ks_desc,
       sync_mode AS ks_sync_mode, sources AS ks_sources, status, notes, error_msg,
       public_info, private_info, create_time, modify_time
FROM kb.knowledge_stores;

COMMENT ON VIEW kb.knowledge_store IS
    'Compatibility view (openspec knowledge-store-naming): kb.knowledge_stores under its old '
    'table and column names, kept for one release. Do not use in application code.';

-- +goose Down
DROP VIEW IF EXISTS kb.knowledge_store;

-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'pipeline_bindings_knowledge_store_id_fkey'
               AND conrelid = 'kb.pipeline_bindings'::regclass) THEN
        ALTER TABLE kb.pipeline_bindings RENAME CONSTRAINT pipeline_bindings_knowledge_store_id_fkey
            TO pipeline_bindings_ks_store_id_fkey;
    END IF;
    IF EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'fk_kb_inputs_home_knowledge_store_id'
               AND conrelid = 'kb.inputs'::regclass) THEN
        ALTER TABLE kb.inputs RENAME CONSTRAINT fk_kb_inputs_home_knowledge_store_id
            TO fk_kb_inputs_ks_store_id;
    END IF;
END
$$;
-- +goose StatementEnd

ALTER INDEX IF EXISTS kb.idx_kb_doc_facets_knowledge_store_id RENAME TO idx_kb_doc_facets_ks_store_id;
ALTER INDEX IF EXISTS kb.idx_kb_inputs_home_knowledge_store_id RENAME TO idx_kb_inputs_ks_store_id;

ALTER TABLE kb.doc_facets RENAME COLUMN knowledge_store_id TO ks_store_id;
ALTER TABLE kb.pipeline_bindings RENAME COLUMN knowledge_store_id TO ks_store_id;
ALTER TABLE kb.inputs ADD COLUMN IF NOT EXISTS ks_desc TEXT;
ALTER TABLE kb.inputs RENAME COLUMN home_knowledge_store_id TO ks_store_id;

ALTER TABLE kb.knowledge_stores RENAME COLUMN sources TO ks_sources;
ALTER TABLE kb.knowledge_stores RENAME COLUMN sync_mode TO ks_sync_mode;
ALTER TABLE kb.knowledge_stores RENAME COLUMN description TO ks_desc;
ALTER TABLE kb.knowledge_stores RENAME COLUMN name TO ks_name;
ALTER TABLE kb.knowledge_stores RENAME COLUMN store_type TO ks_type;
ALTER TABLE kb.knowledge_stores RENAME TO knowledge_store;

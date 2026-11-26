-- +goose Up
-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1
        FROM pg_constraint
        WHERE conname = 'fk_kb_inputs_ks_store_id'
          AND conrelid = 'kb.inputs'::regclass
    ) THEN
        ALTER TABLE kb.inputs
            ADD CONSTRAINT fk_kb_inputs_ks_store_id
            FOREIGN KEY (ks_store_id) REFERENCES kb.knowledge_store (id) ON DELETE RESTRICT;
    END IF;
END
$$;
-- +goose StatementEnd

CREATE INDEX IF NOT EXISTS idx_kb_inputs_ks_store_id
    ON kb.inputs (ks_store_id);

-- +goose Down
DROP INDEX IF EXISTS kb.idx_kb_inputs_ks_store_id;

ALTER TABLE IF EXISTS kb.inputs
    DROP CONSTRAINT IF EXISTS fk_kb_inputs_ks_store_id;

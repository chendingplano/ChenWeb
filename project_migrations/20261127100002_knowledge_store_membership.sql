-- +goose Up
-- openspec knowledge-store-membership: a document can belong to several knowledge stores.
-- kb.inputs.home_knowledge_store_id stays the store that decides processing; this table lists
-- every store of a document. A trigger keeps the home store a member, because several code
-- paths (Go and Python) insert documents.
CREATE TABLE IF NOT EXISTS kb.knowledge_store_inputs (
    knowledge_store_id BIGINT      NOT NULL REFERENCES kb.knowledge_stores(id) ON DELETE CASCADE,
    input_id           BIGINT      NOT NULL REFERENCES kb.inputs(id) ON DELETE CASCADE,
    added_by           TEXT,
    added_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (knowledge_store_id, input_id)
);

CREATE INDEX IF NOT EXISTS idx_kb_knowledge_store_inputs_input_id
    ON kb.knowledge_store_inputs (input_id);

-- subject: what the store is about, one per store. access_role: role keys allowed to use the
-- store; NULL until the server fills it from [system].access_roles at start, [] means no one.
ALTER TABLE kb.knowledge_stores
    ADD COLUMN IF NOT EXISTS subject TEXT,
    ADD COLUMN IF NOT EXISTS access_role JSONB;

CREATE INDEX IF NOT EXISTS idx_kb_knowledge_stores_subject
    ON kb.knowledge_stores (lower(btrim(subject))) WHERE subject IS NOT NULL;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION kb.add_home_knowledge_store_membership() RETURNS trigger AS $$
BEGIN
    IF NEW.home_knowledge_store_id IS NOT NULL THEN
        INSERT INTO kb.knowledge_store_inputs (knowledge_store_id, input_id, added_by)
        VALUES (NEW.home_knowledge_store_id, NEW.id, NEW.user_id)
        ON CONFLICT DO NOTHING;
    END IF;
    RETURN NULL;
END
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

DROP TRIGGER IF EXISTS trg_kb_inputs_home_knowledge_store_membership ON kb.inputs;
CREATE TRIGGER trg_kb_inputs_home_knowledge_store_membership
    AFTER INSERT OR UPDATE OF home_knowledge_store_id ON kb.inputs
    FOR EACH ROW EXECUTE FUNCTION kb.add_home_knowledge_store_membership();

-- Every document is a member of its home store.
INSERT INTO kb.knowledge_store_inputs (knowledge_store_id, input_id, added_by, added_at)
SELECT home_knowledge_store_id, id, user_id, create_time
FROM kb.inputs
WHERE home_knowledge_store_id IS NOT NULL
ON CONFLICT DO NOTHING;

-- A document stamped as a duplicate leaves its original a member of the duplicate's home
-- store, so that store's searches find the original. The duplicate records stay.
INSERT INTO kb.knowledge_store_inputs (knowledge_store_id, input_id, added_by, added_at)
SELECT DISTINCT d.home_knowledge_store_id, o.id, d.user_id, d.create_time
FROM kb.inputs d
CROSS JOIN LATERAL jsonb_path_query(COALESCE(d.status, '[]'::jsonb), 'lax $.**.dup_rcd_id') AS dup(v)
JOIN kb.inputs o ON (dup.v #>> '{}') ~ '^[0-9]+$' AND o.id = (dup.v #>> '{}')::bigint
WHERE d.home_knowledge_store_id IS NOT NULL
ON CONFLICT DO NOTHING;

-- A grant for one document now names the document in any of its stores, not only its home.
ALTER TABLE kb.agentic_knowledge_grants DROP CONSTRAINT IF EXISTS agentic_grant_document_store_fk;
ALTER TABLE kb.agentic_knowledge_grants
    ADD CONSTRAINT agentic_grant_document_store_fk
    FOREIGN KEY (knowledge_store_id, document_id)
    REFERENCES kb.knowledge_store_inputs (knowledge_store_id, input_id) ON DELETE CASCADE;
DROP INDEX IF EXISTS kb.uq_kb_inputs_id_store;

-- +goose Down
ALTER TABLE kb.agentic_knowledge_grants DROP CONSTRAINT IF EXISTS agentic_grant_document_store_fk;
CREATE UNIQUE INDEX IF NOT EXISTS uq_kb_inputs_id_store ON kb.inputs (id, home_knowledge_store_id);
DELETE FROM kb.agentic_knowledge_grants g
WHERE g.document_id IS NOT NULL
  AND NOT EXISTS (SELECT 1 FROM kb.inputs i
                  WHERE i.id = g.document_id AND i.home_knowledge_store_id = g.knowledge_store_id);
ALTER TABLE kb.agentic_knowledge_grants
    ADD CONSTRAINT agentic_grant_document_store_fk
    FOREIGN KEY (document_id, knowledge_store_id) REFERENCES kb.inputs (id, home_knowledge_store_id);

DROP TRIGGER IF EXISTS trg_kb_inputs_home_knowledge_store_membership ON kb.inputs;
DROP FUNCTION IF EXISTS kb.add_home_knowledge_store_membership();
DROP INDEX IF EXISTS kb.idx_kb_knowledge_stores_subject;
ALTER TABLE kb.knowledge_stores
    DROP COLUMN IF EXISTS access_role,
    DROP COLUMN IF EXISTS subject;
DROP TABLE IF EXISTS kb.knowledge_store_inputs;

-- +goose Up
ALTER TABLE kb.topics
    ADD COLUMN topic_label text NOT NULL DEFAULT '',
    ADD COLUMN topic_label_en text NOT NULL DEFAULT '',
    ADD COLUMN topic_lang text NOT NULL DEFAULT '',
    ADD COLUMN resolution_candidates jsonb NOT NULL DEFAULT '[]',
    ADD COLUMN resolution_state text GENERATED ALWAYS AS (
        CASE WHEN canonical_topic_id IS NOT NULL THEN 'linked'
             WHEN reviewed_at IS NOT NULL THEN 'reviewed_unlinked'
             WHEN match_method = 'ambiguous' THEN 'ambiguous'
             WHEN topic_label = '' THEN 'needs_label'
             ELSE 'needs_review' END
    ) STORED;

-- Only adopt unowned, unreviewed legacy evidence. Never infer a subject from a sentence.
UPDATE kb.topics t SET tenant_id = ks.tenant_id
FROM kb.inputs i JOIN kb.knowledge_stores ks ON ks.id = i.home_knowledge_store_id
WHERE i.id = t.input_record_id AND t.tenant_id = '' AND btrim(ks.tenant_id) <> ''
  AND t.canonical_topic_id IS NULL AND t.reviewed_at IS NULL;

CREATE INDEX idx_topic_review ON kb.topics(tenant_id,resolution_state,id)
    WHERE canonical_topic_id IS NULL AND reviewed_at IS NULL;

CREATE TABLE kb.topic_assignment_reviews (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    input_record_id bigint NOT NULL REFERENCES kb.inputs(id) ON DELETE CASCADE,
    tenant_id text NOT NULL,
    evidence jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX idx_topic_review_history ON kb.topic_assignment_reviews(tenant_id,input_record_id);

-- +goose StatementBegin
CREATE FUNCTION kb.record_topic_assignment_review() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO kb.topic_assignment_reviews(input_record_id,tenant_id,evidence)
        VALUES(NEW.input_record_id, NEW.tenant_id, to_jsonb(NEW) - 'search_vector' - 'search_document');
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER topic_assignment_review AFTER UPDATE OF reviewed_at,canonical_topic_id ON kb.topics
    FOR EACH ROW WHEN (NEW.reviewed_at IS NOT NULL)
    EXECUTE FUNCTION kb.record_topic_assignment_review();
INSERT INTO kb.topic_assignment_reviews(input_record_id,tenant_id,evidence)
SELECT input_record_id, tenant_id, to_jsonb(t) - 'search_vector' - 'search_document'
FROM kb.topics t WHERE reviewed_at IS NOT NULL;

-- +goose Down
DROP TRIGGER topic_assignment_review ON kb.topics;
DROP FUNCTION kb.record_topic_assignment_review();
DROP TABLE kb.topic_assignment_reviews;
DROP INDEX kb.idx_topic_review;
ALTER TABLE kb.topics DROP COLUMN resolution_state, DROP COLUMN resolution_candidates,
    DROP COLUMN topic_lang, DROP COLUMN topic_label_en, DROP COLUMN topic_label;

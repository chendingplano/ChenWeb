-- +goose Up
-- Embeddings of keyword concepts and ontology terms, so the Product Review
-- "Resolve Ungrounded" search can match them by meaning (kb.object_nodes already
-- has its own embedding column). One vector per concept / per term, built from
-- all its labels; refreshed by cmd/grounding-embedding-backfill.
CREATE TABLE IF NOT EXISTS kb.grounding_embeddings (
    kind        TEXT        NOT NULL CHECK (kind IN ('concept', 'term')),
    ref_id      TEXT        NOT NULL,
    embed_text  TEXT        NOT NULL,
    embedding   vector(1024) NOT NULL,
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (kind, ref_id)
);

-- +goose Down
DROP TABLE IF EXISTS kb.grounding_embeddings;

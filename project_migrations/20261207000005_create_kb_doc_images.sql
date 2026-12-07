-- +goose Up
CREATE TABLE IF NOT EXISTS kb.doc_images (
    id                 BIGSERIAL    PRIMARY KEY,
    image_id           TEXT         NOT NULL UNIQUE,
    input_record_id    BIGINT       NOT NULL REFERENCES kb.inputs(id) ON DELETE CASCADE,
    image_seq_no       INTEGER      NOT NULL CHECK (image_seq_no > 0),
    relative_path      TEXT         NOT NULL,
    file_sha256        TEXT         NOT NULL,
    mime_type          TEXT         NOT NULL,
    file_size_bytes    BIGINT       NOT NULL,
    width              INTEGER,
    height             INTEGER,
    source_line_type   TEXT         NOT NULL,
    source_line_number INTEGER,
    page_number        INTEGER,
    page_bbox          JSONB,
    caption            TEXT         NOT NULL DEFAULT '',
    footnote           TEXT         NOT NULL DEFAULT '',
    image_type         TEXT         NOT NULL DEFAULT '',
    title              TEXT         NOT NULL DEFAULT '',
    description        TEXT         NOT NULL DEFAULT '',
    description_en     TEXT         NOT NULL DEFAULT '',
    visible_text       TEXT         NOT NULL DEFAULT '',
    dominant_colors    JSONB        NOT NULL DEFAULT '[]'::jsonb,
    keywords           JSONB        NOT NULL DEFAULT '[]'::jsonb,
    uncertainty_notes  TEXT         NOT NULL DEFAULT '',
    language           TEXT         NOT NULL DEFAULT '',
    vision_model       TEXT         NOT NULL DEFAULT '',
    prompt_ref         TEXT         NOT NULL DEFAULT '',
    analysis_status    TEXT         NOT NULL,
    analysis_error     TEXT         NOT NULL DEFAULT '',
    raw_response       JSONB,
    search_document    TEXT         NOT NULL DEFAULT '',
    search_vector      TSVECTOR     NOT NULL DEFAULT ''::tsvector,
    created_at         TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    CONSTRAINT uq_kb_doc_images_record_seq UNIQUE (input_record_id, image_seq_no)
);

CREATE INDEX IF NOT EXISTS idx_kb_doc_images_record_page
    ON kb.doc_images (input_record_id, page_number);

CREATE INDEX IF NOT EXISTS idx_kb_doc_images_record_path
    ON kb.doc_images (input_record_id, relative_path);

CREATE INDEX IF NOT EXISTS idx_kb_doc_images_image_type
    ON kb.doc_images (image_type);

CREATE INDEX IF NOT EXISTS idx_kb_doc_images_search_vector
    ON kb.doc_images USING GIN (search_vector);

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION kb.refresh_doc_image_search_columns()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
DECLARE
    kw_text TEXT := '';
BEGIN
    IF jsonb_typeof(NEW.keywords) = 'array' THEN
        SELECT COALESCE(string_agg(elem, ' '), '')
        INTO kw_text
        FROM jsonb_array_elements_text(NEW.keywords) AS elem;
    END IF;

    NEW.search_document := btrim(concat_ws(
        ' ',
        NULLIF(NEW.title, ''),
        NULLIF(NEW.caption, ''),
        NULLIF(NEW.description, ''),
        NULLIF(NEW.description_en, ''),
        NULLIF(NEW.visible_text, ''),
        NULLIF(kw_text, '')
    ));
    NEW.search_vector := to_tsvector('simple', COALESCE(NEW.search_document, ''));
    RETURN NEW;
END;
$$;
-- +goose StatementEnd

DROP TRIGGER IF EXISTS trg_refresh_doc_image_search_columns ON kb.doc_images;
CREATE TRIGGER trg_refresh_doc_image_search_columns
BEFORE INSERT OR UPDATE OF title, caption, description, description_en, visible_text, keywords
ON kb.doc_images
FOR EACH ROW EXECUTE FUNCTION kb.refresh_doc_image_search_columns();

CREATE TABLE IF NOT EXISTS kb.doc_image_objects (
    id              BIGSERIAL        PRIMARY KEY,
    doc_image_id    BIGINT           NOT NULL REFERENCES kb.doc_images(id) ON DELETE CASCADE,
    input_record_id BIGINT           NOT NULL REFERENCES kb.inputs(id) ON DELETE CASCADE,
    local_id        TEXT             NOT NULL,
    object_seq_no   INTEGER          NOT NULL CHECK (object_seq_no > 0),
    object_name     TEXT             NOT NULL,
    object_type     TEXT             NOT NULL DEFAULT '',
    description     TEXT             NOT NULL DEFAULT '',
    color           TEXT             NOT NULL DEFAULT '',
    attributes      JSONB            NOT NULL DEFAULT '{}'::jsonb,
    image_bbox      JSONB,
    confidence      DOUBLE PRECISION,
    created_at      TIMESTAMPTZ      NOT NULL DEFAULT NOW(),
    CONSTRAINT uq_kb_doc_image_objects_image_local UNIQUE (doc_image_id, local_id)
);

CREATE INDEX IF NOT EXISTS idx_kb_doc_image_objects_doc_image_id
    ON kb.doc_image_objects (doc_image_id);

CREATE INDEX IF NOT EXISTS idx_kb_doc_image_objects_input_record_id
    ON kb.doc_image_objects (input_record_id);

CREATE INDEX IF NOT EXISTS idx_kb_doc_image_objects_object_type
    ON kb.doc_image_objects (object_type);

CREATE INDEX IF NOT EXISTS idx_kb_doc_image_objects_object_name
    ON kb.doc_image_objects (object_name);

CREATE TABLE IF NOT EXISTS kb.doc_image_object_relations (
    id               BIGSERIAL        PRIMARY KEY,
    doc_image_id     BIGINT           NOT NULL REFERENCES kb.doc_images(id) ON DELETE CASCADE,
    input_record_id  BIGINT           NOT NULL REFERENCES kb.inputs(id) ON DELETE CASCADE,
    source_object_id BIGINT           NOT NULL REFERENCES kb.doc_image_objects(id) ON DELETE CASCADE,
    target_object_id BIGINT           NOT NULL REFERENCES kb.doc_image_objects(id) ON DELETE CASCADE,
    relation_type    TEXT             NOT NULL,
    description      TEXT             NOT NULL DEFAULT '',
    confidence       DOUBLE PRECISION,
    created_at       TIMESTAMPTZ      NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_kb_doc_image_object_relations_doc_image_id
    ON kb.doc_image_object_relations (doc_image_id);

CREATE INDEX IF NOT EXISTS idx_kb_doc_image_object_relations_input_record_id
    ON kb.doc_image_object_relations (input_record_id);

CREATE INDEX IF NOT EXISTS idx_kb_doc_image_object_relations_source_object_id
    ON kb.doc_image_object_relations (source_object_id);

CREATE INDEX IF NOT EXISTS idx_kb_doc_image_object_relations_target_object_id
    ON kb.doc_image_object_relations (target_object_id);

CREATE INDEX IF NOT EXISTS idx_kb_doc_image_object_relations_relation_type
    ON kb.doc_image_object_relations (relation_type);

-- +goose Down
DROP TABLE IF EXISTS kb.doc_image_object_relations;
DROP TABLE IF EXISTS kb.doc_image_objects;
DROP TRIGGER IF EXISTS trg_refresh_doc_image_search_columns ON kb.doc_images;
DROP FUNCTION IF EXISTS kb.refresh_doc_image_search_columns();
DROP TABLE IF EXISTS kb.doc_images;

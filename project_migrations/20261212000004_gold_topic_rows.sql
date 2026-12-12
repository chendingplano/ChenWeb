-- +goose Up
-- A document owns its sequence across all runs. A second run cannot reuse
-- an existing document sequence number for a different gold topic.
CREATE UNIQUE INDEX IF NOT EXISTS topic_runs_document_key
    ON testbed.topic_benchmark_runs (run_id, input_record_id);

CREATE TABLE IF NOT EXISTS testbed.topics (
    run_id text NOT NULL,
    input_record_id bigint NOT NULL,
    seq_no integer NOT NULL CHECK (seq_no > 0),
    topic_id text GENERATED ALWAYS AS
        (input_record_id::text || '-topic-' || seq_no::text) STORED PRIMARY KEY,
    topic_type text NOT NULL,
    lang text NOT NULL,
    label text NOT NULL,
    label_en text NOT NULL DEFAULT '',
    description text NOT NULL,
    description_en text NOT NULL DEFAULT '',
    keywords jsonb NOT NULL CHECK (jsonb_typeof(keywords) = 'array'),
    keywords_en jsonb NOT NULL CHECK (jsonb_typeof(keywords_en) = 'array'),
    source_line_spans jsonb NOT NULL CHECK (jsonb_typeof(source_line_spans) = 'array'),
    FOREIGN KEY (run_id, input_record_id)
        REFERENCES testbed.topic_benchmark_runs (run_id, input_record_id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS topics_run_order ON testbed.topics (run_id, seq_no);

INSERT INTO testbed.topics (run_id, input_record_id, seq_no, topic_type, lang,
    label, label_en, description, description_en, keywords, keywords_en, source_line_spans)
SELECT r.run_id, r.input_record_id, (t->>'topic_seq_no')::integer, t->>'topic_type',
    t->>'topic_lang', t->>'topic_label', COALESCE(t->>'topic_label_en', ''),
    t->>'topic_desc', COALESCE(t->>'topic_desc_en', ''), t->'topic_keywords',
    COALESCE(t->'topic_keywords_en', '[]'::jsonb), t->'source_line_spans'
FROM testbed.topic_benchmark_runs r
CROSS JOIN LATERAL jsonb_array_elements(r.topics) t;

ALTER TABLE testbed.topic_benchmark_runs DROP COLUMN IF EXISTS topics;

-- +goose Down
ALTER TABLE testbed.topic_benchmark_runs ADD COLUMN IF NOT EXISTS topics jsonb;
UPDATE testbed.topic_benchmark_runs r SET topics = (
    SELECT jsonb_agg(jsonb_build_object(
        'topic_seq_no', seq_no, 'topic_type', topic_type, 'topic_lang', lang,
        'topic_label', label, 'topic_label_en', label_en,
        'topic_desc', description, 'topic_desc_en', description_en,
        'topic_keywords', keywords, 'topic_keywords_en', keywords_en,
        'source_line_spans', source_line_spans) ORDER BY seq_no)
    FROM testbed.topics t WHERE t.run_id = r.run_id
);
ALTER TABLE testbed.topic_benchmark_runs ALTER COLUMN topics SET NOT NULL,
    ADD CHECK (jsonb_typeof(topics) = 'array' AND jsonb_array_length(topics) > 0);
DROP TABLE IF EXISTS testbed.topics;
DROP INDEX IF EXISTS testbed.topic_runs_document_key;

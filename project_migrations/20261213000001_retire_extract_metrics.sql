-- Retire the two-pass extract_metrics doc processor; extract_metrics_simple is the only metric
-- processor from now on. Configuration that names extract_metrics is moved to
-- extract_metrics_simple. History is kept: past run status, plans, logs and the metric rows
-- extract_metrics wrote are not touched.

-- +goose Up
INSERT INTO kb.doc_processors (name_as_id, display_name, description, type, require_llm, status, requires)
SELECT 'extract_metrics_simple', 'Extract Metrics Simple',
       'Extracts metrics from chunks with one LLM call per chunk; configurable.',
       type, require_llm, status, requires
FROM kb.doc_processors
WHERE name_as_id = 'extract_metrics'
ON CONFLICT (name_as_id) DO NOTHING;

DELETE FROM kb.doc_processors WHERE name_as_id = 'extract_metrics';

UPDATE kb.doc_processors d
SET requires = (
        SELECT COALESCE(jsonb_agg(DISTINCT x), '[]'::jsonb)
        FROM (
            SELECT CASE WHEN e = 'extract_metrics' THEN 'extract_metrics_simple' ELSE e END AS x
            FROM jsonb_array_elements_text(d.requires) AS e
        ) s
    ),
    modify_time = NOW()
WHERE d.requires ? 'extract_metrics';

UPDATE kb.pipelines
SET processors = CASE
        WHEN 'extract_metrics_simple' = ANY(processors) THEN array_remove(processors, 'extract_metrics')
        ELSE array_replace(processors, 'extract_metrics', 'extract_metrics_simple')
    END,
    modify_time = NOW()
WHERE 'extract_metrics' = ANY(processors);

UPDATE kb.pipeline_rules
SET target_processor = 'extract_metrics_simple',
    name = regexp_replace(name, 'extract_metrics$', 'extract_metrics_simple'),
    modify_time = NOW()
WHERE target_processor = 'extract_metrics';

UPDATE kb.pipeline_rules
SET depends_on_processors = CASE
        WHEN 'extract_metrics_simple' = ANY(depends_on_processors) THEN array_remove(depends_on_processors, 'extract_metrics')
        ELSE array_replace(depends_on_processors, 'extract_metrics', 'extract_metrics_simple')
    END,
    modify_time = NOW()
WHERE 'extract_metrics' = ANY(depends_on_processors);

-- +goose Down
-- Only the catalog row comes back. The pipeline, rule and requires rewrites are not reverted:
-- after Up, an entry that was extract_metrics cannot be told apart from one that was always
-- extract_metrics_simple, and the extract_metrics processor no longer exists in the code.
INSERT INTO kb.doc_processors (name_as_id, display_name, description, type, require_llm, status, requires)
VALUES ('extract_metrics', 'Extract Metrics', 'Extracts metrics from chunks; configurable.',
        'configurable', TRUE, 'active', '["chunking"]'::jsonb)
ON CONFLICT (name_as_id) DO NOTHING;

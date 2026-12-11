-- +goose Up
-- Backfill existing kb.keyword_concepts, kb.keyword_surfaces, and
-- kb.keyword_occurrences into Canonical Keywords (kb.ontology_terms with
-- term_kind = 'keyword') for the default tenant ('demo') per 20261211-02-rqmt.

-- 1. Add canonical_keyword_id to kb.keyword_occurrences so we do not collide
--    with existing metric-alignment values in kb.keyword_occurrences.term_id.
ALTER TABLE kb.keyword_occurrences
    ADD COLUMN IF NOT EXISTS canonical_keyword_id TEXT;

CREATE INDEX IF NOT EXISTS idx_kb_keyword_occurrences_tenant_canonical
    ON kb.keyword_occurrences (tenant_id, canonical_keyword_id)
    WHERE canonical_keyword_id IS NOT NULL;

-- 2. Backfill kb.keyword_concepts -> kb.ontology_terms (term_kind = 'keyword').
--    The AFTER INSERT trigger syncs kb.ontology_term_headers and kb.ontology_term_revisions.
INSERT INTO kb.ontology_terms (
    term_id,
    version,
    term_kind,
    module_id,
    status,
    definition,
    scope,
    properties,
    create_time,
    create_by,
    modify_time,
    modify_by,
    tenant_id,
    source
)
SELECT
    'keyword:demo:' || kc.concept_id AS term_id,
    1 AS version,
    'keyword' AS term_kind,
    'keywords' AS module_id,
    CASE kc.status
        WHEN 'active' THEN 'approved'
        WHEN 'merged' THEN 'merged'
        WHEN 'deprecated' THEN 'deprecated'
        ELSE 'proposed'
    END AS status,
    NULLIF(btrim(COALESCE(kc.gloss, '')), '') AS definition,
    NULLIF(btrim(COALESCE(kc.scope, '')), '_') AS scope,
    jsonb_build_object(
        'legacy_concept_id', kc.concept_id,
        'legacy_scope', kc.scope
    ) AS properties,
    kc.create_time,
    'migration:20261211000007' AS create_by,
    kc.modify_time,
    'migration:20261211000007' AS modify_by,
    'demo' AS tenant_id,
    CASE
        WHEN EXISTS (
            SELECT 1 FROM kb.keyword_surfaces ks
            WHERE ks.concept_id = kc.concept_id AND ks.provenance LIKE 'auto:import:%'
        ) THEN 'import'
        WHEN EXISTS (
            SELECT 1 FROM kb.keyword_surfaces ks
            WHERE ks.concept_id = kc.concept_id
              AND (ks.provenance LIKE 'llm:%' OR ks.provenance LIKE 'auto:resolver%')
        ) THEN 'llm'
        ELSE 'manual'
    END AS source
FROM kb.keyword_concepts kc
WHERE NOT EXISTS (
    SELECT 1 FROM kb.ontology_terms ot
    WHERE ot.term_id = 'keyword:demo:' || kc.concept_id
)
ON CONFLICT (term_id, version) DO NOTHING;

-- 3. Backfill merged_into chains into kb.ontology_term_redirects.
INSERT INTO kb.ontology_term_redirects (
    source_term_id,
    target_term_id,
    active,
    reason,
    evidence,
    create_by,
    tenant_id
)
SELECT
    'keyword:demo:' || kc.concept_id,
    'keyword:demo:' || kc.merged_into,
    TRUE,
    'migrated from kb.keyword_concepts.merged_into',
    jsonb_build_object('legacy_concept_id', kc.concept_id, 'legacy_merged_into', kc.merged_into),
    'migration:20261211000007',
    'demo'
FROM kb.keyword_concepts kc
WHERE kc.status = 'merged'
  AND kc.merged_into IS NOT NULL
  AND btrim(kc.merged_into) <> ''
  AND NOT EXISTS (
      SELECT 1 FROM kb.ontology_term_redirects r
      WHERE r.tenant_id = 'demo'
        AND r.source_term_id = 'keyword:demo:' || kc.concept_id
        AND r.active = TRUE
  );

-- 4. Backfill prefLabel rows from kb.keyword_surfaces (at most one active prefLabel per term+lang).
WITH ranked_pref AS (
    SELECT
        'keyword:demo:' || ks.concept_id AS term_id,
        ks.surface AS label,
        CASE
            WHEN NULLIF(btrim(COALESCE(ks.lang, '')), '') IS NOT NULL AND ks.lang <> 'und' THEN ks.lang
            WHEN ks.surface ~ '[\u4e00-\u9fff]' THEN 'zh'
            ELSE 'en'
        END AS resolved_lang,
        CASE kc.status
            WHEN 'active' THEN 'approved'
            WHEN 'merged' THEN 'merged'
            WHEN 'deprecated' THEN 'deprecated'
            ELSE 'proposed'
        END AS term_status,
        LOWER(btrim(COALESCE(NULLIF(ks.norm_key, ''), ks.surface))) AS normalized_key,
        ks.create_time,
        ks.modify_time,
        ROW_NUMBER() OVER (
            PARTITION BY ks.concept_id,
                CASE
                    WHEN NULLIF(btrim(COALESCE(ks.lang, '')), '') IS NOT NULL AND ks.lang <> 'und' THEN ks.lang
                    WHEN ks.surface ~ '[\u4e00-\u9fff]' THEN 'zh'
                    ELSE 'en'
                END
            ORDER BY ks.confidence DESC, ks.create_time ASC, ks.surface_id ASC
        ) AS rn
    FROM kb.keyword_surfaces ks
    JOIN kb.keyword_concepts kc ON kc.concept_id = ks.concept_id
    WHERE ks.label_role = 'pref'
      AND btrim(ks.surface) <> ''
)
INSERT INTO kb.ontology_term_labels (
    term_id,
    version,
    label,
    lang,
    label_role,
    status,
    create_time,
    create_by,
    modify_time,
    modify_by,
    tenant_id,
    normalized_key
)
SELECT
    rp.term_id,
    1,
    rp.label,
    rp.resolved_lang,
    'prefLabel',
    rp.term_status,
    rp.create_time,
    'migration:20261211000007',
    rp.modify_time,
    'migration:20261211000007',
    'demo',
    rp.normalized_key
FROM ranked_pref rp
WHERE rp.rn = 1
  AND NOT EXISTS (
      SELECT 1 FROM kb.ontology_term_labels l
      WHERE l.tenant_id = 'demo'
        AND l.term_id = rp.term_id
        AND l.lang = rp.resolved_lang
        AND l.label_role = 'prefLabel'
  )
ON CONFLICT (term_id, version, lang, label_role, label) DO NOTHING;

-- 5. Ensure every migrated concept has at least one prefLabel (fallback to kb.keyword_concepts.pref_label).
INSERT INTO kb.ontology_term_labels (
    term_id,
    version,
    label,
    lang,
    label_role,
    status,
    create_time,
    create_by,
    modify_time,
    modify_by,
    tenant_id,
    normalized_key
)
SELECT
    'keyword:demo:' || kc.concept_id AS term_id,
    1,
    kc.pref_label,
    CASE WHEN kc.pref_label ~ '[\u4e00-\u9fff]' THEN 'zh' ELSE 'en' END AS lang,
    'prefLabel',
    CASE kc.status
        WHEN 'active' THEN 'approved'
        WHEN 'merged' THEN 'merged'
        WHEN 'deprecated' THEN 'deprecated'
        ELSE 'proposed'
    END,
    kc.create_time,
    'migration:20261211000007',
    kc.modify_time,
    'migration:20261211000007',
    'demo',
    LOWER(btrim(kc.pref_label))
FROM kb.keyword_concepts kc
WHERE btrim(COALESCE(kc.pref_label, '')) <> ''
  AND NOT EXISTS (
      SELECT 1 FROM kb.ontology_term_labels l
      WHERE l.tenant_id = 'demo'
        AND l.term_id = 'keyword:demo:' || kc.concept_id
        AND l.label_role = 'prefLabel'
  )
ON CONFLICT (term_id, version, lang, label_role, label) DO NOTHING;

-- 6. Backfill altLabel and hiddenLabel rows from kb.keyword_surfaces.
INSERT INTO kb.ontology_term_labels (
    term_id,
    version,
    label,
    lang,
    label_role,
    status,
    create_time,
    create_by,
    modify_time,
    modify_by,
    tenant_id,
    normalized_key
)
SELECT
    'keyword:demo:' || ks.concept_id,
    1,
    ks.surface,
    CASE
        WHEN NULLIF(btrim(COALESCE(ks.lang, '')), '') IS NOT NULL AND ks.lang <> 'und' THEN ks.lang
        WHEN ks.surface ~ '[\u4e00-\u9fff]' THEN 'zh'
        ELSE 'en'
    END,
    CASE ks.label_role
        WHEN 'hidden' THEN 'hiddenLabel'
        ELSE 'altLabel'
    END,
    CASE kc.status
        WHEN 'active' THEN 'approved'
        WHEN 'merged' THEN 'merged'
        WHEN 'deprecated' THEN 'deprecated'
        ELSE 'proposed'
    END,
    ks.create_time,
    'migration:20261211000007',
    ks.modify_time,
    'migration:20261211000007',
    'demo',
    LOWER(btrim(COALESCE(NULLIF(ks.norm_key, ''), ks.surface)))
FROM kb.keyword_surfaces ks
JOIN kb.keyword_concepts kc ON kc.concept_id = ks.concept_id
WHERE ks.label_role IN ('alt', 'hidden')
  AND btrim(ks.surface) <> ''
ON CONFLICT (term_id, version, lang, label_role, label) DO NOTHING;

-- 7. Link existing kb.keyword_occurrences to their migrated canonical_keyword_id.
UPDATE kb.keyword_occurrences ko
SET tenant_id = CASE WHEN btrim(COALESCE(ko.tenant_id, '')) = '' THEN 'demo' ELSE ko.tenant_id END,
    canonical_keyword_id = 'keyword:demo:' || ko.concept_id,
    updated_at = NOW()
WHERE ko.concept_id IS NOT NULL
  AND btrim(ko.concept_id) <> ''
  AND ko.canonical_keyword_id IS NULL
  AND EXISTS (
      SELECT 1 FROM kb.ontology_terms ot
      WHERE ot.term_id = 'keyword:demo:' || ko.concept_id
  );

-- +goose Down
UPDATE kb.keyword_occurrences
SET canonical_keyword_id = NULL
WHERE canonical_keyword_id LIKE 'keyword:demo:kwc_%';

DELETE FROM kb.ontology_term_labels
WHERE create_by = 'migration:20261211000007';

DELETE FROM kb.ontology_term_redirects
WHERE create_by = 'migration:20261211000007';

DELETE FROM kb.ontology_term_revisions
WHERE create_by = 'migration:20261211000007';

DELETE FROM kb.ontology_term_headers
WHERE create_by = 'migration:20261211000007';

DELETE FROM kb.ontology_terms
WHERE create_by = 'migration:20261211000007';

DROP INDEX IF EXISTS kb.idx_kb_keyword_occurrences_tenant_canonical;
ALTER TABLE kb.keyword_occurrences
    DROP COLUMN IF EXISTS canonical_keyword_id;

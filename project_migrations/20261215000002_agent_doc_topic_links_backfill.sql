-- +goose Up
-- Agent Docs saved before agent_doc topic links were maintained listed their
-- topics only in research.agent_docs.topics, so the Canonical Topics page showed
-- 0 uses for them. Record each listed, still-active topic as an agent_doc link.
-- The tenant is the middle part of the topic ID ("topic:<tenant>:<n>").
INSERT INTO kb.topic_artifact_links (
    tenant_id, canonical_topic_id, artifact_type, artifact_id,
    role, relevance_score, assignment_method, is_semantic_auto_link,
    status, evidence, assigned_by
)
SELECT DISTINCT t.tenant_id, t.term_id, 'agent_doc', ad.id::text,
       'primary', 1.0, 'manual', FALSE, 'active', '{}'::jsonb, ad.user_id
FROM research.agent_docs ad
CROSS JOIN LATERAL jsonb_array_elements(COALESCE(ad.topics, '[]'::jsonb)) AS e(topic)
JOIN kb.ontology_terms_current t
  ON t.term_id = e.topic->>'term_id'
 AND t.tenant_id = substring(e.topic->>'term_id' FROM '^topic:(.+):[0-9]+$')
 AND t.term_kind = 'topic'
 AND t.status NOT IN ('rejected', 'deprecated', 'merged')
ON CONFLICT (tenant_id, canonical_topic_id, artifact_type, artifact_id) DO NOTHING;

INSERT INTO kb.topic_artifact_counts (tenant_id, canonical_topic_id, artifact_type, active_count, updated_at)
SELECT tenant_id, canonical_topic_id, artifact_type, COUNT(*), NOW()
FROM kb.topic_artifact_links
WHERE artifact_type = 'agent_doc' AND status = 'active'
GROUP BY tenant_id, canonical_topic_id, artifact_type
ON CONFLICT (tenant_id, canonical_topic_id, artifact_type)
DO UPDATE SET active_count = EXCLUDED.active_count, updated_at = NOW();

-- +goose Down
DELETE FROM kb.topic_artifact_counts WHERE artifact_type = 'agent_doc';
DELETE FROM kb.topic_artifact_links WHERE artifact_type = 'agent_doc';

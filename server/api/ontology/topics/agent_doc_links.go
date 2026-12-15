package topics

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// ArtifactTypeAgentDoc is the artifact_type used for Agent Docs (research.agent_docs).
// The artifact_id is the agent doc's numeric row ID as text.
const ArtifactTypeAgentDoc = "agent_doc"

// TenantFromTermID returns the tenant embedded in a canonical topic ID of the
// form "topic:<tenant>:<n>", or "" when the ID has another shape.
func TenantFromTermID(termID string) string {
	rest, ok := strings.CutPrefix(strings.TrimSpace(termID), "topic:")
	if !ok {
		return ""
	}
	i := strings.LastIndex(rest, ":")
	if i <= 0 {
		return ""
	}
	return rest[:i]
}

// SyncArtifactTopicsTx makes the topic links of one artifact match topicIDs
// exactly, inside the caller's transaction. It is for artifacts whose own record
// holds the authoritative topic list (Agent Docs): links for topics no longer
// listed are deleted, listed topics get an active manual link. Each topic's
// tenant comes from its ID. Topics that do not exist, or are rejected or
// deprecated, are skipped. Passing no topic IDs removes every link (on delete).
func SyncArtifactTopicsTx(ctx context.Context, tx *sql.Tx, artifactType, artifactID, actor string, topicIDs []string) error {
	artType, err := validateArtifactType(artifactType)
	if err != nil {
		return err
	}
	artID := strings.TrimSpace(artifactID)
	if artID == "" {
		return fmt.Errorf("artifact_id is required (MID-20261215-41)")
	}

	s := &Store{TermKind: TermKindTopic}
	type key struct{ tenant, topic string }
	desired := make(map[key]bool)
	var order []key
	for _, raw := range topicIDs {
		raw = strings.TrimSpace(raw)
		tenant := TenantFromTermID(raw)
		if tenant == "" {
			continue
		}
		resolved, err := s.followRedirect(ctx, tx, tenant, raw)
		if err != nil {
			return fmt.Errorf("resolve topic redirect for %s: %w (MID-20261215-56)", raw, err)
		}
		var status string
		err = tx.QueryRowContext(ctx, `
			SELECT status FROM kb.ontology_terms_current
			WHERE tenant_id = $1 AND term_id = $2 AND term_kind = $3
		`, tenant, resolved, TermKindTopic).Scan(&status)
		if err == sql.ErrNoRows || status == StatusRejected || status == StatusDeprecated {
			continue
		}
		if err != nil {
			return fmt.Errorf("lookup canonical topic %q: %w (MID-20261215-67)", resolved, err)
		}
		k := key{tenant, resolved}
		if !desired[k] {
			desired[k] = true
			order = append(order, k)
		}
	}

	// Existing links for this artifact, across tenants.
	rows, err := tx.QueryContext(ctx, `
		SELECT tenant_id, canonical_topic_id FROM kb.topic_artifact_links
		WHERE artifact_type = $1 AND artifact_id = $2
	`, artType, artID)
	if err != nil {
		return fmt.Errorf("query existing artifact links: %w (MID-20261215-82)", err)
	}
	var stale []key
	affected := make(map[string]map[string]bool) // tenant -> topic IDs
	mark := func(k key) {
		if affected[k.tenant] == nil {
			affected[k.tenant] = make(map[string]bool)
		}
		affected[k.tenant][k.topic] = true
	}
	for rows.Next() {
		var k key
		if err := rows.Scan(&k.tenant, &k.topic); err != nil {
			rows.Close()
			return fmt.Errorf("scan existing artifact link: %w (MID-20261215-96)", err)
		}
		if !desired[k] {
			stale = append(stale, k)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read existing artifact links: %w (MID-20261215-104)", err)
	}

	for _, k := range stale {
		if _, err := tx.ExecContext(ctx, `
			DELETE FROM kb.topic_artifact_links
			WHERE tenant_id = $1 AND canonical_topic_id = $2 AND artifact_type = $3 AND artifact_id = $4
		`, k.tenant, k.topic, artType, artID); err != nil {
			return fmt.Errorf("delete stale artifact link: %w (MID-20261215-112)", err)
		}
		mark(k)
	}

	for _, k := range order {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO kb.topic_artifact_links (
				tenant_id, canonical_topic_id, artifact_type, artifact_id,
				role, relevance_score, assignment_method, is_semantic_auto_link,
				status, evidence, assigned_by
			) VALUES ($1, $2, $3, $4, 'primary', 1.0, 'manual', FALSE, 'active', '{}'::jsonb, $5)
			ON CONFLICT (tenant_id, canonical_topic_id, artifact_type, artifact_id) DO UPDATE
			SET status = 'active', assignment_method = 'manual', updated_at = NOW()
		`, k.tenant, k.topic, artType, artID, strings.TrimSpace(actor)); err != nil {
			return fmt.Errorf("upsert artifact link: %w (MID-20261215-127)", err)
		}
		mark(k)
	}

	for tenant, topics := range affected {
		if err := s.refreshTopicArtifactCountsTx(ctx, tx, tenant, mapKeys(topics)); err != nil {
			return err
		}
	}
	return nil
}

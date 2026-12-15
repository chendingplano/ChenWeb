package topics

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

func validateArtifactType(artifactType string) (string, error) {
	t := strings.TrimSpace(artifactType)
	if !AllowedArtifactTypes[t] {
		return "", fmt.Errorf("unsupported artifact_type %q (MID-20261211-18)", artifactType)
	}
	return t, nil
}

func validateBindingRole(role string) (string, error) {
	r := strings.TrimSpace(role)
	if r == "" {
		return BindingRoleSecondary, nil
	}
	switch r {
	case BindingRolePrimary, BindingRoleSecondary, BindingRoleMentioned:
		return r, nil
	default:
		return "", fmt.Errorf("unsupported binding role %q (MID-20261211-31)", role)
	}
}

func validateAssignmentMethod(method string) (string, error) {
	m := strings.TrimSpace(method)
	if m == "" {
		return AssignMethodManual, nil
	}
	switch m {
	case AssignMethodManual, AssignMethodLineSpanInheritance, AssignMethodDirectLLM,
		AssignMethodKeywordInference, AssignMethodSemanticEmbedding, AssignMethodRuleBased:
		return m, nil
	default:
		return "", fmt.Errorf("unsupported assignment_method %q (MID-20261211-45)", method)
	}
}

func roleRank(role string) int {
	switch role {
	case BindingRolePrimary:
		return 3
	case BindingRoleSecondary:
		return 2
	case BindingRoleMentioned:
		return 1
	default:
		return 0
	}
}

func clampUnit(v float64) float64 {
	if math.IsNaN(v) || v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return math.Round(v*10000) / 10000
}

// AttachArtifactTopics binds one or more Canonical Topics to a specific artifact,
// following redirects and respecting manual/suppressed precedence rules.
func (s *Store) AttachArtifactTopics(ctx context.Context, req AttachArtifactTopicsRequest) ([]TopicArtifactLink, error) {
	if s.DB == nil {
		return nil, fmt.Errorf("database handle is nil (MID-20261211-75)")
	}
	tenant := normalizeTenant(req.TenantID)
	artType, err := validateArtifactType(req.ArtifactType)
	if err != nil {
		return nil, err
	}
	artID := strings.TrimSpace(req.ArtifactID)
	if artID == "" {
		return nil, fmt.Errorf("artifact_id is required (MID-20261211-84)")
	}
	if len(req.Topics) == 0 {
		return nil, fmt.Errorf("at least one topic is required (MID-20261211-87)")
	}

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin attach artifact topics tx: %w (MID-20261211-92)", err)
	}
	defer tx.Rollback()

	affectedTopics := make(map[string]bool)
	resultIDs := make([]int64, 0, len(req.Topics))

	for _, item := range req.Topics {
		rawTopicID := strings.TrimSpace(item.CanonicalTopicID)
		if rawTopicID == "" {
			return nil, fmt.Errorf("canonical_topic_id is required (MID-20261211-02)")
		}
		resolvedID, err := s.followRedirect(ctx, tx, tenant, rawTopicID)
		if err != nil {
			return nil, fmt.Errorf("resolve topic redirect for %s: %w (MID-20261211-06)", rawTopicID, err)
		}

		// Verify target topic exists and is active (proposed or approved).
		var topicStatus string
		err = tx.QueryRowContext(ctx, `
			SELECT status FROM kb.ontology_terms_current
			WHERE tenant_id = $1 AND term_id = $2 AND term_kind = $3
		`, tenant, resolvedID, TermKindTopic).Scan(&topicStatus)
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("canonical topic %q not found (MID-20261211-17)", resolvedID)
		}
		if err != nil {
			return nil, fmt.Errorf("lookup canonical topic %q: %w (MID-20261211-20)", resolvedID, err)
		}
		if topicStatus == StatusRejected || topicStatus == StatusDeprecated {
			return nil, fmt.Errorf("canonical topic %q has status %q and cannot be attached (MID-20261211-23)", resolvedID, topicStatus)
		}

		role, err := validateBindingRole(item.Role)
		if err != nil {
			return nil, err
		}
		method, err := validateAssignmentMethod(item.AssignmentMethod)
		if err != nil {
			return nil, err
		}
		score := 1.0
		if item.RelevanceScore != nil {
			score = clampUnit(*item.RelevanceScore)
		}
		evBytes := []byte("{}")
		if len(item.Evidence) > 0 {
			evBytes, _ = json.Marshal(item.Evidence)
		}
		isManual := method == AssignMethodManual
		isSemAuto := method == AssignMethodSemanticEmbedding

		var existingID int64
		var existingMethod, existingStatus, existingRole string
		var existingScore float64
		err = tx.QueryRowContext(ctx, `
			SELECT id, assignment_method, status, role, relevance_score
			FROM kb.topic_artifact_links
			WHERE tenant_id = $1 AND canonical_topic_id = $2 AND artifact_type = $3 AND artifact_id = $4
		`, tenant, resolvedID, artType, artID).Scan(&existingID, &existingMethod, &existingStatus, &existingRole, &existingScore)

		switch {
		case err == sql.ErrNoRows:
			var newID int64
			err = tx.QueryRowContext(ctx, `
				INSERT INTO kb.topic_artifact_links (
					tenant_id, canonical_topic_id, artifact_type, artifact_id, input_record_id,
					role, relevance_score, assignment_method, is_semantic_auto_link,
					status, evidence, assigned_by
				) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, 'active', $10::jsonb, $11)
				RETURNING id
			`, tenant, resolvedID, artType, artID, req.InputRecordID,
				role, score, method, isSemAuto, string(evBytes), strings.TrimSpace(req.Actor),
			).Scan(&newID)
			if err != nil {
				return nil, fmt.Errorf("insert topic_artifact_link: %w (MID-20261211-70)", err)
			}
			resultIDs = append(resultIDs, newID)
			affectedTopics[resolvedID] = true

		case err != nil:
			return nil, fmt.Errorf("query existing topic_artifact_link: %w (MID-20261211-76)", err)

		default:
			// Precedence: suppressed tombstones are only reactivated by manual actions.
			if existingStatus == LinkStatusSuppressed && !isManual {
				resultIDs = append(resultIDs, existingID)
				continue
			}
			// Precedence: manual links are never downgraded by automated methods.
			if existingMethod == AssignMethodManual && !isManual {
				resultIDs = append(resultIDs, existingID)
				continue
			}
			nextRole := role
			if !isManual && roleRank(existingRole) > roleRank(role) {
				nextRole = existingRole
			}
			nextScore := score
			if !isManual && existingScore > score {
				nextScore = existingScore
			}
			_, err = tx.ExecContext(ctx, `
				UPDATE kb.topic_artifact_links
				SET role = $1,
				    relevance_score = $2,
				    assignment_method = $3,
				    is_semantic_auto_link = $4,
				    status = 'active',
				    evidence = COALESCE(evidence, '{}'::jsonb) || $5::jsonb,
				    assigned_by = CASE WHEN $6 <> '' THEN $6 ELSE assigned_by END,
				    input_record_id = COALESCE(input_record_id, $7),
				    updated_at = NOW()
				WHERE id = $8
			`, nextRole, nextScore, method, isSemAuto, string(evBytes), strings.TrimSpace(req.Actor), req.InputRecordID, existingID)
			if err != nil {
				return nil, fmt.Errorf("update topic_artifact_link %d: %w (MID-20261211-08)", existingID, err)
			}
			resultIDs = append(resultIDs, existingID)
			affectedTopics[resolvedID] = true
		}
	}

	if err := s.refreshTopicArtifactCountsTx(ctx, tx, tenant, mapKeys(affectedTopics)); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit attach artifact topics tx: %w (MID-20261211-23)", err)
	}

	return s.ListArtifactTopics(ctx, tenant, artType, artID, s.defaultLang())
}

// ReplaceAutoArtifactLinksForRecord atomically replaces automated active links for
// (inputRecordID, artifactTypes...) while preserving manual and suppressed links.
// Used by Phase C link_artifact_topics for reprocessing idempotency.
func (s *Store) ReplaceAutoArtifactLinksForRecord(
	ctx context.Context,
	tenantID string,
	inputRecordID int64,
	artifactTypes []string,
	links []AutoArtifactLinkInput,
) (int, error) {
	if s.DB == nil {
		return 0, fmt.Errorf("database handle is nil (MID-20261211-41)")
	}
	if inputRecordID <= 0 {
		return 0, fmt.Errorf("input_record_id must be positive (MID-20261211-44)")
	}
	tenant := normalizeTenant(tenantID)

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin replace auto artifact links tx: %w (MID-20261211-50)", err)
	}
	defer tx.Rollback()

	written, err := s.ReplaceAutoArtifactLinksTx(ctx, tx, tenant, inputRecordID, artifactTypes, links)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit replace auto artifact links tx: %w (MID-20261211-43)", err)
	}
	return written, nil
}

// ReplaceAutoArtifactLinksTx publishes the links in the transaction that read the evidence.
func (s *Store) ReplaceAutoArtifactLinksTx(ctx context.Context, tx *sql.Tx, tenant string, inputRecordID int64, artifactTypes []string, links []AutoArtifactLinkInput) (int, error) {
	affectedTopics := make(map[string]bool)

	// Collect previously linked topics for count refresh and delete stale automated active rows.
	if len(artifactTypes) > 0 {
		rows, err := tx.QueryContext(ctx, `
			DELETE FROM kb.topic_artifact_links
			WHERE tenant_id = $1
			  AND input_record_id = $2
			  AND artifact_type = ANY($3)
			  AND status = 'active'
			  AND assignment_method <> 'manual'
			RETURNING canonical_topic_id
		`, tenant, inputRecordID, stringArrayParam(artifactTypes))
		if err != nil {
			return 0, fmt.Errorf("delete stale auto topic_artifact_links: %w (MID-20261211-69)", err)
		}
		for rows.Next() {
			var tid string
			if scanErr := rows.Scan(&tid); scanErr != nil {
				rows.Close()
				return 0, scanErr
			}
			if tid != "" {
				affectedTopics[tid] = true
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return 0, err
		}
	}

	written := 0
	for _, lk := range links {
		artType, err := validateArtifactType(lk.ArtifactType)
		if err != nil {
			continue
		}
		artID := strings.TrimSpace(lk.ArtifactID)
		topicID := strings.TrimSpace(lk.CanonicalTopicID)
		if artID == "" || topicID == "" {
			continue
		}
		resolvedID, err := s.followRedirect(ctx, tx, tenant, topicID)
		if err != nil {
			return 0, err
		}
		if resolvedID == "" {
			continue
		}
		role, err := validateBindingRole(lk.Role)
		if err != nil {
			role = BindingRoleSecondary
		}
		method, err := validateAssignmentMethod(lk.AssignmentMethod)
		if err != nil {
			method = AssignMethodLineSpanInheritance
		}
		score := clampUnit(lk.RelevanceScore)
		evBytes := []byte("{}")
		if len(lk.Evidence) > 0 {
			evBytes, _ = json.Marshal(lk.Evidence)
		}

		// Preserve manual and suppressed tombstones via WHERE clause on ON CONFLICT DO UPDATE.
		res, err := tx.ExecContext(ctx, `
			INSERT INTO kb.topic_artifact_links (
				tenant_id, canonical_topic_id, artifact_type, artifact_id, input_record_id,
				role, relevance_score, assignment_method, is_semantic_auto_link,
				status, evidence, assigned_by
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, 'active', $10::jsonb, 'doc-processor')
			ON CONFLICT (tenant_id, canonical_topic_id, artifact_type, artifact_id)
			DO UPDATE SET
				role = CASE
					WHEN kb.topic_artifact_links.role = 'primary' THEN 'primary'
					WHEN EXCLUDED.role = 'primary' THEN 'primary'
					ELSE EXCLUDED.role
				END,
				relevance_score = GREATEST(kb.topic_artifact_links.relevance_score, EXCLUDED.relevance_score),
				evidence = COALESCE(kb.topic_artifact_links.evidence, '{}'::jsonb) || EXCLUDED.evidence,
				updated_at = NOW()
			WHERE kb.topic_artifact_links.status = 'active'
			  AND kb.topic_artifact_links.assignment_method <> 'manual'
		`, tenant, resolvedID, artType, artID, inputRecordID, role, score, method, lk.IsSemanticAutoLink, string(evBytes))
		if err != nil {
			return 0, fmt.Errorf("upsert auto topic_artifact_link (%s/%s -> %s): %w (MID-20261211-31)", artType, artID, resolvedID, err)
		}
		if n, _ := res.RowsAffected(); n > 0 {
			written++
			affectedTopics[resolvedID] = true
		}
	}

	if err := s.refreshTopicArtifactCountsTx(ctx, tx, tenant, mapKeys(affectedTopics)); err != nil {
		return 0, err
	}
	return written, nil
}

// UpdateArtifactLink updates role, confirms an auto-link, or suppresses/reactivates a link.
func (s *Store) UpdateArtifactLink(ctx context.Context, req UpdateTopicArtifactLinkRequest) (TopicArtifactLink, error) {
	if s.DB == nil {
		return TopicArtifactLink{}, fmt.Errorf("database handle is nil (MID-20261211-51)")
	}
	if req.LinkID <= 0 {
		return TopicArtifactLink{}, fmt.Errorf("link_id must be positive (MID-20261211-54)")
	}
	tenant := normalizeTenant(req.TenantID)

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return TopicArtifactLink{}, fmt.Errorf("begin update artifact link tx: %w (MID-20261211-60)", err)
	}
	defer tx.Rollback()

	var link TopicArtifactLink
	var evRaw []byte
	var inputRec sql.NullInt64
	var revBy sql.NullString
	var revAt sql.NullTime
	err = tx.QueryRowContext(ctx, `
		SELECT id, tenant_id, canonical_topic_id, artifact_type, artifact_id, input_record_id,
		       role, relevance_score, assignment_method, is_semantic_auto_link, status,
		       evidence, assigned_by, reviewed_by, reviewed_at, created_at, updated_at
		FROM kb.topic_artifact_links
		WHERE id = $1 AND tenant_id = $2
	`, req.LinkID, tenant).Scan(
		&link.ID, &link.TenantID, &link.CanonicalTopicID, &link.ArtifactType, &link.ArtifactID, &inputRec,
		&link.Role, &link.RelevanceScore, &link.AssignmentMethod, &link.IsSemanticAutoLink, &link.Status,
		&evRaw, &link.AssignedBy, &revBy, &revAt, &link.CreatedAt, &link.UpdatedAt,
	)
	if err == sql.ErrNoRows {
		return TopicArtifactLink{}, fmt.Errorf("topic_artifact_link %d not found (MID-20261211-81)", req.LinkID)
	}
	if err != nil {
		return TopicArtifactLink{}, fmt.Errorf("query topic_artifact_link %d: %w (MID-20261211-84)", req.LinkID, err)
	}
	if inputRec.Valid {
		v := inputRec.Int64
		link.InputRecordID = &v
	}

	nextRole := link.Role
	if strings.TrimSpace(req.Role) != "" {
		validated, rErr := validateBindingRole(req.Role)
		if rErr != nil {
			return TopicArtifactLink{}, rErr
		}
		nextRole = validated
	}
	nextStatus := link.Status
	if strings.TrimSpace(req.Status) != "" {
		st := strings.TrimSpace(req.Status)
		if st != LinkStatusActive && st != LinkStatusSuppressed {
			return TopicArtifactLink{}, fmt.Errorf("unsupported status %q (MID-20261211-02)", st)
		}
		nextStatus = st
	}
	nextMethod := link.AssignmentMethod
	if req.Confirm && nextStatus == LinkStatusActive {
		nextMethod = AssignMethodManual
	}

	actor := strings.TrimSpace(req.Actor)
	err = tx.QueryRowContext(ctx, `
		UPDATE kb.topic_artifact_links
		SET role = $1,
		    status = $2,
		    assignment_method = $3,
		    reviewed_by = CASE WHEN $4 <> '' THEN $4 ELSE reviewed_by END,
		    reviewed_at = CASE WHEN $4 <> '' THEN NOW() ELSE reviewed_at END,
		    updated_at = NOW()
		WHERE id = $5 AND tenant_id = $6
		RETURNING role, status, assignment_method, reviewed_by, reviewed_at, updated_at
	`, nextRole, nextStatus, nextMethod, actor, req.LinkID, tenant).Scan(
		&link.Role, &link.Status, &link.AssignmentMethod, &revBy, &revAt, &link.UpdatedAt,
	)
	if err != nil {
		return TopicArtifactLink{}, fmt.Errorf("update topic_artifact_link %d: %w (MID-20261211-26)", req.LinkID, err)
	}
	if revBy.Valid {
		link.ReviewedBy = revBy.String
	}
	if revAt.Valid {
		t := revAt.Time
		link.ReviewedAt = &t
	}
	if len(evRaw) > 0 {
		_ = json.Unmarshal(evRaw, &link.Evidence)
	}

	if nextStatus == LinkStatusSuppressed && link.ArtifactType == ArtifactTypeAgentDoc {
		if docID, pErr := strconv.ParseInt(strings.TrimSpace(link.ArtifactID), 10, 64); pErr == nil && docID > 0 {
			if _, rErr := tx.ExecContext(ctx, `
				UPDATE research.agent_docs
				SET topics = COALESCE((
					SELECT jsonb_agg(elem)
					FROM jsonb_array_elements(COALESCE(topics, '[]'::jsonb)) AS elem
					WHERE elem->>'term_id' <> $1
				), '[]'::jsonb),
				    updated_at = NOW()
				WHERE id = $2
				  AND EXISTS (
					SELECT 1
					FROM jsonb_array_elements(COALESCE(topics, '[]'::jsonb)) AS elem
					WHERE elem->>'term_id' = $1
				  )
			`, link.CanonicalTopicID, docID); rErr != nil {
				return TopicArtifactLink{}, fmt.Errorf("remove topic %s from agent_doc %d: %w (MID-20261215-70)", link.CanonicalTopicID, docID, rErr)
			}
		}
	}

	if err := s.refreshTopicArtifactCountsTx(ctx, tx, tenant, []string{link.CanonicalTopicID}); err != nil {
		return TopicArtifactLink{}, err
	}
	if err := tx.Commit(); err != nil {
		return TopicArtifactLink{}, fmt.Errorf("commit update artifact link tx: %w (MID-20261211-41)", err)
	}
	return link, nil
}

// ListTopicArtifacts returns the paginated, faceted Artifact Collection for a Canonical Topic.
func (s *Store) ListTopicArtifacts(ctx context.Context, filter TopicCollectionFilter) (TopicCollectionResult, error) {
	if s.DB == nil {
		return TopicCollectionResult{}, fmt.Errorf("database handle is nil (MID-20261211-50)")
	}
	tenant := normalizeTenant(filter.TenantID)
	topicID := strings.TrimSpace(filter.CanonicalTopicID)
	if topicID == "" {
		return TopicCollectionResult{}, fmt.Errorf("canonical_topic_id is required (MID-20261211-55)")
	}
	resolvedID, err := s.followRedirect(ctx, s.DB, tenant, topicID)
	if err != nil {
		return TopicCollectionResult{}, fmt.Errorf("resolve topic redirect: %w (MID-20261211-59)", err)
	}
	topicID = resolvedID

	status := strings.TrimSpace(filter.Status)
	if status == "" {
		status = LinkStatusActive
	}
	limit := filter.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}

	// Determine topic scope: single topic or recursive narrower rollup.
	topicIDs := []string{topicID}
	if filter.IncludeNarrower {
		maxDepth := filter.MaxDepth
		if maxDepth <= 0 || maxDepth > 5 {
			maxDepth = 2
		}
		descRows, qErr := s.DB.QueryContext(ctx, `
			WITH RECURSIVE tree(term_id, depth) AS (
				SELECT $2::text, 0
				UNION ALL
				SELECT CASE
					WHEN r.relation_kind = 'narrower' THEN r.object_term_id
					ELSE r.subject_term_id
				END, t.depth + 1
				FROM tree t
				JOIN kb.ontology_topic_relations r
				  ON r.tenant_id = $1
				 AND r.status = 'active'
				 AND (
					(r.relation_kind = 'narrower' AND r.subject_term_id = t.term_id)
					OR (r.relation_kind = 'broader' AND r.object_term_id = t.term_id)
				 )
				WHERE t.depth < $3
			)
			SELECT DISTINCT term_id FROM tree
		`, tenant, topicID, maxDepth)
		if qErr == nil {
			seen := map[string]bool{topicID: true}
			for descRows.Next() {
				var tid string
				if descRows.Scan(&tid) == nil && !seen[tid] {
					seen[tid] = true
					topicIDs = append(topicIDs, tid)
				}
			}
			descRows.Close()
		}
	}

	// Build dynamic WHERE clause.
	where := []string{"l.tenant_id = $1", "l.canonical_topic_id = ANY($2)", "l.status = $3"}
	args := []any{tenant, stringArrayParam(topicIDs), status}
	argIdx := 4

	if len(filter.ArtifactTypes) > 0 {
		cleanTypes := make([]string, 0, len(filter.ArtifactTypes))
		for _, t := range filter.ArtifactTypes {
			if st := strings.TrimSpace(t); st != "" {
				cleanTypes = append(cleanTypes, st)
			}
		}
		if len(cleanTypes) > 0 {
			where = append(where, fmt.Sprintf("l.artifact_type = ANY($%d)", argIdx))
			args = append(args, stringArrayParam(cleanTypes))
			argIdx++
		}
	}
	if r := strings.TrimSpace(filter.Role); r != "" {
		where = append(where, fmt.Sprintf("l.role = $%d", argIdx))
		args = append(args, r)
		argIdx++
	}
	if m := strings.TrimSpace(filter.AssignmentMethod); m != "" {
		where = append(where, fmt.Sprintf("l.assignment_method = $%d", argIdx))
		args = append(args, m)
		argIdx++
	}
	if filter.MinRelevance != nil {
		where = append(where, fmt.Sprintf("l.relevance_score >= $%d", argIdx))
		args = append(args, *filter.MinRelevance)
		argIdx++
	}
	if filter.InputRecordID != nil {
		where = append(where, fmt.Sprintf("l.input_record_id = $%d", argIdx))
		args = append(args, *filter.InputRecordID)
		argIdx++
	}

	whereSQL := strings.Join(where, " AND ")

	// Facets across all artifact types for the topic scope (ignoring artifact_type filter so UI chips stay populated).
	facets := []TopicArtifactFacet{}
	facetRows, err := s.DB.QueryContext(ctx, `
		SELECT artifact_type, COUNT(*) AS cnt
		FROM kb.topic_artifact_links
		WHERE tenant_id = $1 AND canonical_topic_id = ANY($2) AND status = $3
		GROUP BY artifact_type
		ORDER BY cnt DESC, artifact_type ASC
	`, tenant, stringArrayParam(topicIDs), status)
	if err != nil {
		return TopicCollectionResult{}, fmt.Errorf("query topic collection facets: %w (MID-20261211-57)", err)
	}
	for facetRows.Next() {
		var f TopicArtifactFacet
		if scanErr := facetRows.Scan(&f.ArtifactType, &f.Count); scanErr == nil {
			facets = append(facets, f)
		}
	}
	facetRows.Close()

	var total int64
	if err := s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM kb.topic_artifact_links l WHERE "+whereSQL, args...).Scan(&total); err != nil {
		return TopicCollectionResult{}, fmt.Errorf("count topic collection: %w (MID-20261211-71)", err)
	}

	orderBy := "l.relevance_score DESC, l.id DESC"
	switch strings.TrimSpace(filter.SortBy) {
	case "updated_at":
		orderBy = "l.updated_at DESC, l.id DESC"
	case "artifact_type":
		orderBy = "l.artifact_type ASC, l.relevance_score DESC, l.id DESC"
	}

	query := fmt.Sprintf(`
		SELECT l.id, l.tenant_id, l.canonical_topic_id, l.artifact_type, l.artifact_id, l.input_record_id,
		       l.role, l.relevance_score, l.assignment_method, l.is_semantic_auto_link, l.status,
		       l.evidence, l.assigned_by, l.reviewed_by, l.reviewed_at, l.created_at, l.updated_at
		FROM kb.topic_artifact_links l
		WHERE %s
		ORDER BY %s
		LIMIT $%d OFFSET $%d
	`, whereSQL, orderBy, argIdx, argIdx+1)
	args = append(args, limit, offset)

	rows, err := s.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return TopicCollectionResult{}, fmt.Errorf("list topic artifacts: %w (MID-20261211-94)", err)
	}
	defer rows.Close()

	items := make([]TopicArtifactLink, 0)
	for rows.Next() {
		var item TopicArtifactLink
		var evRaw []byte
		var inputRec sql.NullInt64
		var revBy sql.NullString
		var revAt sql.NullTime
		if err := rows.Scan(
			&item.ID, &item.TenantID, &item.CanonicalTopicID, &item.ArtifactType, &item.ArtifactID, &inputRec,
			&item.Role, &item.RelevanceScore, &item.AssignmentMethod, &item.IsSemanticAutoLink, &item.Status,
			&evRaw, &item.AssignedBy, &revBy, &revAt, &item.CreatedAt, &item.UpdatedAt,
		); err != nil {
			return TopicCollectionResult{}, fmt.Errorf("scan topic artifact link: %w (MID-20261211-11)", err)
		}
		if inputRec.Valid {
			v := inputRec.Int64
			item.InputRecordID = &v
		}
		if revBy.Valid {
			item.ReviewedBy = revBy.String
		}
		if revAt.Valid {
			t := revAt.Time
			item.ReviewedAt = &t
		}
		if len(evRaw) > 0 {
			_ = json.Unmarshal(evRaw, &item.Evidence)
		}
		if item.CanonicalTopicID != topicID {
			item.ViaTopicID = item.CanonicalTopicID
		}
		items = append(items, item)
	}

	return TopicCollectionResult{
		CanonicalTopicID: topicID,
		Items:            items,
		Facets:           facets,
		Total:            total,
	}, nil
}

// ListArtifactTopics returns all active Canonical Topics bound to a specific artifact.
func (s *Store) ListArtifactTopics(ctx context.Context, tenantID, artifactType, artifactID, preferredLang string) ([]TopicArtifactLink, error) {
	if s.DB == nil {
		return nil, fmt.Errorf("database handle is nil (MID-20261211-41)")
	}
	tenant := normalizeTenant(tenantID)
	artType, err := validateArtifactType(artifactType)
	if err != nil {
		return nil, err
	}
	artID := strings.TrimSpace(artifactID)
	if artID == "" {
		return nil, fmt.Errorf("artifact_id is required (MID-20261211-50)")
	}
	prefLang := NormalizeLang(preferredLang)
	if prefLang == "" {
		prefLang = s.defaultLang()
	}

	rows, err := s.DB.QueryContext(ctx, `
		SELECT l.id, l.tenant_id, l.canonical_topic_id, COALESCE(t.status, ''),
		       l.artifact_type, l.artifact_id, l.input_record_id,
		       l.role, l.relevance_score, l.assignment_method, l.is_semantic_auto_link, l.status,
		       l.evidence, l.assigned_by, l.reviewed_by, l.reviewed_at, l.created_at, l.updated_at
		FROM kb.topic_artifact_links l
		LEFT JOIN kb.ontology_terms_current t
		  ON t.tenant_id = l.tenant_id AND t.term_id = l.canonical_topic_id AND t.term_kind = $4
		WHERE l.tenant_id = $1 AND l.artifact_type = $2 AND l.artifact_id = $3 AND l.status = 'active'
		ORDER BY
			CASE l.role WHEN 'primary' THEN 0 WHEN 'secondary' THEN 1 ELSE 2 END ASC,
			l.relevance_score DESC, l.id ASC
	`, tenant, artType, artID, TermKindTopic)
	if err != nil {
		return nil, fmt.Errorf("list artifact topics: %w (MID-20261211-72)", err)
	}
	defer rows.Close()

	out := make([]TopicArtifactLink, 0)
	for rows.Next() {
		var item TopicArtifactLink
		var evRaw []byte
		var inputRec sql.NullInt64
		var revBy sql.NullString
		var revAt sql.NullTime
		if err := rows.Scan(
			&item.ID, &item.TenantID, &item.CanonicalTopicID, &item.TopicStatus,
			&item.ArtifactType, &item.ArtifactID, &inputRec,
			&item.Role, &item.RelevanceScore, &item.AssignmentMethod, &item.IsSemanticAutoLink, &item.Status,
			&evRaw, &item.AssignedBy, &revBy, &revAt, &item.CreatedAt, &item.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan artifact topic: %w (MID-20261211-90)", err)
		}
		if inputRec.Valid {
			v := inputRec.Int64
			item.InputRecordID = &v
		}
		if revBy.Valid {
			item.ReviewedBy = revBy.String
		}
		if revAt.Valid {
			t := revAt.Time
			item.ReviewedAt = &t
		}
		if len(evRaw) > 0 {
			_ = json.Unmarshal(evRaw, &item.Evidence)
		}
		labels, _ := s.loadLabelsForTerm(ctx, s.DB, tenant, item.CanonicalTopicID)
		dispLbl, _ := SelectDisplayLabel(labels, prefLang, s.defaultLang())
		disp := dispLbl.Label
		if disp == "" {
			disp = item.CanonicalTopicID
		}
		item.TopicLabel = disp
		out = append(out, item)
	}
	return out, nil
}

// FindRelatedArtifactsByTopic executes an IDF-weighted 2-hop traversal over
// kb.topic_artifact_links (Confirmed Decision #3: Option A).
func (s *Store) FindRelatedArtifactsByTopic(
	ctx context.Context,
	tenantID, artifactType, artifactID string,
	targetArtifactTypes []string,
	preferredLang string,
	limit int,
) ([]RelatedArtifactItem, error) {
	if s.DB == nil {
		return nil, fmt.Errorf("database handle is nil (MID-20261211-24)")
	}
	tenant := normalizeTenant(tenantID)
	artType, err := validateArtifactType(artifactType)
	if err != nil {
		return nil, err
	}
	artID := strings.TrimSpace(artifactID)
	if artID == "" {
		return nil, fmt.Errorf("artifact_id is required (MID-20261211-33)")
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	prefLang := NormalizeLang(preferredLang)
	if prefLang == "" {
		prefLang = s.defaultLang()
	}

	// Total distinct artifacts bound in tenant for IDF denominator.
	var totalArtifacts float64
	_ = s.DB.QueryRowContext(ctx, `
		SELECT GREATEST(COUNT(DISTINCT (artifact_type || ':' || artifact_id)), 1)::double precision
		FROM kb.topic_artifact_links
		WHERE tenant_id = $1 AND status = 'active'
	`, tenant).Scan(&totalArtifacts)
	if totalArtifacts < 1 {
		totalArtifacts = 1
	}

	// 2-hop join fetching candidate co-topic pairs with per-topic df.
	targetFilter := ""
	args := []any{tenant, artType, artID}
	if len(targetArtifactTypes) > 0 {
		clean := make([]string, 0, len(targetArtifactTypes))
		for _, t := range targetArtifactTypes {
			if st := strings.TrimSpace(t); st != "" {
				clean = append(clean, st)
			}
		}
		if len(clean) > 0 {
			targetFilter = "AND b.artifact_type = ANY($4)"
			args = append(args, stringArrayParam(clean))
		}
	}

	query := fmt.Sprintf(`
		WITH src AS (
			SELECT canonical_topic_id, role, relevance_score
			FROM kb.topic_artifact_links
			WHERE tenant_id = $1 AND artifact_type = $2 AND artifact_id = $3 AND status = 'active'
		),
		topic_df AS (
			SELECT canonical_topic_id, COUNT(*)::double precision AS df
			FROM kb.topic_artifact_links
			WHERE tenant_id = $1 AND status = 'active'
			  AND canonical_topic_id IN (SELECT canonical_topic_id FROM src)
			GROUP BY canonical_topic_id
		)
		SELECT b.artifact_type, b.artifact_id, b.input_record_id,
		       src.canonical_topic_id, src.role, src.relevance_score,
		       b.role, b.relevance_score, COALESCE(td.df, 1)
		FROM src
		JOIN kb.topic_artifact_links b
		  ON b.tenant_id = $1
		 AND b.canonical_topic_id = src.canonical_topic_id
		 AND b.status = 'active'
		 AND NOT (b.artifact_type = $2 AND b.artifact_id = $3)
		LEFT JOIN topic_df td ON td.canonical_topic_id = src.canonical_topic_id
		WHERE 1=1 %s
	`, targetFilter)

	rows, err := s.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query 2-hop co-topic artifacts: %w (MID-20261211-94)", err)
	}
	defer rows.Close()

	type aggKey struct {
		artType string
		artID   string
	}
	aggMap := make(map[aggKey]*RelatedArtifactItem)
	labelCache := make(map[string]string)

	for rows.Next() {
		var bType, bID, topicID, srcRole, bRole string
		var srcRel, bRel, df float64
		var bRec sql.NullInt64
		if err := rows.Scan(&bType, &bID, &bRec, &topicID, &srcRole, &srcRel, &bRole, &bRel, &df); err != nil {
			return nil, fmt.Errorf("scan 2-hop co-topic row: %w (MID-20261211-12)", err)
		}
		idf := math.Log(1.0 + totalArtifacts/(1.0+df))
		wSrc := srcRel * NormalizeRoleWeight(srcRole)
		wDst := bRel * NormalizeRoleWeight(bRole)
		contrib := roundScore(wSrc * wDst * idf)

		disp, ok := labelCache[topicID]
		if !ok {
			labels, _ := s.loadLabelsForTerm(ctx, s.DB, tenant, topicID)
			dispLbl, _ := SelectDisplayLabel(labels, prefLang, s.defaultLang())
			disp = dispLbl.Label
			if disp == "" {
				disp = topicID
			}
			labelCache[topicID] = disp
		}

		k := aggKey{artType: bType, artID: bID}
		entry, exists := aggMap[k]
		if !exists {
			var recPtr *int64
			if bRec.Valid {
				v := bRec.Int64
				recPtr = &v
			}
			entry = &RelatedArtifactItem{
				ArtifactType:  bType,
				ArtifactID:    bID,
				InputRecordID: recPtr,
				SharedTopics:  []SharedTopicSummary{},
			}
			aggMap[k] = entry
		}
		entry.Score = roundScore(entry.Score + contrib)
		entry.SharedTopics = append(entry.SharedTopics, SharedTopicSummary{
			CanonicalTopicID: topicID,
			DisplayLabel:     disp,
			IDF:              roundScore(idf),
			Contribution:     contrib,
		})
	}

	out := make([]RelatedArtifactItem, 0, len(aggMap))
	for _, entry := range aggMap {
		sort.Slice(entry.SharedTopics, func(i, j int) bool {
			return entry.SharedTopics[i].Contribution > entry.SharedTopics[j].Contribution
		})
		out = append(out, *entry)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		if out[i].ArtifactType != out[j].ArtifactType {
			return out[i].ArtifactType < out[j].ArtifactType
		}
		return out[i].ArtifactID < out[j].ArtifactID
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// refreshTopicArtifactCountsTx recomputes kb.topic_artifact_counts for the given topic IDs.
func (s *Store) refreshTopicArtifactCountsTx(ctx context.Context, tx *sql.Tx, tenant string, topicIDs []string) error {
	if len(topicIDs) == 0 {
		return nil
	}
	_, err := tx.ExecContext(ctx, `
		DELETE FROM kb.topic_artifact_counts
		WHERE tenant_id = $1 AND canonical_topic_id = ANY($2)
	`, tenant, stringArrayParam(topicIDs))
	if err != nil {
		return fmt.Errorf("clear topic_artifact_counts: %w (MID-20261211-88)", err)
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO kb.topic_artifact_counts (tenant_id, canonical_topic_id, artifact_type, active_count, updated_at)
		SELECT tenant_id, canonical_topic_id, artifact_type, COUNT(*), NOW()
		FROM kb.topic_artifact_links
		WHERE tenant_id = $1 AND canonical_topic_id = ANY($2) AND status = 'active'
		GROUP BY tenant_id, canonical_topic_id, artifact_type
	`, tenant, stringArrayParam(topicIDs))
	if err != nil {
		return fmt.Errorf("recompute topic_artifact_counts: %w (MID-20261211-98)", err)
	}
	return nil
}

// propagateLinksOnMergeTx re-points kb.topic_artifact_links from sourceTermID -> targetTermID,
// deduplicating collisions per the precedence rules in 20261211-03-rqmt.
func (s *Store) propagateLinksOnMergeTx(ctx context.Context, tx *sql.Tx, tenant, sourceTermID, targetTermID string) error {
	// 1. Merge colliding rows (where target already links to the same artifact).
	_, err := tx.ExecContext(ctx, `
		UPDATE kb.topic_artifact_links dst
		SET role = CASE
				WHEN dst.role = 'primary' OR src.role = 'primary' THEN 'primary'
				WHEN dst.role = 'secondary' OR src.role = 'secondary' THEN 'secondary'
				ELSE 'mentioned'
			END,
			relevance_score = GREATEST(dst.relevance_score, src.relevance_score),
			assignment_method = CASE
				WHEN dst.assignment_method = 'manual' OR src.assignment_method = 'manual' THEN 'manual'
				ELSE dst.assignment_method
			END,
			status = CASE
				WHEN dst.assignment_method = 'manual' AND dst.status = 'active' THEN 'active'
				WHEN dst.status = 'suppressed' OR src.status = 'suppressed' THEN 'suppressed'
				ELSE 'active'
			END,
			evidence = COALESCE(dst.evidence, '{}'::jsonb) || COALESCE(src.evidence, '{}'::jsonb),
			updated_at = NOW()
		FROM kb.topic_artifact_links src
		WHERE src.tenant_id = $1 AND src.canonical_topic_id = $2
		  AND dst.tenant_id = $1 AND dst.canonical_topic_id = $3
		  AND dst.artifact_type = src.artifact_type
		  AND dst.artifact_id = src.artifact_id
	`, tenant, sourceTermID, targetTermID)
	if err != nil {
		return fmt.Errorf("merge colliding topic_artifact_links: %w (MID-20261211-36)", err)
	}
	// 2. Delete the now-merged duplicate rows on source.
	_, err = tx.ExecContext(ctx, `
		DELETE FROM kb.topic_artifact_links src
		USING kb.topic_artifact_links dst
		WHERE src.tenant_id = $1 AND src.canonical_topic_id = $2
		  AND dst.tenant_id = $1 AND dst.canonical_topic_id = $3
		  AND dst.artifact_type = src.artifact_type
		  AND dst.artifact_id = src.artifact_id
	`, tenant, sourceTermID, targetTermID)
	if err != nil {
		return fmt.Errorf("delete merged duplicate topic_artifact_links: %w (MID-20261211-48)", err)
	}
	// 3. Re-point remaining non-colliding links to target.
	_, err = tx.ExecContext(ctx, `
		UPDATE kb.topic_artifact_links
		SET canonical_topic_id = $3, updated_at = NOW()
		WHERE tenant_id = $1 AND canonical_topic_id = $2
	`, tenant, sourceTermID, targetTermID)
	if err != nil {
		return fmt.Errorf("repoint topic_artifact_links on merge: %w (MID-20261211-57)", err)
	}
	return s.refreshTopicArtifactCountsTx(ctx, tx, tenant, []string{sourceTermID, targetTermID})
}

// handleLinksOnRejectTx unlinks or remaps kb.topic_artifact_links when a topic is rejected.
func (s *Store) handleLinksOnRejectTx(ctx context.Context, tx *sql.Tx, tenant, termID, remapTo string, unlink bool) error {
	if remapTo != "" {
		return s.propagateLinksOnMergeTx(ctx, tx, tenant, termID, remapTo)
	}
	if unlink {
		if _, err := tx.ExecContext(ctx, `
			DELETE FROM kb.topic_artifact_links
			WHERE tenant_id = $1 AND canonical_topic_id = $2
		`, tenant, termID); err != nil {
			return fmt.Errorf("unlink topic_artifact_links on reject: %w (MID-20261211-72)", err)
		}
		return s.refreshTopicArtifactCountsTx(ctx, tx, tenant, []string{termID})
	}
	return nil
}

func mapKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// stringArrayParam formats a Go []string as a PostgreSQL text[] literal safely via pq.Array-compatible syntax.
func stringArrayParam(vals []string) any {
	if len(vals) == 0 {
		return "{}"
	}
	var b strings.Builder
	b.WriteByte('{')
	for i, v := range vals {
		if i > 0 {
			b.WriteByte(',')
		}
		escaped := strings.ReplaceAll(v, `\`, `\\`)
		escaped = strings.ReplaceAll(escaped, `"`, `\"`)
		b.WriteByte('"')
		b.WriteString(escaped)
		b.WriteByte('"')
	}
	b.WriteByte('}')
	return b.String()
}

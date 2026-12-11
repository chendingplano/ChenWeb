package topics

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Blended recommendation weights per relation family (20261211-03-rqmt).
var blendedFamilyBoost = map[string]float64{
	RelationFamilyWorkflow:     1.20,
	RelationFamilyLogical:      1.10,
	RelationFamilyBehavioral:   1.05,
	RelationFamilyCoOccurrence: 0.95,
	RelationFamilySemantic:     0.90,
	RelationFamilyLexical:      0.85,
	RelationFamilyTaxonomic:    0.80,
}

func explainabilityTagForRelation(rel TopicRelation) string {
	switch rel.RelationKind {
	case RelKindNextStep:
		if rel.ContextKey != "" {
			return fmt.Sprintf("Next step (%s)", rel.ContextKey)
		}
		return "Next step in workflow"
	case RelKindPreviousStep:
		return "Previous step in workflow"
	case RelKindAlternativeTo:
		return "Alternative workflow path"
	case RelKindFallbackFor:
		return "Fallback path"
	case RelKindBroader:
		return "Broader topic"
	case RelKindNarrower:
		return "Narrower sub-topic"
	case RelKindSharedKeywords:
		if cnt, ok := rel.Evidence["shared_count"]; ok {
			return fmt.Sprintf("Shares %v keywords", cnt)
		}
		return "Shares keywords"
	case RelKindSemanticallySimilar:
		return fmt.Sprintf("Semantically similar (%.0f%%)", rel.Weight*100)
	case RelKindCoOccursWith:
		if cnt, ok := rel.Evidence["co_occurrence_count"]; ok {
			return fmt.Sprintf("Co-occurs on %v artifacts", cnt)
		}
		return "Co-occurs across artifacts"
	case RelKindCoViewedWith:
		return "Frequently viewed together"
	case RelKindFollowedByView:
		return "Often viewed next"
	default:
		return strings.ReplaceAll(rel.RelationKind, "_", " ")
	}
}

// CreateTopicRelation creates or updates a typed edge between two Canonical Topics,
// enforcing symmetric ordering, no self-loops, and DAG acyclicity for hierarchical/prerequisite kinds.
func (s *Store) CreateTopicRelation(ctx context.Context, req CreateTopicRelationRequest) (TopicRelation, error) {
	if s.DB == nil {
		return TopicRelation{}, fmt.Errorf("database handle is nil (MID-20261211-62)")
	}
	tenant := normalizeTenant(req.TenantID)
	kind := strings.TrimSpace(req.RelationKind)
	family, err := RelationFamilyForKind(kind)
	if err != nil {
		return TopicRelation{}, err
	}

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return TopicRelation{}, fmt.Errorf("begin create topic relation tx: %w (MID-20261211-73)", err)
	}
	defer tx.Rollback()

	subjID, err := s.followRedirect(ctx, tx, tenant, strings.TrimSpace(req.SubjectTermID))
	if err != nil {
		return TopicRelation{}, fmt.Errorf("resolve subject topic redirect: %w (MID-20261211-79)", err)
	}
	objID, err := s.followRedirect(ctx, tx, tenant, strings.TrimSpace(req.ObjectTermID))
	if err != nil {
		return TopicRelation{}, fmt.Errorf("resolve object topic redirect: %w (MID-20261211-83)", err)
	}
	if subjID == "" || objID == "" {
		return TopicRelation{}, fmt.Errorf("subject_term_id and object_term_id are required (MID-20261211-86)")
	}
	if subjID == objID {
		return TopicRelation{}, fmt.Errorf("cannot relate a topic to itself (MID-20261211-89)")
	}

	// Canonical ordering for symmetric kinds.
	if IsSymmetricRelationKind(kind) && subjID > objID {
		subjID, objID = objID, subjID
	}

	// Verify both topics exist in tenant.
	var foundCount int
	if err := tx.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM kb.ontology_terms_current
		WHERE tenant_id = $1 AND term_kind = $2 AND term_id IN ($3, $4)
	`, tenant, TermKindTopic, subjID, objID).Scan(&foundCount); err != nil {
		return TopicRelation{}, fmt.Errorf("verify relation topic endpoints: %w (MID-20261211-04)", err)
	}
	if foundCount < 2 {
		return TopicRelation{}, fmt.Errorf("both subject_term_id and object_term_id must exist as topics in tenant %q (MID-20261211-07)", tenant)
	}

	// DAG cycle check for acyclic kinds (broader/narrower, part_of/has_part, prerequisite_of/depends_on).
	if IsAcyclicRelationKind(kind) {
		hasCycle, cErr := s.wouldCreateCycleTx(ctx, tx, tenant, subjID, objID, kind)
		if cErr != nil {
			return TopicRelation{}, cErr
		}
		if hasCycle {
			return TopicRelation{}, fmt.Errorf("adding %s edge (%s -> %s) would create a cycle (MID-20261211-18)", kind, subjID, objID)
		}
	}

	weight := 1.0
	if req.Weight != nil {
		weight = clampUnit(*req.Weight)
	}
	confidence := 1.0
	if req.Confidence != nil {
		confidence = clampUnit(*req.Confidence)
	}
	source := strings.TrimSpace(req.Source)
	if source == "" {
		source = RelSourceManual
	}
	status := strings.TrimSpace(req.Status)
	if status == "" {
		status = RelStatusActive
	}
	contextKey := strings.TrimSpace(req.ContextKey)
	evBytes := []byte("{}")
	if len(req.Evidence) > 0 {
		evBytes, _ = json.Marshal(req.Evidence)
	}
	actor := strings.TrimSpace(req.Actor)

	var rel TopicRelation
	var evOut []byte
	var compAt, expAt, revAt sql.NullTime
	var revBy sql.NullString
	err = tx.QueryRowContext(ctx, `
		INSERT INTO kb.ontology_topic_relations (
			tenant_id, subject_term_id, relation_family, relation_kind, object_term_id,
			context_key, weight, confidence, source, status, evidence, created_by
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11::jsonb, $12)
		ON CONFLICT (tenant_id, subject_term_id, relation_kind, object_term_id, context_key)
		DO UPDATE SET
			relation_family = EXCLUDED.relation_family,
			weight = EXCLUDED.weight,
			confidence = EXCLUDED.confidence,
			source = CASE WHEN EXCLUDED.source = 'manual' THEN 'manual' ELSE kb.ontology_topic_relations.source END,
			status = CASE
				WHEN EXCLUDED.source = 'manual' THEN EXCLUDED.status
				WHEN kb.ontology_topic_relations.status = 'suppressed' THEN 'suppressed'
				ELSE EXCLUDED.status
			END,
			evidence = COALESCE(kb.ontology_topic_relations.evidence, '{}'::jsonb) || EXCLUDED.evidence,
			updated_at = NOW()
		RETURNING id, tenant_id, subject_term_id, object_term_id, relation_family, relation_kind,
		          context_key, weight, confidence, source, status, evidence,
		          computed_at, expires_at, created_by, reviewed_by, reviewed_at, created_at, updated_at
	`, tenant, subjID, family, kind, objID, contextKey, weight, confidence, source, status, string(evBytes), actor).Scan(
		&rel.ID, &rel.TenantID, &rel.SubjectTermID, &rel.ObjectTermID, &rel.RelationFamily, &rel.RelationKind,
		&rel.ContextKey, &rel.Weight, &rel.Confidence, &rel.Source, &rel.Status, &evOut,
		&compAt, &expAt, &rel.CreatedBy, &revBy, &revAt, &rel.CreatedAt, &rel.UpdatedAt,
	)
	if err != nil {
		return TopicRelation{}, fmt.Errorf("upsert topic relation: %w (MID-20261211-76)", err)
	}
	if len(evOut) > 0 {
		_ = json.Unmarshal(evOut, &rel.Evidence)
	}
	if compAt.Valid {
		t := compAt.Time
		rel.ComputedAt = &t
	}
	if expAt.Valid {
		t := expAt.Time
		rel.ExpiresAt = &t
	}
	if revBy.Valid {
		rel.ReviewedBy = revBy.String
	}
	if revAt.Valid {
		t := revAt.Time
		rel.ReviewedAt = &t
	}

	_ = s.recordRevision(ctx, tx, tenant, subjID, "relation_upsert", actor, kind, map[string]any{
		"relation_id":     rel.ID,
		"relation_kind":   kind,
		"object_term_id":  objID,
		"context_key":     contextKey,
		"relation_family": family,
	})

	if err := tx.Commit(); err != nil {
		return TopicRelation{}, fmt.Errorf("commit create topic relation tx: %w (MID-20261211-05)", err)
	}
	rel.ExplainabilityTag = explainabilityTagForRelation(rel)
	return rel, nil
}

// wouldCreateCycleTx checks whether adding subjID -> objID along kind (or its inverse)
// creates a directed cycle in the active DAG.
func (s *Store) wouldCreateCycleTx(ctx context.Context, tx *sql.Tx, tenant, subjID, objID, kind string) (bool, error) {
	inv := InverseRelationKind(kind)
	var exists bool
	err := tx.QueryRowContext(ctx, `
		WITH RECURSIVE reach(term_id, depth) AS (
			SELECT $2::text, 0
			UNION ALL
			SELECT CASE
				WHEN r.relation_kind = $4 THEN r.object_term_id
				ELSE r.subject_term_id
			END, reach.depth + 1
			FROM reach
			JOIN kb.ontology_topic_relations r
			  ON r.tenant_id = $1
			 AND r.status = 'active'
			 AND (
				(r.relation_kind = $4 AND r.subject_term_id = reach.term_id)
				OR ($5 <> '' AND r.relation_kind = $5 AND r.object_term_id = reach.term_id)
			 )
			WHERE reach.depth < 16
		)
		SELECT EXISTS(SELECT 1 FROM reach WHERE term_id = $3)
	`, tenant, objID, subjID, kind, inv).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check topic relation cycle: %w (MID-20261211-40)", err)
	}
	return exists, nil
}

// UpdateTopicRelation confirms/promotes, edits weight/evidence, or suppresses a relation.
func (s *Store) UpdateTopicRelation(ctx context.Context, req UpdateTopicRelationRequest) (TopicRelation, error) {
	if s.DB == nil {
		return TopicRelation{}, fmt.Errorf("database handle is nil (MID-20261211-48)")
	}
	if req.RelationID <= 0 {
		return TopicRelation{}, fmt.Errorf("relation_id must be positive (MID-20261211-51)")
	}
	tenant := normalizeTenant(req.TenantID)

	var rel TopicRelation
	var evRaw []byte
	var compAt, expAt, revAt sql.NullTime
	var revBy sql.NullString
	err := s.DB.QueryRowContext(ctx, `
		SELECT id, tenant_id, subject_term_id, object_term_id, relation_family, relation_kind,
		       context_key, weight, confidence, source, status, evidence,
		       computed_at, expires_at, created_by, reviewed_by, reviewed_at, created_at, updated_at
		FROM kb.ontology_topic_relations
		WHERE id = $1 AND tenant_id = $2
	`, req.RelationID, tenant).Scan(
		&rel.ID, &rel.TenantID, &rel.SubjectTermID, &rel.ObjectTermID, &rel.RelationFamily, &rel.RelationKind,
		&rel.ContextKey, &rel.Weight, &rel.Confidence, &rel.Source, &rel.Status, &evRaw,
		&compAt, &expAt, &rel.CreatedBy, &revBy, &revAt, &rel.CreatedAt, &rel.UpdatedAt,
	)
	if err == sql.ErrNoRows {
		return TopicRelation{}, fmt.Errorf("topic relation %d not found (MID-20261211-72)", req.RelationID)
	}
	if err != nil {
		return TopicRelation{}, fmt.Errorf("query topic relation %d: %w (MID-20261211-75)", req.RelationID, err)
	}

	nextWeight := rel.Weight
	if req.Weight != nil {
		nextWeight = clampUnit(*req.Weight)
	}
	nextConf := rel.Confidence
	if req.Confidence != nil {
		nextConf = clampUnit(*req.Confidence)
	}
	nextStatus := rel.Status
	if st := strings.TrimSpace(req.Status); st != "" {
		if st != RelStatusActive && st != RelStatusProposed && st != RelStatusSuppressed {
			return TopicRelation{}, fmt.Errorf("unsupported relation status %q (MID-20261211-89)", st)
		}
		nextStatus = st
	}
	nextSource := rel.Source
	if req.Confirm {
		nextStatus = RelStatusActive
		nextSource = RelSourceManual
	}
	evPatch := []byte("{}")
	if len(req.Evidence) > 0 {
		evPatch, _ = json.Marshal(req.Evidence)
	}
	actor := strings.TrimSpace(req.Actor)

	err = s.DB.QueryRowContext(ctx, `
		UPDATE kb.ontology_topic_relations
		SET weight = $1,
		    confidence = $2,
		    status = $3,
		    source = $4,
		    evidence = COALESCE(evidence, '{}'::jsonb) || $5::jsonb,
		    reviewed_by = CASE WHEN $6 <> '' THEN $6 ELSE reviewed_by END,
		    reviewed_at = CASE WHEN $6 <> '' THEN NOW() ELSE reviewed_at END,
		    updated_at = NOW()
		WHERE id = $7 AND tenant_id = $8
		RETURNING weight, confidence, status, source, evidence, reviewed_by, reviewed_at, updated_at
	`, nextWeight, nextConf, nextStatus, nextSource, string(evPatch), actor, req.RelationID, tenant).Scan(
		&rel.Weight, &rel.Confidence, &rel.Status, &rel.Source, &evRaw, &revBy, &revAt, &rel.UpdatedAt,
	)
	if err != nil {
		return TopicRelation{}, fmt.Errorf("update topic relation %d: %w (MID-20261211-21)", req.RelationID, err)
	}
	if len(evRaw) > 0 {
		_ = json.Unmarshal(evRaw, &rel.Evidence)
	}
	if revBy.Valid {
		rel.ReviewedBy = revBy.String
	}
	if revAt.Valid {
		t := revAt.Time
		rel.ReviewedAt = &t
	}
	rel.ExplainabilityTag = explainabilityTagForRelation(rel)
	return rel, nil
}

// DeleteTopicRelation removes a relation edge permanently (curator action).
func (s *Store) DeleteTopicRelation(ctx context.Context, tenantID string, relationID int64) error {
	if s.DB == nil {
		return fmt.Errorf("database handle is nil (MID-20261211-40)")
	}
	tenant := normalizeTenant(tenantID)
	res, err := s.DB.ExecContext(ctx, `
		DELETE FROM kb.ontology_topic_relations
		WHERE id = $1 AND tenant_id = $2
	`, relationID, tenant)
	if err != nil {
		return fmt.Errorf("delete topic relation %d: %w (MID-20261211-49)", relationID, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("topic relation %d not found (MID-20261211-52)", relationID)
	}
	return nil
}

// ListTopicRelations returns relations for a topic in either filtered mode or blended recommendation mode.
func (s *Store) ListTopicRelations(ctx context.Context, filter ListTopicRelationsFilter) ([]TopicRelation, error) {
	if s.DB == nil {
		return nil, fmt.Errorf("database handle is nil (MID-20261211-60)")
	}
	tenant := normalizeTenant(filter.TenantID)
	termID, err := s.followRedirect(ctx, s.DB, tenant, strings.TrimSpace(filter.TermID))
	if err != nil {
		return nil, fmt.Errorf("resolve topic redirect: %w (MID-20261211-65)", err)
	}
	if termID == "" {
		return nil, fmt.Errorf("term_id is required (MID-20261211-68)")
	}
	status := strings.TrimSpace(filter.Status)
	if status == "" {
		status = RelStatusActive
	}
	limit := filter.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	prefLang := NormalizeLang(filter.PreferredLang)
	if prefLang == "" {
		prefLang = s.defaultLang()
	}

	where := []string{
		"r.tenant_id = $1",
		"(r.subject_term_id = $2 OR r.object_term_id = $2)",
	}
	args := []any{tenant, termID}
	argIdx := 3

	if status != "all" {
		where = append(where, fmt.Sprintf("r.status = $%d", argIdx))
		args = append(args, status)
		argIdx++
	}
	if fam := strings.TrimSpace(filter.Family); fam != "" {
		where = append(where, fmt.Sprintf("r.relation_family = $%d", argIdx))
		args = append(args, fam)
		argIdx++
	}
	if kind := strings.TrimSpace(filter.Kind); kind != "" {
		where = append(where, fmt.Sprintf("r.relation_kind = $%d", argIdx))
		args = append(args, kind)
		argIdx++
	}
	if ck := strings.TrimSpace(filter.ContextKey); ck != "" {
		where = append(where, fmt.Sprintf("r.context_key = $%d", argIdx))
		args = append(args, ck)
		argIdx++
	}

	query := fmt.Sprintf(`
		SELECT r.id, r.tenant_id, r.subject_term_id, r.object_term_id,
		       r.relation_family, r.relation_kind, r.context_key,
		       r.weight, r.confidence, r.source, r.status, r.evidence,
		       r.computed_at, r.expires_at, r.created_by, r.reviewed_by, r.reviewed_at,
		       r.created_at, r.updated_at
		FROM kb.ontology_topic_relations r
		WHERE %s
		ORDER BY r.weight DESC, r.confidence DESC, r.id DESC
		LIMIT $%d
	`, strings.Join(where, " AND "), argIdx)
	args = append(args, limit)

	rows, err := s.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list topic relations: %w (MID-20261211-24)", err)
	}
	defer rows.Close()

	out := make([]TopicRelation, 0)
	labelCache := make(map[string]string)
	statusCache := make(map[string]string)

	for rows.Next() {
		var rel TopicRelation
		var evRaw []byte
		var compAt, expAt, revAt sql.NullTime
		var revBy sql.NullString
		if err := rows.Scan(
			&rel.ID, &rel.TenantID, &rel.SubjectTermID, &rel.ObjectTermID,
			&rel.RelationFamily, &rel.RelationKind, &rel.ContextKey,
			&rel.Weight, &rel.Confidence, &rel.Source, &rel.Status, &evRaw,
			&compAt, &expAt, &rel.CreatedBy, &revBy, &revAt,
			&rel.CreatedAt, &rel.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan topic relation: %w (MID-20261211-45)", err)
		}
		if len(evRaw) > 0 {
			_ = json.Unmarshal(evRaw, &rel.Evidence)
		}
		if compAt.Valid {
			t := compAt.Time
			rel.ComputedAt = &t
		}
		if expAt.Valid {
			t := expAt.Time
			rel.ExpiresAt = &t
		}
		if revBy.Valid {
			rel.ReviewedBy = revBy.String
		}
		if revAt.Valid {
			t := revAt.Time
			rel.ReviewedAt = &t
		}

		// Determine direction & other endpoint from the perspective of termID.
		if IsSymmetricRelationKind(rel.RelationKind) {
			rel.Direction = "symmetric"
			if rel.SubjectTermID == termID {
				rel.RelatedTermID = rel.ObjectTermID
			} else {
				rel.RelatedTermID = rel.SubjectTermID
			}
		} else if rel.SubjectTermID == termID {
			rel.Direction = "outgoing"
			rel.RelatedTermID = rel.ObjectTermID
		} else {
			rel.Direction = "incoming"
			rel.RelatedTermID = rel.SubjectTermID
		}

		disp, ok := labelCache[rel.RelatedTermID]
		if !ok {
			labels, _ := s.loadLabelsForTerm(ctx, s.DB, tenant, rel.RelatedTermID)
			dispLbl, _ := SelectDisplayLabel(labels, prefLang, s.defaultLang())
			disp = dispLbl.Label
			if disp == "" {
				disp = rel.RelatedTermID
			}
			labelCache[rel.RelatedTermID] = disp

			var st string
			_ = s.DB.QueryRowContext(ctx, `
				SELECT status FROM kb.ontology_terms_current
				WHERE tenant_id = $1 AND term_id = $2 AND term_kind = $3
			`, tenant, rel.RelatedTermID, TermKindTopic).Scan(&st)
			statusCache[rel.RelatedTermID] = st
		}
		rel.RelatedLabel = disp
		rel.RelatedStatus = statusCache[rel.RelatedTermID]
		rel.ExplainabilityTag = explainabilityTagForRelation(rel)

		boost := blendedFamilyBoost[rel.RelationFamily]
		if boost == 0 {
			boost = 0.85
		}
		curatedBonus := 0.0
		if rel.Source == RelSourceManual || rel.Source == RelSourceImport {
			curatedBonus = 0.10
		}
		rel.BlendedScore = roundScore(rel.Weight*rel.Confidence*boost + curatedBonus)
		out = append(out, rel)
	}

	if filter.Blended {
		sort.Slice(out, func(i, j int) bool {
			if out[i].BlendedScore != out[j].BlendedScore {
				return out[i].BlendedScore > out[j].BlendedScore
			}
			return out[i].ID > out[j].ID
		})
	}
	return out, nil
}

// propagateRelationsOnMergeTx re-points kb.ontology_topic_relations from sourceTermID -> targetTermID,
// removing self-loops and deduplicating colliding edges while enforcing symmetric ordering.
func (s *Store) propagateRelationsOnMergeTx(ctx context.Context, tx *sql.Tx, tenant, sourceTermID, targetTermID string) error {
	// Fetch all edges touching sourceTermID, delete them, and re-insert normalized edges on targetTermID.
	rows, err := tx.QueryContext(ctx, `
		SELECT subject_term_id, relation_family, relation_kind, object_term_id,
		       context_key, weight, confidence, source, status, evidence, created_by
		FROM kb.ontology_topic_relations
		WHERE tenant_id = $1 AND (subject_term_id = $2 OR object_term_id = $2)
	`, tenant, sourceTermID)
	if err != nil {
		return fmt.Errorf("load topic relations for merge: %w (MID-20261211-31)", err)
	}
	type edgeRow struct {
		subj, fam, kind, obj, ctxKey, source, status, createdBy string
		weight, conf                                            float64
		evRaw                                                   []byte
	}
	var edges []edgeRow
	for rows.Next() {
		var e edgeRow
		if scanErr := rows.Scan(&e.subj, &e.fam, &e.kind, &e.obj, &e.ctxKey, &e.weight, &e.conf, &e.source, &e.status, &e.evRaw, &e.createdBy); scanErr != nil {
			rows.Close()
			return fmt.Errorf("scan topic relation for merge: %w (MID-20261211-44)", scanErr)
		}
		edges = append(edges, e)
	}
	rows.Close()

	if _, err := tx.ExecContext(ctx, `
		DELETE FROM kb.ontology_topic_relations
		WHERE tenant_id = $1 AND (subject_term_id = $2 OR object_term_id = $2)
	`, tenant, sourceTermID); err != nil {
		return fmt.Errorf("delete source topic relations on merge: %w (MID-20261211-55)", err)
	}

	for _, e := range edges {
		if e.subj == sourceTermID {
			e.subj = targetTermID
		}
		if e.obj == sourceTermID {
			e.obj = targetTermID
		}
		if e.subj == e.obj {
			continue // drop self-loop
		}
		if IsSymmetricRelationKind(e.kind) && e.subj > e.obj {
			e.subj, e.obj = e.obj, e.subj
		}
		ev := "{}"
		if len(e.evRaw) > 0 {
			ev = string(e.evRaw)
		}
		_, err := tx.ExecContext(ctx, `
			INSERT INTO kb.ontology_topic_relations (
				tenant_id, subject_term_id, relation_family, relation_kind, object_term_id,
				context_key, weight, confidence, source, status, evidence, created_by
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11::jsonb, $12)
			ON CONFLICT (tenant_id, subject_term_id, relation_kind, object_term_id, context_key)
			DO UPDATE SET
				weight = GREATEST(kb.ontology_topic_relations.weight, EXCLUDED.weight),
				confidence = GREATEST(kb.ontology_topic_relations.confidence, EXCLUDED.confidence),
				source = CASE
					WHEN kb.ontology_topic_relations.source = 'manual' OR EXCLUDED.source = 'manual' THEN 'manual'
					ELSE kb.ontology_topic_relations.source
				END,
				updated_at = NOW()
		`, tenant, e.subj, e.fam, e.kind, e.obj, e.ctxKey, e.weight, e.conf, e.source, e.status, ev, e.createdBy)
		if err != nil {
			return fmt.Errorf("reinsert merged topic relation: %w (MID-20261211-89)", err)
		}
	}
	return nil
}

// handleRelationsOnRejectTx removes computed relations touching a rejected topic.
func (s *Store) handleRelationsOnRejectTx(ctx context.Context, tx *sql.Tx, tenant, termID string) error {
	_, err := tx.ExecContext(ctx, `
		DELETE FROM kb.ontology_topic_relations
		WHERE tenant_id = $1
		  AND (subject_term_id = $2 OR object_term_id = $2)
		  AND source LIKE 'computed_%'
	`, tenant, termID)
	if err != nil {
		return fmt.Errorf("delete computed relations on reject: %w (MID-20261211-04)", err)
	}
	return nil
}

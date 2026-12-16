package features

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Store implements PostgreSQL persistence for kb.ontology_features and its supporting tables.
type Store struct {
	db      *sql.DB
	idAlloc func(ctx context.Context, tenantID string) (string, error)
}

// NewStore creates a Feature Store using the given project DB handle.
func NewStore(db *sql.DB) *Store {
	return &Store{
		db:      db,
		idAlloc: NextFeatureID,
	}
}

// NewStoreWithIDAlloc creates a Feature Store with a custom ID allocator (useful for tests).
func NewStoreWithIDAlloc(db *sql.DB, alloc func(ctx context.Context, tenantID string) (string, error)) *Store {
	s := NewStore(db)
	if alloc != nil {
		s.idAlloc = alloc
	}
	return s
}

// ListFeatures returns paginated Features matching the given filter along with total count.
func (s *Store) ListFeatures(ctx context.Context, f ListFeaturesFilter) ([]Feature, int, error) {
	if s.db == nil {
		return nil, 0, fmt.Errorf("database handle is nil (MID-20261212-38)")
	}
	tenant := normalizeTenant(f.TenantID)
	if err := s.EnsureTenantVocabularies(ctx, tenant); err != nil {
		return nil, 0, err
	}

	where := []string{"f.tenant_id = $1", "f.deleted_at IS NULL"}
	args := []interface{}{tenant}
	argIdx := 2

	if !f.IncludeAbandoned && strings.TrimSpace(f.Status) == "" && strings.TrimSpace(f.PhaseGroup) == "" {
		where = append(where, "f.status <> 'abandon'")
	}
	if st := normalizeCode(f.Status); st != "" {
		where = append(where, fmt.Sprintf("f.status = $%d", argIdx))
		args = append(args, st)
		argIdx++
	}
	if pg := normalizeCode(f.PhaseGroup); pg != "" {
		where = append(where, fmt.Sprintf("EXISTS (SELECT 1 FROM kb.ontology_feature_statuses st WHERE st.tenant_id = f.tenant_id AND st.code = f.status AND st.phase_group = $%d)", argIdx))
		args = append(args, pg)
		argIdx++
	}
	if ft := normalizeCode(f.FeatureType); ft != "" {
		where = append(where, fmt.Sprintf("f.feature_type = $%d", argIdx))
		args = append(args, ft)
		argIdx++
	}
	if fst := normalizeCode(f.FeatureSubtype); fst != "" {
		where = append(where, fmt.Sprintf("f.feature_subtype = $%d", argIdx))
		args = append(args, fst)
		argIdx++
	}
	if app := strings.TrimSpace(f.TargetApp); app != "" {
		b, _ := json.Marshal([]string{app})
		where = append(where, fmt.Sprintf("f.target_apps @> $%d::jsonb", argIdx))
		args = append(args, string(b))
		argIdx++
	}
	if kw := strings.TrimSpace(f.Keyword); kw != "" {
		b, _ := json.Marshal([]string{kw})
		where = append(where, fmt.Sprintf("f.keywords @> $%d::jsonb", argIdx))
		args = append(args, string(b))
		argIdx++
	}
	if cid := strings.TrimSpace(f.CreatorID); cid != "" {
		where = append(where, fmt.Sprintf("f.creator_id = $%d", argIdx))
		args = append(args, cid)
		argIdx++
	}
	if oid := strings.TrimSpace(f.OwnerID); oid != "" {
		where = append(where, fmt.Sprintf("f.owner_id = $%d", argIdx))
		args = append(args, oid)
		argIdx++
	}
	if pid := strings.TrimSpace(f.ParentFeatureID); pid != "" {
		where = append(where, fmt.Sprintf("f.parent_feature_id = $%d", argIdx))
		args = append(args, pid)
		argIdx++
	}
	if q := strings.TrimSpace(f.Search); q != "" {
		like := "%" + q + "%"
		where = append(where, fmt.Sprintf("(f.feature_id ILIKE $%d OR f.name ILIKE $%d OR f.summary ILIKE $%d OR f.description ILIKE $%d OR f.source_detail ILIKE $%d OR f.keywords::text ILIKE $%d)", argIdx, argIdx, argIdx, argIdx, argIdx, argIdx))
		args = append(args, like)
		argIdx++
	}

	whereSQL := strings.Join(where, " AND ")

	var total int
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM kb.ontology_features f WHERE "+whereSQL, args...).Scan(&total); err != nil {
		featureLogger.Error("count ontology features failed", "loc", "MID-20261212-10", "error", err)
		return nil, 0, fmt.Errorf("count ontology features: %w (MID-20261212-11)", err)
	}

	limit := f.Limit
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}

	query := fmt.Sprintf(`
		SELECT f.id, f.tenant_id, f.feature_id, f.name, f.summary, f.description,
		       f.keywords, f.feature_type, f.feature_subtype, f.status, f.status_reason,
		       f.priority, f.target_apps, COALESCE(f.parent_feature_id, ''),
		       f.creator_id, f.owner_id, f.source_type, f.source_detail, f.source_ref,
		       f.links, f.metadata, f.updated_by, f.created_at, f.updated_at, f.deleted_at,
		       (SELECT COUNT(*) FROM kb.ontology_feature_documents d WHERE d.tenant_id = f.tenant_id AND d.feature_id = f.feature_id) AS doc_count,
		       (SELECT COUNT(*) FROM kb.ontology_feature_modules m WHERE m.tenant_id = f.tenant_id AND m.feature_id = f.feature_id) AS mod_count,
		       (SELECT COUNT(*) FROM kb.ontology_features c WHERE c.tenant_id = f.tenant_id AND c.parent_feature_id = f.feature_id AND c.deleted_at IS NULL) AS child_count
		FROM kb.ontology_features f
		WHERE %s
		ORDER BY f.updated_at DESC, f.id DESC
		LIMIT $%d OFFSET $%d
	`, whereSQL, argIdx, argIdx+1)
	args = append(args, limit, offset)

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		featureLogger.Error("list ontology features failed", "loc", "MID-20261212-41", "error", err)
		return nil, 0, fmt.Errorf("list ontology features: %w (MID-20261212-42)", err)
	}
	defer rows.Close()

	items := make([]Feature, 0)
	for rows.Next() {
		feat, err := scanFeatureRow(rows, true)
		if err != nil {
			return nil, 0, err
		}
		items = append(items, feat)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate ontology features: %w (MID-20261212-55)", err)
	}
	return items, total, nil
}

// GetFeature returns a fully hydrated FeatureDetail by tenant_id and feature_id.
func (s *Store) GetFeature(ctx context.Context, tenantID, featureID string) (*FeatureDetail, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database handle is nil (MID-20261212-63)")
	}
	tenant := normalizeTenant(tenantID)
	fid := strings.TrimSpace(featureID)
	if fid == "" {
		return nil, fmt.Errorf("%w: feature_id is required (MID-20261212-68)", ErrInvalidInput)
	}

	feat, err := s.getFeatureCore(ctx, tenant, fid, false)
	if err != nil {
		return nil, err
	}

	docs, err := s.listFeatureDocuments(ctx, tenant, fid)
	if err != nil {
		return nil, err
	}
	mods, err := s.listFeatureModules(ctx, tenant, fid)
	if err != nil {
		return nil, err
	}
	rels, err := s.listFeatureRelations(ctx, tenant, fid)
	if err != nil {
		return nil, err
	}
	children, _, err := s.ListFeatures(ctx, ListFeaturesFilter{
		TenantID:         tenant,
		ParentFeatureID:  fid,
		IncludeAbandoned: true,
		Limit:            200,
	})
	if err != nil {
		return nil, err
	}
	hist, err := s.ListHistory(ctx, tenant, fid, 50)
	if err != nil {
		return nil, err
	}

	feat.DocumentCount = len(docs)
	feat.ModuleCount = len(mods)
	feat.ChildCount = len(children)

	return &FeatureDetail{
		Feature:   *feat,
		Documents: docs,
		Modules:   mods,
		Relations: rels,
		Children:  children,
		History:   hist,
	}, nil
}

// CreateFeature allocates a per-tenant feature-<ddd> ID and inserts a new Feature.
func (s *Store) CreateFeature(ctx context.Context, in CreateFeatureInput) (*Feature, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database handle is nil (MID-20261212-19)")
	}
	tenant := normalizeTenant(in.TenantID)
	if err := s.EnsureTenantVocabularies(ctx, tenant); err != nil {
		return nil, err
	}

	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, fmt.Errorf("%w: name is required (MID-20261212-28)", ErrInvalidInput)
	}
	status := normalizeCode(in.Status)
	if status == "" {
		status = DefaultStatus
	}
	if err := s.validateStatusExists(ctx, tenant, status); err != nil {
		return nil, err
	}
	ftype := normalizeCode(in.FeatureType)
	if ftype == "" {
		ftype = DefaultType
	}
	if err := s.validateTypeExists(ctx, tenant, ftype); err != nil {
		return nil, err
	}
	fsubtype := normalizeCode(in.FeatureSubtype)
	if fsubtype != "" {
		if err := s.validateSubtypeExists(ctx, tenant, ftype, fsubtype); err != nil {
			return nil, err
		}
	}
	priority := normalizeCode(in.Priority)
	if !validPriorities[priority] {
		return nil, fmt.Errorf("%w: invalid priority %q (MID-20261212-52)", ErrInvalidInput, in.Priority)
	}
	sourceType := normalizeCode(in.SourceType)
	if !validSourceTypes[sourceType] {
		return nil, fmt.Errorf("%w: invalid source_type %q (MID-20261212-56)", ErrInvalidInput, in.SourceType)
	}
	links, err := NormalizeAndValidateLinks(in.Links)
	if err != nil {
		return nil, err
	}
	parentID := strings.TrimSpace(in.ParentFeatureID)
	if parentID != "" {
		if _, err := s.getFeatureCore(ctx, tenant, parentID, false); err != nil {
			return nil, fmt.Errorf("%w: parent_feature_id %q not found (MID-20261212-65)", ErrInvalidInput, parentID)
		}
	}

	featureID, err := s.idAlloc(ctx, tenant)
	if err != nil {
		return nil, err
	}

	keywords := NormalizeStringList(in.Keywords)
	targetApps := NormalizeStringList(in.TargetApps)
	ownerID := strings.TrimSpace(in.OwnerID)
	if ownerID == "" {
		ownerID = strings.TrimSpace(in.ActorID)
	}
	actorSource := strings.TrimSpace(in.ActorSource)
	if actorSource == "" {
		actorSource = "api"
	}
	meta := in.Metadata
	if meta == nil {
		meta = map[string]interface{}{}
	}

	kwJSON, _ := json.Marshal(keywords)
	appsJSON, _ := json.Marshal(targetApps)
	linksJSON, _ := json.Marshal(links)
	metaJSON, _ := json.Marshal(meta)

	var parentArg interface{}
	if parentID != "" {
		parentArg = parentID
	}

	var id int64
	err = s.db.QueryRowContext(ctx, `
		INSERT INTO kb.ontology_features (
			tenant_id, feature_id, name, summary, description, keywords,
			feature_type, feature_subtype, status, status_reason, priority,
			target_apps, parent_feature_id, creator_id, owner_id,
			source_type, source_detail, source_ref, links, metadata, updated_by
		) VALUES (
			$1, $2, $3, $4, $5, $6::jsonb,
			$7, $8, $9, $10, $11,
			$12::jsonb, $13, $14, $15,
			$16, $17, $18, $19::jsonb, $20::jsonb, $21
		)
		RETURNING id
	`,
		tenant, featureID, name, strings.TrimSpace(in.Summary), in.Description, string(kwJSON),
		ftype, fsubtype, status, strings.TrimSpace(in.StatusReason), priority,
		string(appsJSON), parentArg, strings.TrimSpace(in.ActorID), ownerID,
		sourceType, strings.TrimSpace(in.SourceDetail), strings.TrimSpace(in.SourceRef),
		string(linksJSON), string(metaJSON), strings.TrimSpace(in.ActorID),
	).Scan(&id)
	if err != nil {
		featureLogger.Error("create ontology feature failed", "loc", "MID-20261212-23", "feature_id", featureID, "error", err)
		return nil, fmt.Errorf("create ontology feature: %w (MID-20261212-24)", err)
	}

	_ = s.recordHistory(ctx, tenant, featureID, "created", in.ActorID, actorSource, nil, map[string]interface{}{
		"name":         name,
		"status":       status,
		"feature_type": ftype,
	}, "")

	return s.getFeatureCore(ctx, tenant, featureID, false)
}

// UpdateFeature updates mutable fields of a Feature and logs changes to history.
func (s *Store) UpdateFeature(ctx context.Context, tenantID, featureID string, in UpdateFeatureInput) (*Feature, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database handle is nil (MID-20261212-40)")
	}
	tenant := normalizeTenant(tenantID)
	existing, err := s.getFeatureCore(ctx, tenant, strings.TrimSpace(featureID), false)
	if err != nil {
		return nil, err
	}

	oldVals := map[string]interface{}{}
	newVals := map[string]interface{}{}

	name := existing.Name
	if in.Name != nil {
		trimmed := strings.TrimSpace(*in.Name)
		if trimmed == "" {
			return nil, fmt.Errorf("%w: name cannot be empty (MID-20261212-55)", ErrInvalidInput)
		}
		if trimmed != name {
			oldVals["name"] = name
			newVals["name"] = trimmed
			name = trimmed
		}
	}

	summary := existing.Summary
	if in.Summary != nil {
		trimmed := strings.TrimSpace(*in.Summary)
		if trimmed != summary {
			oldVals["summary"] = summary
			newVals["summary"] = trimmed
			summary = trimmed
		}
	}

	description := existing.Description
	if in.Description != nil && *in.Description != description {
		oldVals["description"] = "(updated)"
		newVals["description"] = "(updated)"
		description = *in.Description
	}

	keywords := existing.Keywords
	if in.Keywords != nil {
		norm := NormalizeStringList(*in.Keywords)
		oldVals["keywords"] = keywords
		newVals["keywords"] = norm
		keywords = norm
	}

	ftype := existing.FeatureType
	if in.FeatureType != nil {
		nextType := normalizeCode(*in.FeatureType)
		if nextType == "" {
			nextType = DefaultType
		}
		if err := s.validateTypeExists(ctx, tenant, nextType); err != nil {
			return nil, err
		}
		if nextType != ftype {
			oldVals["feature_type"] = ftype
			newVals["feature_type"] = nextType
			ftype = nextType
		}
	}

	fsubtype := existing.FeatureSubtype
	if in.FeatureSubtype != nil {
		nextSub := normalizeCode(*in.FeatureSubtype)
		if nextSub != "" {
			if err := s.validateSubtypeExists(ctx, tenant, ftype, nextSub); err != nil {
				return nil, err
			}
		}
		if nextSub != fsubtype {
			oldVals["feature_subtype"] = fsubtype
			newVals["feature_subtype"] = nextSub
			fsubtype = nextSub
		}
	} else if ftype != existing.FeatureType && fsubtype != "" {
		// Clear subtype if parent type changed and subtype is no longer valid under the new type.
		if err := s.validateSubtypeExists(ctx, tenant, ftype, fsubtype); err != nil {
			oldVals["feature_subtype"] = fsubtype
			newVals["feature_subtype"] = ""
			fsubtype = ""
		}
	}

	status := existing.Status
	statusChanged := false
	if in.Status != nil {
		nextStatus := normalizeCode(*in.Status)
		if err := s.validateStatusExists(ctx, tenant, nextStatus); err != nil {
			return nil, err
		}
		if nextStatus != status {
			oldVals["status"] = status
			newVals["status"] = nextStatus
			status = nextStatus
			statusChanged = true
		}
	}

	statusReason := existing.StatusReason
	if in.StatusReason != nil {
		trimmed := strings.TrimSpace(*in.StatusReason)
		if trimmed != statusReason {
			oldVals["status_reason"] = statusReason
			newVals["status_reason"] = trimmed
			statusReason = trimmed
		}
	}

	priority := existing.Priority
	if in.Priority != nil {
		nextPri := normalizeCode(*in.Priority)
		if !validPriorities[nextPri] {
			return nil, fmt.Errorf("%w: invalid priority %q (MID-20261212-56)", ErrInvalidInput, *in.Priority)
		}
		if nextPri != priority {
			oldVals["priority"] = priority
			newVals["priority"] = nextPri
			priority = nextPri
		}
	}

	targetApps := existing.TargetApps
	if in.TargetApps != nil {
		norm := NormalizeStringList(*in.TargetApps)
		oldVals["target_apps"] = targetApps
		newVals["target_apps"] = norm
		targetApps = norm
	}

	parentID := existing.ParentFeatureID
	if in.ParentFeatureID != nil {
		nextParent := strings.TrimSpace(*in.ParentFeatureID)
		if nextParent == existing.FeatureID {
			return nil, fmt.Errorf("%w: feature cannot be its own parent (MID-20261212-77)", ErrCycleDetected)
		}
		if nextParent != "" {
			if _, err := s.getFeatureCore(ctx, tenant, nextParent, false); err != nil {
				return nil, fmt.Errorf("%w: parent_feature_id %q not found (MID-20261212-81)", ErrInvalidInput, nextParent)
			}
			hasCycle, err := s.wouldParentCreateCycle(ctx, tenant, existing.FeatureID, nextParent)
			if err != nil {
				return nil, err
			}
			if hasCycle {
				return nil, fmt.Errorf("%w: setting parent %q creates a cycle (MID-20261212-88)", ErrCycleDetected, nextParent)
			}
		}
		if nextParent != parentID {
			oldVals["parent_feature_id"] = parentID
			newVals["parent_feature_id"] = nextParent
			parentID = nextParent
		}
	}

	ownerID := existing.OwnerID
	if in.OwnerID != nil {
		trimmed := strings.TrimSpace(*in.OwnerID)
		if trimmed != ownerID {
			oldVals["owner_id"] = ownerID
			newVals["owner_id"] = trimmed
			ownerID = trimmed
		}
	}

	sourceType := existing.SourceType
	if in.SourceType != nil {
		nextST := normalizeCode(*in.SourceType)
		if !validSourceTypes[nextST] {
			return nil, fmt.Errorf("%w: invalid source_type %q (MID-20261212-11)", ErrInvalidInput, *in.SourceType)
		}
		if nextST != sourceType {
			oldVals["source_type"] = sourceType
			newVals["source_type"] = nextST
			sourceType = nextST
		}
	}

	sourceDetail := existing.SourceDetail
	if in.SourceDetail != nil {
		trimmed := strings.TrimSpace(*in.SourceDetail)
		if trimmed != sourceDetail {
			oldVals["source_detail"] = sourceDetail
			newVals["source_detail"] = trimmed
			sourceDetail = trimmed
		}
	}

	sourceRef := existing.SourceRef
	if in.SourceRef != nil {
		trimmed := strings.TrimSpace(*in.SourceRef)
		if trimmed != sourceRef {
			oldVals["source_ref"] = sourceRef
			newVals["source_ref"] = trimmed
			sourceRef = trimmed
		}
	}

	links := existing.Links
	if in.Links != nil {
		normLinks, err := NormalizeAndValidateLinks(*in.Links)
		if err != nil {
			return nil, err
		}
		oldVals["links_count"] = len(links)
		newVals["links_count"] = len(normLinks)
		links = normLinks
	}

	meta := existing.Metadata
	if meta == nil {
		meta = map[string]interface{}{}
	}
	if in.Metadata != nil {
		meta = in.Metadata
	}

	kwJSON, _ := json.Marshal(keywords)
	appsJSON, _ := json.Marshal(targetApps)
	linksJSON, _ := json.Marshal(links)
	metaJSON, _ := json.Marshal(meta)

	var parentArg interface{}
	if parentID != "" {
		parentArg = parentID
	}

	_, err = s.db.ExecContext(ctx, `
		UPDATE kb.ontology_features
		SET name = $1, summary = $2, description = $3, keywords = $4::jsonb,
		    feature_type = $5, feature_subtype = $6, status = $7, status_reason = $8,
		    priority = $9, target_apps = $10::jsonb, parent_feature_id = $11,
		    owner_id = $12, source_type = $13, source_detail = $14, source_ref = $15,
		    links = $16::jsonb, metadata = $17::jsonb, updated_by = $18, updated_at = NOW()
		WHERE tenant_id = $19 AND feature_id = $20 AND deleted_at IS NULL
	`,
		name, summary, description, string(kwJSON),
		ftype, fsubtype, status, statusReason,
		priority, string(appsJSON), parentArg,
		ownerID, sourceType, sourceDetail, sourceRef,
		string(linksJSON), string(metaJSON), strings.TrimSpace(in.ActorID),
		tenant, existing.FeatureID,
	)
	if err != nil {
		featureLogger.Error("update ontology feature failed", "loc", "MID-20261212-80", "feature_id", existing.FeatureID, "error", err)
		return nil, fmt.Errorf("update ontology feature: %w (MID-20261212-81)", err)
	}

	if len(newVals) > 0 {
		eventType := "updated"
		if statusChanged {
			eventType = "status_changed"
		}
		actorSource := strings.TrimSpace(in.ActorSource)
		if actorSource == "" {
			actorSource = "api"
		}
		_ = s.recordHistory(ctx, tenant, existing.FeatureID, eventType, in.ActorID, actorSource, oldVals, newVals, statusReason)
	}

	return s.getFeatureCore(ctx, tenant, existing.FeatureID, false)
}

// SoftDeleteFeature marks a feature as deleted (soft delete) and logs the audit event.
func (s *Store) SoftDeleteFeature(ctx context.Context, tenantID, featureID, actorID, actorSource string) error {
	if s.db == nil {
		return fmt.Errorf("database handle is nil (MID-20261212-03)")
	}
	tenant := normalizeTenant(tenantID)
	fid := strings.TrimSpace(featureID)
	res, err := s.db.ExecContext(ctx, `
		UPDATE kb.ontology_features
		SET deleted_at = NOW(), updated_by = $1, updated_at = NOW()
		WHERE tenant_id = $2 AND feature_id = $3 AND deleted_at IS NULL
	`, strings.TrimSpace(actorID), tenant, fid)
	if err != nil {
		featureLogger.Error("soft delete ontology feature failed", "loc", "MID-20261212-14", "feature_id", fid, "error", err)
		return fmt.Errorf("soft delete ontology feature: %w (MID-20261212-15)", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if strings.TrimSpace(actorSource) == "" {
		actorSource = "api"
	}
	_ = s.recordHistory(ctx, tenant, fid, "deleted", actorID, actorSource, nil, nil, "")
	return nil
}

// MergeFeature merges sourceFeatureID into targetFeatureID atomically.
func (s *Store) MergeFeature(ctx context.Context, tenantID, sourceFeatureID, targetFeatureID, actorID, actorSource, reason string) (*FeatureDetail, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database handle is nil (MID-20261212-30)")
	}
	tenant := normalizeTenant(tenantID)
	srcID := strings.TrimSpace(sourceFeatureID)
	tgtID := strings.TrimSpace(targetFeatureID)
	if srcID == "" || tgtID == "" || srcID == tgtID {
		return nil, fmt.Errorf("%w: distinct source and target feature IDs are required (MID-20261212-36)", ErrInvalidInput)
	}

	src, err := s.getFeatureCore(ctx, tenant, srcID, false)
	if err != nil {
		return nil, err
	}
	tgt, err := s.getFeatureCore(ctx, tenant, tgtID, false)
	if err != nil {
		return nil, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin merge tx: %w (MID-20261212-50)", err)
	}
	defer func() { _ = tx.Rollback() }()

	// Merge keywords, target_apps, and links onto target.
	mergedKW := NormalizeStringList(append(tgt.Keywords, src.Keywords...))
	mergedApps := NormalizeStringList(append(tgt.TargetApps, src.TargetApps...))
	mergedLinks, _ := NormalizeAndValidateLinks(append(tgt.Links, src.Links...))
	kwJSON, _ := json.Marshal(mergedKW)
	appsJSON, _ := json.Marshal(mergedApps)
	linksJSON, _ := json.Marshal(mergedLinks)

	if _, err := tx.ExecContext(ctx, `
		UPDATE kb.ontology_features
		SET keywords = $1::jsonb, target_apps = $2::jsonb, links = $3::jsonb,
		    updated_by = $4, updated_at = NOW()
		WHERE tenant_id = $5 AND feature_id = $6
	`, string(kwJSON), string(appsJSON), string(linksJSON), strings.TrimSpace(actorID), tenant, tgtID); err != nil {
		return nil, fmt.Errorf("merge target fields: %w (MID-20261212-69)", err)
	}

	// Copy non-duplicate document links to target.
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO kb.ontology_feature_documents (tenant_id, feature_id, doc_kind, doc_ref, doc_role, notes, created_by)
		SELECT tenant_id, $1, doc_kind, doc_ref, doc_role, notes, created_by
		FROM kb.ontology_feature_documents
		WHERE tenant_id = $2 AND feature_id = $3
		ON CONFLICT (tenant_id, feature_id, doc_kind, doc_ref) DO NOTHING
	`, tgtID, tenant, srcID); err != nil {
		return nil, fmt.Errorf("merge document links: %w (MID-20261212-80)", err)
	}

	// Copy non-duplicate module links to target.
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO kb.ontology_feature_modules (tenant_id, feature_id, module_id, relation_role, notes, created_by)
		SELECT tenant_id, $1, module_id, relation_role, notes, created_by
		FROM kb.ontology_feature_modules
		WHERE tenant_id = $2 AND feature_id = $3
		ON CONFLICT (tenant_id, feature_id, module_id) DO NOTHING
	`, tgtID, tenant, srcID); err != nil {
		return nil, fmt.Errorf("merge module links: %w (MID-20261212-91)", err)
	}

	// Record supersedes relation (target supersedes source).
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO kb.ontology_feature_relations (tenant_id, source_feature_id, target_feature_id, relation_type, notes, created_by)
		VALUES ($1, $2, $3, 'supersedes', $4, $5)
		ON CONFLICT (tenant_id, source_feature_id, target_feature_id, relation_type) DO NOTHING
	`, tenant, tgtID, srcID, strings.TrimSpace(reason), strings.TrimSpace(actorID)); err != nil {
		return nil, fmt.Errorf("record supersedes relation: %w (MID-20261212-00)", err)
	}

	// Transition source to abandon with merge reason.
	mergeReason := fmt.Sprintf("Merged into %s", tgtID)
	if strings.TrimSpace(reason) != "" {
		mergeReason = mergeReason + ": " + strings.TrimSpace(reason)
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE kb.ontology_features
		SET status = 'abandon', status_reason = $1, updated_by = $2, updated_at = NOW()
		WHERE tenant_id = $3 AND feature_id = $4
	`, mergeReason, strings.TrimSpace(actorID), tenant, srcID); err != nil {
		return nil, fmt.Errorf("abandon merged source feature: %w (MID-20261212-13)", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit merge tx: %w (MID-20261212-17)", err)
	}

	if strings.TrimSpace(actorSource) == "" {
		actorSource = "api"
	}
	_ = s.recordHistory(ctx, tenant, srcID, "merged", actorID, actorSource,
		map[string]interface{}{"status": src.Status},
		map[string]interface{}{"status": "abandon", "merged_into": tgtID}, mergeReason)
	_ = s.recordHistory(ctx, tenant, tgtID, "merged", actorID, actorSource,
		nil, map[string]interface{}{"merged_from": srcID}, mergeReason)

	return s.GetFeature(ctx, tenant, tgtID)
}

// AddDocumentLink attaches a document reference to a Feature.
func (s *Store) AddDocumentLink(ctx context.Context, tenantID, featureID, docKind, docRef, docRole, notes, actorID string) (*FeatureDocumentLink, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database handle is nil (MID-20261212-34)")
	}
	tenant := normalizeTenant(tenantID)
	fid := strings.TrimSpace(featureID)
	if _, err := s.getFeatureCore(ctx, tenant, fid, false); err != nil {
		return nil, err
	}
	dk := normalizeCode(docKind)
	if dk == "" {
		dk = "agent_doc"
	}
	if !validDocKinds[dk] {
		return nil, fmt.Errorf("%w: invalid doc_kind %q (MID-20261212-46)", ErrInvalidInput, docKind)
	}
	ref := strings.TrimSpace(docRef)
	if ref == "" {
		return nil, fmt.Errorf("%w: doc_ref is required (MID-20261212-50)", ErrInvalidInput)
	}
	dr := normalizeCode(docRole)
	if dr == "" {
		dr = "reference"
	}
	if !validDocRoles[dr] {
		return nil, fmt.Errorf("%w: invalid doc_role %q (MID-20261212-57)", ErrInvalidInput, docRole)
	}

	// Validate agent_doc exists in research.agent_docs.
	if dk == "agent_doc" {
		var exists bool
		if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM research.agent_docs WHERE document_id = $1)`, ref).Scan(&exists); err != nil {
			return nil, fmt.Errorf("validate agent_doc ref: %w (MID-20261212-64)", err)
		}
		if !exists {
			return nil, fmt.Errorf("%w: agent doc %q not found in research.agent_docs (MID-20261212-67)", ErrInvalidInput, ref)
		}
	}

	var linkID int64
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO kb.ontology_feature_documents (tenant_id, feature_id, doc_kind, doc_ref, doc_role, notes, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (tenant_id, feature_id, doc_kind, doc_ref)
		DO UPDATE SET doc_role = EXCLUDED.doc_role, notes = EXCLUDED.notes
		RETURNING id
	`, tenant, fid, dk, ref, dr, strings.TrimSpace(notes), strings.TrimSpace(actorID)).Scan(&linkID)
	if err != nil {
		return nil, fmt.Errorf("add feature document link: %w (MID-20261212-80)", err)
	}

	_ = s.recordHistory(ctx, tenant, fid, "link_added", actorID, "api", nil, map[string]interface{}{
		"link_type": "document", "doc_kind": dk, "doc_ref": ref, "doc_role": dr,
	}, "")

	docs, err := s.listFeatureDocuments(ctx, tenant, fid)
	if err != nil {
		return nil, err
	}
	for i := range docs {
		if docs[i].ID == linkID {
			return &docs[i], nil
		}
	}
	return nil, ErrNotFound
}

// DeleteDocumentLink removes a document link from a Feature.
func (s *Store) DeleteDocumentLink(ctx context.Context, tenantID, featureID string, linkID int64, actorID string) error {
	if s.db == nil {
		return fmt.Errorf("database handle is nil (MID-20261212-01)")
	}
	tenant := normalizeTenant(tenantID)
	res, err := s.db.ExecContext(ctx, `
		DELETE FROM kb.ontology_feature_documents
		WHERE tenant_id = $1 AND feature_id = $2 AND id = $3
	`, tenant, strings.TrimSpace(featureID), linkID)
	if err != nil {
		return fmt.Errorf("delete feature document link: %w (MID-20261212-09)", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	_ = s.recordHistory(ctx, tenant, featureID, "link_removed", actorID, "api", map[string]interface{}{"document_link_id": linkID}, nil, "")
	return nil
}

// AddModuleLink binds a Reusable Module to a Feature.
func (s *Store) AddModuleLink(ctx context.Context, tenantID, featureID, moduleID, relationRole, notes, actorID string) (*FeatureModuleLink, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database handle is nil (MID-20261212-22)")
	}
	tenant := normalizeTenant(tenantID)
	fid := strings.TrimSpace(featureID)
	if _, err := s.getFeatureCore(ctx, tenant, fid, false); err != nil {
		return nil, err
	}
	mid := strings.TrimSpace(moduleID)
	if mid == "" {
		return nil, fmt.Errorf("%w: module_id is required (MID-20261212-31)", ErrInvalidInput)
	}
	role := normalizeCode(relationRole)
	if role == "" {
		role = "uses"
	}
	if !validModuleRoles[role] {
		return nil, fmt.Errorf("%w: invalid relation_role %q (MID-20261212-38)", ErrInvalidInput, relationRole)
	}

	var exists bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM kb.reusable_modules WHERE module_id = $1)`, mid).Scan(&exists); err != nil {
		return nil, fmt.Errorf("validate reusable module: %w (MID-20261212-43)", err)
	}
	if !exists {
		return nil, fmt.Errorf("%w: reusable module %q not found in kb.reusable_modules (MID-20261212-46)", ErrInvalidInput, mid)
	}

	var linkID int64
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO kb.ontology_feature_modules (tenant_id, feature_id, module_id, relation_role, notes, created_by)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (tenant_id, feature_id, module_id)
		DO UPDATE SET relation_role = EXCLUDED.relation_role, notes = EXCLUDED.notes
		RETURNING id
	`, tenant, fid, mid, role, strings.TrimSpace(notes), strings.TrimSpace(actorID)).Scan(&linkID)
	if err != nil {
		return nil, fmt.Errorf("add feature module link: %w (MID-20261212-59)", err)
	}

	_ = s.recordHistory(ctx, tenant, fid, "link_added", actorID, "api", nil, map[string]interface{}{
		"link_type": "reusable_module", "module_id": mid, "relation_role": role,
	}, "")

	mods, err := s.listFeatureModules(ctx, tenant, fid)
	if err != nil {
		return nil, err
	}
	for i := range mods {
		if mods[i].ID == linkID {
			return &mods[i], nil
		}
	}
	return nil, ErrNotFound
}

// DeleteModuleLink removes a Reusable Module link from a Feature.
func (s *Store) DeleteModuleLink(ctx context.Context, tenantID, featureID string, linkID int64, actorID string) error {
	if s.db == nil {
		return fmt.Errorf("database handle is nil (MID-20261212-80)")
	}
	tenant := normalizeTenant(tenantID)
	res, err := s.db.ExecContext(ctx, `
		DELETE FROM kb.ontology_feature_modules
		WHERE tenant_id = $1 AND feature_id = $2 AND id = $3
	`, tenant, strings.TrimSpace(featureID), linkID)
	if err != nil {
		return fmt.Errorf("delete feature module link: %w (MID-20261212-88)", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	_ = s.recordHistory(ctx, tenant, featureID, "link_removed", actorID, "api", map[string]interface{}{"module_link_id": linkID}, nil, "")
	return nil
}

// AddRelation creates a feature-to-feature ontology relation with DAG cycle checking on depends_on.
func (s *Store) AddRelation(ctx context.Context, tenantID, sourceFeatureID, targetFeatureID, relationType, notes, actorID string) (*FeatureRelation, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database handle is nil (MID-20261212-01)")
	}
	tenant := normalizeTenant(tenantID)
	srcID := strings.TrimSpace(sourceFeatureID)
	tgtID := strings.TrimSpace(targetFeatureID)
	if srcID == "" || tgtID == "" || srcID == tgtID {
		return nil, fmt.Errorf("%w: distinct source and target feature IDs are required (MID-20261212-07)", ErrInvalidInput)
	}
	rt := normalizeCode(relationType)
	if !validRelationTypes[rt] {
		return nil, fmt.Errorf("%w: invalid relation_type %q (MID-20261212-11)", ErrInvalidInput, relationType)
	}
	if _, err := s.getFeatureCore(ctx, tenant, srcID, false); err != nil {
		return nil, err
	}
	if _, err := s.getFeatureCore(ctx, tenant, tgtID, false); err != nil {
		return nil, fmt.Errorf("%w: target feature %q not found (MID-20261212-17)", ErrInvalidInput, tgtID)
	}

	if rt == "depends_on" {
		hasCycle, err := s.wouldRelationCreateCycle(ctx, tenant, srcID, tgtID, "depends_on")
		if err != nil {
			return nil, err
		}
		if hasCycle {
			return nil, fmt.Errorf("%w: depends_on edge %s -> %s creates a cycle (MID-20261212-26)", ErrCycleDetected, srcID, tgtID)
		}
	}

	var relID int64
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO kb.ontology_feature_relations (tenant_id, source_feature_id, target_feature_id, relation_type, notes, created_by)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (tenant_id, source_feature_id, target_feature_id, relation_type)
		DO UPDATE SET notes = EXCLUDED.notes
		RETURNING id
	`, tenant, srcID, tgtID, rt, strings.TrimSpace(notes), strings.TrimSpace(actorID)).Scan(&relID)
	if err != nil {
		return nil, fmt.Errorf("add feature relation: %w (MID-20261212-39)", err)
	}

	_ = s.recordHistory(ctx, tenant, srcID, "link_added", actorID, "api", nil, map[string]interface{}{
		"link_type": "relation", "relation_type": rt, "target_feature_id": tgtID,
	}, "")

	rels, err := s.listFeatureRelations(ctx, tenant, srcID)
	if err != nil {
		return nil, err
	}
	for i := range rels {
		if rels[i].ID == relID {
			return &rels[i], nil
		}
	}
	return nil, ErrNotFound
}

// DeleteRelation removes a feature-to-feature relation.
func (s *Store) DeleteRelation(ctx context.Context, tenantID, featureID string, relID int64, actorID string) error {
	if s.db == nil {
		return fmt.Errorf("database handle is nil (MID-20261212-60)")
	}
	tenant := normalizeTenant(tenantID)
	fid := strings.TrimSpace(featureID)
	res, err := s.db.ExecContext(ctx, `
		DELETE FROM kb.ontology_feature_relations
		WHERE tenant_id = $1 AND id = $2 AND (source_feature_id = $3 OR target_feature_id = $3)
	`, tenant, relID, fid)
	if err != nil {
		return fmt.Errorf("delete feature relation: %w (MID-20261212-69)", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	_ = s.recordHistory(ctx, tenant, fid, "link_removed", actorID, "api", map[string]interface{}{"relation_id": relID}, nil, "")
	return nil
}

// ListFeaturesByDocument returns all Features linked to a given document (reverse lookup).
func (s *Store) ListFeaturesByDocument(ctx context.Context, tenantID, docKind, docRef string) ([]Feature, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database handle is nil (MID-20261212-82)")
	}
	tenant := normalizeTenant(tenantID)
	rows, err := s.db.QueryContext(ctx, `
		SELECT f.id, f.tenant_id, f.feature_id, f.name, f.summary, f.description,
		       f.keywords, f.feature_type, f.feature_subtype, f.status, f.status_reason,
		       f.priority, f.target_apps, COALESCE(f.parent_feature_id, ''),
		       f.creator_id, f.owner_id, f.source_type, f.source_detail, f.source_ref,
		       f.links, f.metadata, f.updated_by, f.created_at, f.updated_at, f.deleted_at
		FROM kb.ontology_features f
		JOIN kb.ontology_feature_documents d
		  ON d.tenant_id = f.tenant_id AND d.feature_id = f.feature_id
		WHERE f.tenant_id = $1 AND f.deleted_at IS NULL AND d.doc_kind = $2 AND d.doc_ref = $3
		ORDER BY f.feature_id ASC
	`, tenant, normalizeCode(docKind), strings.TrimSpace(docRef))
	if err != nil {
		return nil, fmt.Errorf("list features by document: %w (MID-20261212-98)", err)
	}
	defer rows.Close()
	out := make([]Feature, 0)
	for rows.Next() {
		feat, err := scanFeatureRow(rows, false)
		if err != nil {
			return nil, err
		}
		out = append(out, feat)
	}
	return out, rows.Err()
}

// ListFeaturesByModule returns all Features linked to a given Reusable Module (reverse lookup).
func (s *Store) ListFeaturesByModule(ctx context.Context, tenantID, moduleID string) ([]Feature, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database handle is nil (MID-20261212-15)")
	}
	tenant := normalizeTenant(tenantID)
	rows, err := s.db.QueryContext(ctx, `
		SELECT f.id, f.tenant_id, f.feature_id, f.name, f.summary, f.description,
		       f.keywords, f.feature_type, f.feature_subtype, f.status, f.status_reason,
		       f.priority, f.target_apps, COALESCE(f.parent_feature_id, ''),
		       f.creator_id, f.owner_id, f.source_type, f.source_detail, f.source_ref,
		       f.links, f.metadata, f.updated_by, f.created_at, f.updated_at, f.deleted_at
		FROM kb.ontology_features f
		JOIN kb.ontology_feature_modules m
		  ON m.tenant_id = f.tenant_id AND m.feature_id = f.feature_id
		WHERE f.tenant_id = $1 AND f.deleted_at IS NULL AND m.module_id = $2
		ORDER BY f.feature_id ASC
	`, tenant, strings.TrimSpace(moduleID))
	if err != nil {
		return nil, fmt.Errorf("list features by module: %w (MID-20261212-31)", err)
	}
	defer rows.Close()
	out := make([]Feature, 0)
	for rows.Next() {
		feat, err := scanFeatureRow(rows, false)
		if err != nil {
			return nil, err
		}
		out = append(out, feat)
	}
	return out, rows.Err()
}

// ListHistory returns recent audit history entries for a Feature.
func (s *Store) ListHistory(ctx context.Context, tenantID, featureID string, limit int) ([]FeatureHistoryEntry, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database handle is nil (MID-20261212-48)")
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, tenant_id, feature_id, event_type, actor_id, actor_source,
		       old_values, new_values, reason, created_at
		FROM kb.ontology_feature_history
		WHERE tenant_id = $1 AND feature_id = $2
		ORDER BY created_at DESC, id DESC
		LIMIT $3
	`, normalizeTenant(tenantID), strings.TrimSpace(featureID), limit)
	if err != nil {
		return nil, fmt.Errorf("list feature history: %w (MID-20261212-62)", err)
	}
	defer rows.Close()
	out := make([]FeatureHistoryEntry, 0)
	for rows.Next() {
		var h FeatureHistoryEntry
		var oldRaw, newRaw []byte
		if err := rows.Scan(&h.ID, &h.TenantID, &h.FeatureID, &h.EventType, &h.ActorID, &h.ActorSource, &oldRaw, &newRaw, &h.Reason, &h.CreatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(oldRaw, &h.OldValues)
		_ = json.Unmarshal(newRaw, &h.NewValues)
		out = append(out, h)
	}
	return out, rows.Err()
}

// --- Internal helpers ---

func (s *Store) getFeatureCore(ctx context.Context, tenant, featureID string, includeDeleted bool) (*Feature, error) {
	delClause := "AND deleted_at IS NULL"
	if includeDeleted {
		delClause = ""
	}
	row := s.db.QueryRowContext(ctx, fmt.Sprintf(`
		SELECT id, tenant_id, feature_id, name, summary, description,
		       keywords, feature_type, feature_subtype, status, status_reason,
		       priority, target_apps, COALESCE(parent_feature_id, ''),
		       creator_id, owner_id, source_type, source_detail, source_ref,
		       links, metadata, updated_by, created_at, updated_at, deleted_at
		FROM kb.ontology_features
		WHERE tenant_id = $1 AND feature_id = $2 %s
	`, delClause), tenant, featureID)

	feat, err := scanFeatureRow(row, false)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &feat, nil
}

type rowScanner interface {
	Scan(dest ...interface{}) error
}

func scanFeatureRow(sc rowScanner, withCounts bool) (Feature, error) {
	var f Feature
	var kwRaw, appsRaw, linksRaw, metaRaw []byte
	var del sql.NullTime
	var err error
	if withCounts {
		err = sc.Scan(
			&f.ID, &f.TenantID, &f.FeatureID, &f.Name, &f.Summary, &f.Description,
			&kwRaw, &f.FeatureType, &f.FeatureSubtype, &f.Status, &f.StatusReason,
			&f.Priority, &appsRaw, &f.ParentFeatureID,
			&f.CreatorID, &f.OwnerID, &f.SourceType, &f.SourceDetail, &f.SourceRef,
			&linksRaw, &metaRaw, &f.UpdatedBy, &f.CreatedAt, &f.UpdatedAt, &del,
			&f.DocumentCount, &f.ModuleCount, &f.ChildCount,
		)
	} else {
		err = sc.Scan(
			&f.ID, &f.TenantID, &f.FeatureID, &f.Name, &f.Summary, &f.Description,
			&kwRaw, &f.FeatureType, &f.FeatureSubtype, &f.Status, &f.StatusReason,
			&f.Priority, &appsRaw, &f.ParentFeatureID,
			&f.CreatorID, &f.OwnerID, &f.SourceType, &f.SourceDetail, &f.SourceRef,
			&linksRaw, &metaRaw, &f.UpdatedBy, &f.CreatedAt, &f.UpdatedAt, &del,
		)
	}
	if err != nil {
		return Feature{}, err
	}
	if del.Valid {
		t := del.Time
		f.DeletedAt = &t
	}
	f.Keywords = []string{}
	_ = json.Unmarshal(kwRaw, &f.Keywords)
	f.TargetApps = []string{}
	_ = json.Unmarshal(appsRaw, &f.TargetApps)
	f.Links = []ReferenceLink{}
	_ = json.Unmarshal(linksRaw, &f.Links)
	f.Metadata = map[string]interface{}{}
	_ = json.Unmarshal(metaRaw, &f.Metadata)
	return f, nil
}

func (s *Store) listFeatureDocuments(ctx context.Context, tenant, featureID string) ([]FeatureDocumentLink, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT d.id, d.tenant_id, d.feature_id, d.doc_kind, d.doc_ref, d.doc_role, d.notes, d.created_by, d.created_at,
		       COALESCE(ad.title, ''), COALESCE(ad.diary_type, ''), COALESCE(ad.summary, ''), COALESCE(ad.id, 0), ad.updated_at
		FROM kb.ontology_feature_documents d
		LEFT JOIN research.agent_docs ad
		  ON d.doc_kind = 'agent_doc' AND ad.document_id = d.doc_ref
		WHERE d.tenant_id = $1 AND d.feature_id = $2
		ORDER BY d.created_at DESC, d.id DESC
	`, tenant, featureID)
	if err != nil {
		return nil, fmt.Errorf("list feature documents: %w (MID-20261212-65)", err)
	}
	defer rows.Close()
	out := make([]FeatureDocumentLink, 0)
	for rows.Next() {
		var l FeatureDocumentLink
		var upd sql.NullTime
		if err := rows.Scan(&l.ID, &l.TenantID, &l.FeatureID, &l.DocKind, &l.DocRef, &l.DocRole, &l.Notes, &l.CreatedBy, &l.CreatedAt,
			&l.DocTitle, &l.DocType, &l.DocSummary, &l.DocID, &upd); err != nil {
			return nil, err
		}
		if upd.Valid {
			t := upd.Time
			l.DocUpdated = &t
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (s *Store) listFeatureModules(ctx context.Context, tenant, featureID string) ([]FeatureModuleLink, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT fm.id, fm.tenant_id, fm.feature_id, fm.module_id, fm.relation_role, fm.notes, fm.created_by, fm.created_at,
		       COALESCE(rm.module_name, ''), COALESCE(rm.module_type, ''), COALESCE(rm.status, ''),
		       COALESCE(rm.capability, ''), COALESCE(rm.doc_path, '')
		FROM kb.ontology_feature_modules fm
		LEFT JOIN kb.reusable_modules rm ON rm.module_id = fm.module_id
		WHERE fm.tenant_id = $1 AND fm.feature_id = $2
		ORDER BY fm.created_at DESC, fm.id DESC
	`, tenant, featureID)
	if err != nil {
		return nil, fmt.Errorf("list feature modules: %w (MID-20261212-95)", err)
	}
	defer rows.Close()
	out := make([]FeatureModuleLink, 0)
	for rows.Next() {
		var l FeatureModuleLink
		if err := rows.Scan(&l.ID, &l.TenantID, &l.FeatureID, &l.ModuleID, &l.RelationRole, &l.Notes, &l.CreatedBy, &l.CreatedAt,
			&l.ModuleName, &l.ModuleType, &l.ModuleStatus, &l.ModuleCapability, &l.ModuleDocPath); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (s *Store) listFeatureRelations(ctx context.Context, tenant, featureID string) ([]FeatureRelation, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT r.id, r.tenant_id, r.source_feature_id, r.target_feature_id, r.relation_type, r.notes, r.created_by, r.created_at,
		       CASE WHEN r.source_feature_id = $2 THEN 'outgoing' ELSE 'incoming' END AS direction,
		       CASE WHEN r.source_feature_id = $2 THEN r.target_feature_id ELSE r.source_feature_id END AS peer_id,
		       COALESCE(pf.name, ''), COALESCE(pf.status, '')
		FROM kb.ontology_feature_relations r
		LEFT JOIN kb.ontology_features pf
		  ON pf.tenant_id = r.tenant_id
		 AND pf.feature_id = CASE WHEN r.source_feature_id = $2 THEN r.target_feature_id ELSE r.source_feature_id END
		WHERE r.tenant_id = $1 AND (r.source_feature_id = $2 OR r.target_feature_id = $2)
		ORDER BY r.created_at DESC, r.id DESC
	`, tenant, featureID)
	if err != nil {
		return nil, fmt.Errorf("list feature relations: %w (MID-20261212-25)", err)
	}
	defer rows.Close()
	out := make([]FeatureRelation, 0)
	for rows.Next() {
		var r FeatureRelation
		if err := rows.Scan(&r.ID, &r.TenantID, &r.SourceFeatureID, &r.TargetFeatureID, &r.RelationType, &r.Notes, &r.CreatedBy, &r.CreatedAt,
			&r.Direction, &r.PeerFeatureID, &r.PeerFeatureName, &r.PeerFeatureStatus); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) recordHistory(ctx context.Context, tenant, featureID, eventType, actorID, actorSource string, oldVals, newVals map[string]interface{}, reason string) error {
	if oldVals == nil {
		oldVals = map[string]interface{}{}
	}
	if newVals == nil {
		newVals = map[string]interface{}{}
	}
	oldJSON, _ := json.Marshal(oldVals)
	newJSON, _ := json.Marshal(newVals)
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO kb.ontology_feature_history (tenant_id, feature_id, event_type, actor_id, actor_source, old_values, new_values, reason)
		VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7::jsonb, $8)
	`, tenant, featureID, eventType, strings.TrimSpace(actorID), strings.TrimSpace(actorSource), string(oldJSON), string(newJSON), strings.TrimSpace(reason))
	return err
}

func (s *Store) wouldParentCreateCycle(ctx context.Context, tenant, childID, proposedParentID string) (bool, error) {
	// Walk ancestors of proposedParentID; if we encounter childID, setting parent creates a cycle.
	var found bool
	err := s.db.QueryRowContext(ctx, `
		WITH RECURSIVE ancestors(fid, depth) AS (
			SELECT parent_feature_id, 1
			FROM kb.ontology_features
			WHERE tenant_id = $1 AND feature_id = $2 AND parent_feature_id IS NOT NULL
			UNION ALL
			SELECT f.parent_feature_id, a.depth + 1
			FROM kb.ontology_features f
			JOIN ancestors a ON f.tenant_id = $1 AND f.feature_id = a.fid
			WHERE f.parent_feature_id IS NOT NULL AND a.depth < 32
		)
		SELECT EXISTS(SELECT 1 FROM ancestors WHERE fid = $3)
	`, tenant, proposedParentID, childID).Scan(&found)
	return found, err
}

func (s *Store) wouldRelationCreateCycle(ctx context.Context, tenant, sourceID, targetID, relationType string) (bool, error) {
	// Adding source -> target creates a cycle iff source is already reachable from target.
	var found bool
	err := s.db.QueryRowContext(ctx, `
		WITH RECURSIVE reach(fid, depth) AS (
			SELECT target_feature_id, 1
			FROM kb.ontology_feature_relations
			WHERE tenant_id = $1 AND source_feature_id = $2 AND relation_type = $3
			UNION ALL
			SELECT r.target_feature_id, reach.depth + 1
			FROM kb.ontology_feature_relations r
			JOIN reach ON r.tenant_id = $1 AND r.source_feature_id = reach.fid AND r.relation_type = $3
			WHERE reach.depth < 32
		)
		SELECT EXISTS(SELECT 1 FROM reach WHERE fid = $4)
	`, tenant, targetID, relationType, sourceID).Scan(&found)
	return found, err
}

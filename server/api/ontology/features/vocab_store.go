package features

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// EnsureTenantVocabularies seeds the 7 core system statuses and starter types for a tenant
// if not yet present (idempotent).
func (s *Store) EnsureTenantVocabularies(ctx context.Context, tenantID string) error {
	tenant := normalizeTenant(tenantID)
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM kb.ontology_feature_statuses WHERE tenant_id = $1`, tenant).Scan(&count); err != nil {
		return fmt.Errorf("check tenant feature statuses: %w (MID-20261212-17)", err)
	}
	if count == 0 {
		_, err := s.db.ExecContext(ctx, `
			INSERT INTO kb.ontology_feature_statuses
				(tenant_id, code, label, description, phase_group, is_system, is_terminal, sort_order, color, created_by)
			VALUES
				($1, 'proposal',   'Proposal',     'Initial idea captured; under exploration or drafting.', 'ideation', TRUE, FALSE, 10, '#64748b', 'system'),
				($1, 'review',     'Review',       'Under technical, product, or architectural review.',    'planning', TRUE, FALSE, 20, '#3b82f6', 'system'),
				($1, 'approve',    'Approved',     'Approved for implementation; ready to schedule/spec.',  'planning', TRUE, FALSE, 30, '#8b5cf6', 'system'),
				($1, 'implement',  'Implementing', 'Actively being built (code, migrations, UI).',          'delivery', TRUE, FALSE, 40, '#f59e0b', 'system'),
				($1, 'test',       'Testing',      'Implemented; undergoing QA, staging, or evaluation.',   'delivery', TRUE, FALSE, 50, '#06b6d4', 'system'),
				($1, 'production', 'Production',   'Live and available in production.',                     'live',     TRUE, FALSE, 60, '#10b981', 'system'),
				($1, 'abandon',    'Abandoned',    'Dropped, rejected, or superseded; no further work.',    'closed',   TRUE, TRUE,  70, '#ef4444', 'system')
			ON CONFLICT (tenant_id, code) DO NOTHING
		`, tenant)
		if err != nil {
			return fmt.Errorf("seed tenant feature statuses: %w (MID-20261212-34)", err)
		}
	}

	var typeCount int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM kb.ontology_feature_types WHERE tenant_id = $1`, tenant).Scan(&typeCount); err != nil {
		return fmt.Errorf("check tenant feature types: %w (MID-20261212-40)", err)
	}
	if typeCount == 0 {
		_, err := s.db.ExecContext(ctx, `
			INSERT INTO kb.ontology_feature_types
				(tenant_id, code, label, description, is_system, sort_order, created_by)
			VALUES
				($1, 'general',        'General',         'General system capability.',                 TRUE, 10,  'system'),
				($1, 'core_platform',  'Core Platform',   'Core backend and platform infrastructure.',  TRUE, 20,  'system'),
				($1, 'ui_ux',          'UI / UX',         'User interface and user experience.',        TRUE, 30,  'system'),
				($1, 'data_pipeline',  'Data Pipeline',   'Document processing, ingestion, indexing.',  TRUE, 40,  'system'),
				($1, 'ai_agent',       'AI / Agent',      'Agent workflows, skills, tools, LLM flows.', TRUE, 50,  'system'),
				($1, 'ontology',       'Ontology',        'Ontology objects, relations, knowledge graph.', TRUE, 60, 'system'),
				($1, 'integration',    'Integration',     'External service and API integrations.',     TRUE, 70,  'system'),
				($1, 'security_auth',  'Security & Auth', 'Identity, permissions, and security.',       TRUE, 80,  'system'),
				($1, 'observability',  'Observability',   'Telemetry, logging, monitoring, alerts.',    TRUE, 90,  'system'),
				($1, 'developer_tool', 'Developer Tool',  'CLI tools, build workflows, dev utilities.', TRUE, 100, 'system')
			ON CONFLICT (tenant_id, code) DO NOTHING
		`, tenant)
		if err != nil {
			return fmt.Errorf("seed tenant feature types: %w (MID-20261212-60)", err)
		}
	}
	return nil
}

// --- Statuses ---

func (s *Store) ListStatuses(ctx context.Context, tenantID string) ([]FeatureStatus, error) {
	tenant := normalizeTenant(tenantID)
	if err := s.EnsureTenantVocabularies(ctx, tenant); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT tenant_id, code, label, description, phase_group, is_system, is_terminal, sort_order, color, created_by, created_at
		FROM kb.ontology_feature_statuses
		WHERE tenant_id = $1
		ORDER BY sort_order ASC, code ASC
	`, tenant)
	if err != nil {
		return nil, fmt.Errorf("list feature statuses: %w (MID-20261212-80)", err)
	}
	defer rows.Close()
	out := make([]FeatureStatus, 0)
	for rows.Next() {
		var st FeatureStatus
		if err := rows.Scan(&st.TenantID, &st.Code, &st.Label, &st.Description, &st.PhaseGroup,
			&st.IsSystem, &st.IsTerminal, &st.SortOrder, &st.Color, &st.CreatedBy, &st.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

func (s *Store) CreateStatus(ctx context.Context, tenantID string, in FeatureStatus) (*FeatureStatus, error) {
	tenant := normalizeTenant(tenantID)
	if err := s.EnsureTenantVocabularies(ctx, tenant); err != nil {
		return nil, err
	}
	code := normalizeCode(in.Code)
	if !ValidateCode(code) {
		return nil, fmt.Errorf("%w: invalid status code %q (MID-20261212-03)", ErrInvalidInput, in.Code)
	}
	label := strings.TrimSpace(in.Label)
	if label == "" {
		return nil, fmt.Errorf("%w: status label is required (MID-20261212-07)", ErrInvalidInput)
	}
	pg := normalizeCode(in.PhaseGroup)
	if pg == "" {
		pg = "ideation"
	}
	if !validPhaseGroups[pg] {
		return nil, fmt.Errorf("%w: invalid phase_group %q (MID-20261212-14)", ErrInvalidInput, in.PhaseGroup)
	}
	sortOrder := in.SortOrder
	if sortOrder <= 0 {
		sortOrder = 100
	}

	var out FeatureStatus
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO kb.ontology_feature_statuses
			(tenant_id, code, label, description, phase_group, is_system, is_terminal, sort_order, color, created_by)
		VALUES ($1, $2, $3, $4, $5, FALSE, $6, $7, $8, $9)
		RETURNING tenant_id, code, label, description, phase_group, is_system, is_terminal, sort_order, color, created_by, created_at
	`, tenant, code, label, strings.TrimSpace(in.Description), pg, in.IsTerminal, sortOrder, strings.TrimSpace(in.Color), strings.TrimSpace(in.CreatedBy)).Scan(
		&out.TenantID, &out.Code, &out.Label, &out.Description, &out.PhaseGroup,
		&out.IsSystem, &out.IsTerminal, &out.SortOrder, &out.Color, &out.CreatedBy, &out.CreatedAt,
	)
	if err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			return nil, fmt.Errorf("%w: status %q already exists (MID-20261212-33)", ErrDuplicate, code)
		}
		return nil, fmt.Errorf("create feature status: %w (MID-20261212-35)", err)
	}
	return &out, nil
}

func (s *Store) UpdateStatus(ctx context.Context, tenantID, code string, in FeatureStatus) (*FeatureStatus, error) {
	tenant := normalizeTenant(tenantID)
	c := normalizeCode(code)
	label := strings.TrimSpace(in.Label)
	if label == "" {
		return nil, fmt.Errorf("%w: status label is required (MID-20261212-45)", ErrInvalidInput)
	}
	pg := normalizeCode(in.PhaseGroup)
	if pg != "" && !validPhaseGroups[pg] {
		return nil, fmt.Errorf("%w: invalid phase_group %q (MID-20261212-49)", ErrInvalidInput, in.PhaseGroup)
	}

	var out FeatureStatus
	err := s.db.QueryRowContext(ctx, `
		UPDATE kb.ontology_feature_statuses
		SET label = $1,
		    description = $2,
		    phase_group = COALESCE(NULLIF($3, ''), phase_group),
		    is_terminal = $4,
		    sort_order = CASE WHEN $5 > 0 THEN $5 ELSE sort_order END,
		    color = $6
		WHERE tenant_id = $7 AND code = $8
		RETURNING tenant_id, code, label, description, phase_group, is_system, is_terminal, sort_order, color, created_by, created_at
	`, label, strings.TrimSpace(in.Description), pg, in.IsTerminal, in.SortOrder, strings.TrimSpace(in.Color), tenant, c).Scan(
		&out.TenantID, &out.Code, &out.Label, &out.Description, &out.PhaseGroup,
		&out.IsSystem, &out.IsTerminal, &out.SortOrder, &out.Color, &out.CreatedBy, &out.CreatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("update feature status: %w (MID-20261212-71)", err)
	}
	return &out, nil
}

func (s *Store) DeleteStatus(ctx context.Context, tenantID, code string) error {
	tenant := normalizeTenant(tenantID)
	c := normalizeCode(code)
	var isSystem bool
	err := s.db.QueryRowContext(ctx, `SELECT is_system FROM kb.ontology_feature_statuses WHERE tenant_id = $1 AND code = $2`, tenant, c).Scan(&isSystem)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if isSystem {
		return fmt.Errorf("%w: system status %q cannot be deleted (MID-20261212-88)", ErrProtectedRecord, c)
	}
	var inUse int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM kb.ontology_features WHERE tenant_id = $1 AND status = $2 AND deleted_at IS NULL`, tenant, c).Scan(&inUse); err != nil {
		return err
	}
	if inUse > 0 {
		return fmt.Errorf("%w: status %q is used by %d feature(s) (MID-20261212-95)", ErrProtectedRecord, c, inUse)
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM kb.ontology_feature_statuses WHERE tenant_id = $1 AND code = $2`, tenant, c)
	return err
}

// --- Types & Subtypes ---

func (s *Store) ListTypes(ctx context.Context, tenantID string) ([]FeatureType, error) {
	tenant := normalizeTenant(tenantID)
	if err := s.EnsureTenantVocabularies(ctx, tenant); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT tenant_id, code, label, description, is_system, sort_order, created_by, created_at
		FROM kb.ontology_feature_types
		WHERE tenant_id = $1
		ORDER BY sort_order ASC, code ASC
	`, tenant)
	if err != nil {
		return nil, fmt.Errorf("list feature types: %w (MID-20261212-16)", err)
	}
	defer rows.Close()

	types := make([]FeatureType, 0)
	byCode := map[string]int{}
	for rows.Next() {
		var ft FeatureType
		if err := rows.Scan(&ft.TenantID, &ft.Code, &ft.Label, &ft.Description, &ft.IsSystem, &ft.SortOrder, &ft.CreatedBy, &ft.CreatedAt); err != nil {
			return nil, err
		}
		ft.Subtypes = []FeatureSubtype{}
		byCode[ft.Code] = len(types)
		types = append(types, ft)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	srows, err := s.db.QueryContext(ctx, `
		SELECT tenant_id, type_code, code, label, description, is_system, sort_order, created_by, created_at
		FROM kb.ontology_feature_subtypes
		WHERE tenant_id = $1
		ORDER BY sort_order ASC, code ASC
	`, tenant)
	if err != nil {
		return nil, fmt.Errorf("list feature subtypes: %w (MID-20261212-42)", err)
	}
	defer srows.Close()
	for srows.Next() {
		var st FeatureSubtype
		if err := srows.Scan(&st.TenantID, &st.TypeCode, &st.Code, &st.Label, &st.Description, &st.IsSystem, &st.SortOrder, &st.CreatedBy, &st.CreatedAt); err != nil {
			return nil, err
		}
		if idx, ok := byCode[st.TypeCode]; ok {
			types[idx].Subtypes = append(types[idx].Subtypes, st)
		}
	}
	return types, srows.Err()
}

func (s *Store) CreateType(ctx context.Context, tenantID string, in FeatureType) (*FeatureType, error) {
	tenant := normalizeTenant(tenantID)
	if err := s.EnsureTenantVocabularies(ctx, tenant); err != nil {
		return nil, err
	}
	code := normalizeCode(in.Code)
	if !ValidateCode(code) {
		return nil, fmt.Errorf("%w: invalid type code %q (MID-20261212-65)", ErrInvalidInput, in.Code)
	}
	label := strings.TrimSpace(in.Label)
	if label == "" {
		return nil, fmt.Errorf("%w: type label is required (MID-20261212-69)", ErrInvalidInput)
	}
	sortOrder := in.SortOrder
	if sortOrder <= 0 {
		sortOrder = 100
	}
	var out FeatureType
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO kb.ontology_feature_types (tenant_id, code, label, description, is_system, sort_order, created_by)
		VALUES ($1, $2, $3, $4, FALSE, $5, $6)
		RETURNING tenant_id, code, label, description, is_system, sort_order, created_by, created_at
	`, tenant, code, label, strings.TrimSpace(in.Description), sortOrder, strings.TrimSpace(in.CreatedBy)).Scan(
		&out.TenantID, &out.Code, &out.Label, &out.Description, &out.IsSystem, &out.SortOrder, &out.CreatedBy, &out.CreatedAt,
	)
	if err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			return nil, fmt.Errorf("%w: type %q already exists (MID-20261212-84)", ErrDuplicate, code)
		}
		return nil, fmt.Errorf("create feature type: %w (MID-20261212-86)", err)
	}
	out.Subtypes = []FeatureSubtype{}
	return &out, nil
}

func (s *Store) DeleteType(ctx context.Context, tenantID, code string) error {
	tenant := normalizeTenant(tenantID)
	c := normalizeCode(code)
	var isSystem bool
	err := s.db.QueryRowContext(ctx, `SELECT is_system FROM kb.ontology_feature_types WHERE tenant_id = $1 AND code = $2`, tenant, c).Scan(&isSystem)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if isSystem {
		return fmt.Errorf("%w: system type %q cannot be deleted (MID-20261212-03)", ErrProtectedRecord, c)
	}
	var inUse int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM kb.ontology_features WHERE tenant_id = $1 AND feature_type = $2 AND deleted_at IS NULL`, tenant, c).Scan(&inUse); err != nil {
		return err
	}
	if inUse > 0 {
		return fmt.Errorf("%w: type %q is used by %d feature(s) (MID-20261212-10)", ErrProtectedRecord, c, inUse)
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM kb.ontology_feature_types WHERE tenant_id = $1 AND code = $2`, tenant, c)
	return err
}

func (s *Store) CreateSubtype(ctx context.Context, tenantID, typeCode string, in FeatureSubtype) (*FeatureSubtype, error) {
	tenant := normalizeTenant(tenantID)
	tc := normalizeCode(typeCode)
	if err := s.validateTypeExists(ctx, tenant, tc); err != nil {
		return nil, err
	}
	code := normalizeCode(in.Code)
	if !ValidateCode(code) {
		return nil, fmt.Errorf("%w: invalid subtype code %q (MID-20261212-25)", ErrInvalidInput, in.Code)
	}
	label := strings.TrimSpace(in.Label)
	if label == "" {
		return nil, fmt.Errorf("%w: subtype label is required (MID-20261212-29)", ErrInvalidInput)
	}
	sortOrder := in.SortOrder
	if sortOrder <= 0 {
		sortOrder = 100
	}
	var out FeatureSubtype
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO kb.ontology_feature_subtypes (tenant_id, type_code, code, label, description, is_system, sort_order, created_by)
		VALUES ($1, $2, $3, $4, $5, FALSE, $6, $7)
		RETURNING tenant_id, type_code, code, label, description, is_system, sort_order, created_by, created_at
	`, tenant, tc, code, label, strings.TrimSpace(in.Description), sortOrder, strings.TrimSpace(in.CreatedBy)).Scan(
		&out.TenantID, &out.TypeCode, &out.Code, &out.Label, &out.Description, &out.IsSystem, &out.SortOrder, &out.CreatedBy, &out.CreatedAt,
	)
	if err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			return nil, fmt.Errorf("%w: subtype %q already exists under %q (MID-20261212-44)", ErrDuplicate, code, tc)
		}
		return nil, fmt.Errorf("create feature subtype: %w (MID-20261212-46)", err)
	}
	return &out, nil
}

func (s *Store) DeleteSubtype(ctx context.Context, tenantID, typeCode, code string) error {
	tenant := normalizeTenant(tenantID)
	tc := normalizeCode(typeCode)
	c := normalizeCode(code)
	var inUse int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM kb.ontology_features WHERE tenant_id = $1 AND feature_type = $2 AND feature_subtype = $3 AND deleted_at IS NULL`, tenant, tc, c).Scan(&inUse); err != nil {
		return err
	}
	if inUse > 0 {
		return fmt.Errorf("%w: subtype %q is used by %d feature(s) (MID-20261212-58)", ErrProtectedRecord, c, inUse)
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM kb.ontology_feature_subtypes WHERE tenant_id = $1 AND type_code = $2 AND code = $3`, tenant, tc, c)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// --- Validation helpers ---

func (s *Store) validateStatusExists(ctx context.Context, tenant, status string) error {
	var ok bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM kb.ontology_feature_statuses WHERE tenant_id = $1 AND code = $2)`, tenant, status).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%w: unknown status %q (MID-20261212-79)", ErrInvalidInput, status)
	}
	return nil
}

func (s *Store) validateTypeExists(ctx context.Context, tenant, ftype string) error {
	var ok bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM kb.ontology_feature_types WHERE tenant_id = $1 AND code = $2)`, tenant, ftype).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%w: unknown feature_type %q (MID-20261212-90)", ErrInvalidInput, ftype)
	}
	return nil
}

func (s *Store) validateSubtypeExists(ctx context.Context, tenant, ftype, fsubtype string) error {
	var ok bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM kb.ontology_feature_subtypes WHERE tenant_id = $1 AND type_code = $2 AND code = $3)`, tenant, ftype, fsubtype).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%w: unknown feature_subtype %q for type %q (MID-20261212-01)", ErrInvalidInput, fsubtype, ftype)
	}
	return nil
}

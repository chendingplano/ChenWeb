package features

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const (
	DefaultTenant = "default"
	DefaultStatus = "proposal"
	DefaultType   = "general"
)

var (
	ErrNotFound         = errors.New("feature not found")
	ErrInvalidInput     = errors.New("invalid input")
	ErrDuplicate        = errors.New("already exists")
	ErrCycleDetected    = errors.New("cycle detected in feature graph")
	ErrProtectedRecord  = errors.New("system or in-use record cannot be deleted")
	validCodePattern    = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	validPhaseGroups    = map[string]bool{"ideation": true, "planning": true, "delivery": true, "live": true, "closed": true}
	validPriorities     = map[string]bool{"": true, "p0": true, "p1": true, "p2": true, "p3": true}
	validDocKinds       = map[string]bool{"agent_doc": true, "dev_plan": true, "openspec": true, "repo_doc": true, "kb_input": true}
	validDocRoles       = map[string]bool{"rqmt": true, "design": true, "devdoc": true, "review": true, "bug": true, "plan": true, "reference": true}
	validModuleRoles    = map[string]bool{"implements": true, "uses": true, "extends": true, "candidate": true}
	validRelationTypes  = map[string]bool{"depends_on": true, "extends": true, "supersedes": true, "conflicts_with": true, "related_to": true}
	validLinkTypes      = map[string]bool{"reference": true, "competitor": true, "design": true, "spec": true, "issue": true, "pr": true, "demo": true, "other": true}
	validSourceTypes    = map[string]bool{"": true, "user_request": true, "internal_research": true, "customer_feedback": true, "competitor_analysis": true, "bug_report": true, "agent_suggestion": true, "external_article": true, "other": true}
)

// ReferenceLink is a structured external URL attached to a Feature.
type ReferenceLink struct {
	URL      string `json:"url"`
	Title    string `json:"title,omitempty"`
	LinkType string `json:"link_type,omitempty"`
	Notes    string `json:"notes,omitempty"`
}

// Feature represents a canonical Feature ontology object in kb.ontology_features.
type Feature struct {
	ID              int64                  `json:"id"`
	TenantID        string                 `json:"tenant_id"`
	FeatureID       string                 `json:"feature_id"`
	Name            string                 `json:"name"`
	Summary         string                 `json:"summary"`
	Description     string                 `json:"description"`
	Keywords        []string               `json:"keywords"`
	FeatureType     string                 `json:"feature_type"`
	FeatureSubtype  string                 `json:"feature_subtype"`
	Status          string                 `json:"status"`
	StatusReason    string                 `json:"status_reason"`
	Priority        string                 `json:"priority"`
	TargetApps      []string               `json:"target_apps"`
	ParentFeatureID string                 `json:"parent_feature_id,omitempty"`
	CreatorID       string                 `json:"creator_id"`
	CreatorName     string                 `json:"creator_name,omitempty"`
	OwnerID         string                 `json:"owner_id"`
	OwnerName       string                 `json:"owner_name,omitempty"`
	SourceType      string                 `json:"source_type"`
	SourceDetail    string                 `json:"source_detail"`
	SourceRef       string                 `json:"source_ref"`
	Links           []ReferenceLink        `json:"links"`
	Metadata        map[string]interface{} `json:"metadata,omitempty"`
	UpdatedBy       string                 `json:"updated_by"`
	CreatedAt       time.Time              `json:"created_at"`
	UpdatedAt       time.Time              `json:"updated_at"`
	DeletedAt       *time.Time             `json:"deleted_at,omitempty"`

	// Enriched summary counts for list responses.
	DocumentCount int `json:"document_count,omitempty"`
	ModuleCount   int `json:"module_count,omitempty"`
	ChildCount    int `json:"child_count,omitempty"`
}

// FeatureDocumentLink binds a Feature to an Agent Doc, Dev Plan, OpenSpec, repo doc, or KB input.
type FeatureDocumentLink struct {
	ID         int64     `json:"id"`
	TenantID   string    `json:"tenant_id"`
	FeatureID  string    `json:"feature_id"`
	DocKind    string    `json:"doc_kind"`
	DocRef     string    `json:"doc_ref"`
	DocRole    string    `json:"doc_role"`
	Notes      string    `json:"notes"`
	CreatedBy  string    `json:"created_by"`
	CreatedAt  time.Time `json:"created_at"`
	// Live enriched fields for agent_doc links.
	DocTitle   string     `json:"doc_title,omitempty"`
	DocType    string     `json:"doc_type,omitempty"`
	DocSummary string     `json:"doc_summary,omitempty"`
	DocID      int64      `json:"doc_id,omitempty"`
	DocUpdated *time.Time `json:"doc_updated_at,omitempty"`
}

// FeatureModuleLink binds a Feature to a Reusable Module in kb.reusable_modules.
type FeatureModuleLink struct {
	ID               int64     `json:"id"`
	TenantID         string    `json:"tenant_id"`
	FeatureID        string    `json:"feature_id"`
	ModuleID         string    `json:"module_id"`
	RelationRole     string    `json:"relation_role"`
	Notes            string    `json:"notes"`
	CreatedBy        string    `json:"created_by"`
	CreatedAt        time.Time `json:"created_at"`
	// Live enriched fields from kb.reusable_modules.
	ModuleName       string `json:"module_name,omitempty"`
	ModuleType       string `json:"module_type,omitempty"`
	ModuleStatus     string `json:"module_status,omitempty"`
	ModuleCapability string `json:"module_capability,omitempty"`
	ModuleDocPath    string `json:"module_doc_path,omitempty"`
}

// FeatureRelation links two Features in the ontology graph.
type FeatureRelation struct {
	ID                int64     `json:"id"`
	TenantID          string    `json:"tenant_id"`
	SourceFeatureID   string    `json:"source_feature_id"`
	TargetFeatureID   string    `json:"target_feature_id"`
	RelationType      string    `json:"relation_type"`
	Notes             string    `json:"notes"`
	CreatedBy         string    `json:"created_by"`
	CreatedAt         time.Time `json:"created_at"`
	Direction         string    `json:"direction,omitempty"` // "outgoing" or "incoming"
	PeerFeatureID     string    `json:"peer_feature_id,omitempty"`
	PeerFeatureName   string    `json:"peer_feature_name,omitempty"`
	PeerFeatureStatus string    `json:"peer_feature_status,omitempty"`
}

// FeatureHistoryEntry records an immutable audit event on a Feature.
type FeatureHistoryEntry struct {
	ID          int64                  `json:"id"`
	TenantID    string                 `json:"tenant_id"`
	FeatureID   string                 `json:"feature_id"`
	EventType   string                 `json:"event_type"`
	ActorID     string                 `json:"actor_id"`
	ActorName   string                 `json:"actor_name,omitempty"`
	ActorSource string                 `json:"actor_source"`
	OldValues   map[string]interface{} `json:"old_values,omitempty"`
	NewValues   map[string]interface{} `json:"new_values,omitempty"`
	Reason      string                 `json:"reason"`
	CreatedAt   time.Time              `json:"created_at"`
}

// FeatureDetail is the full hydrated view of a Feature.
type FeatureDetail struct {
	Feature
	Documents []FeatureDocumentLink `json:"documents"`
	Modules   []FeatureModuleLink   `json:"modules"`
	Relations []FeatureRelation     `json:"relations"`
	Children  []Feature             `json:"children"`
	History   []FeatureHistoryEntry `json:"history"`
}

// FeatureStatus is an entry in kb.ontology_feature_statuses.
type FeatureStatus struct {
	TenantID    string    `json:"tenant_id"`
	Code        string    `json:"code"`
	Label       string    `json:"label"`
	Description string    `json:"description"`
	PhaseGroup  string    `json:"phase_group"`
	IsSystem    bool      `json:"is_system"`
	IsTerminal  bool      `json:"is_terminal"`
	SortOrder   int       `json:"sort_order"`
	Color       string    `json:"color"`
	CreatedBy   string    `json:"created_by"`
	CreatedAt   time.Time `json:"created_at"`
}

// FeatureType is an entry in kb.ontology_feature_types with its nested subtypes.
type FeatureType struct {
	TenantID    string           `json:"tenant_id"`
	Code        string           `json:"code"`
	Label       string           `json:"label"`
	Description string           `json:"description"`
	IsSystem    bool             `json:"is_system"`
	SortOrder   int              `json:"sort_order"`
	CreatedBy   string           `json:"created_by"`
	CreatedAt   time.Time        `json:"created_at"`
	Subtypes    []FeatureSubtype `json:"subtypes"`
}

// FeatureSubtype is an entry in kb.ontology_feature_subtypes.
type FeatureSubtype struct {
	TenantID    string    `json:"tenant_id"`
	TypeCode    string    `json:"type_code"`
	Code        string    `json:"code"`
	Label       string    `json:"label"`
	Description string    `json:"description"`
	IsSystem    bool      `json:"is_system"`
	SortOrder   int       `json:"sort_order"`
	CreatedBy   string    `json:"created_by"`
	CreatedAt   time.Time `json:"created_at"`
}

// ListFeaturesFilter controls GET /api/v1/kb/ontology/features.
type ListFeaturesFilter struct {
	TenantID         string
	Search           string
	Status           string
	PhaseGroup       string
	FeatureType      string
	FeatureSubtype   string
	TargetApp        string
	Keyword          string
	CreatorID        string
	OwnerID          string
	ParentFeatureID  string
	IncludeAbandoned bool
	Limit            int
	Offset           int
}

// CreateFeatureInput holds fields for creating a Feature.
type CreateFeatureInput struct {
	TenantID        string                 `json:"tenant_id"`
	Name            string                 `json:"name"`
	Summary         string                 `json:"summary"`
	Description     string                 `json:"description"`
	Keywords        []string               `json:"keywords"`
	FeatureType     string                 `json:"feature_type"`
	FeatureSubtype  string                 `json:"feature_subtype"`
	Status          string                 `json:"status"`
	StatusReason    string                 `json:"status_reason"`
	Priority        string                 `json:"priority"`
	TargetApps      []string               `json:"target_apps"`
	ParentFeatureID string                 `json:"parent_feature_id"`
	OwnerID         string                 `json:"owner_id"`
	SourceType      string                 `json:"source_type"`
	SourceDetail    string                 `json:"source_detail"`
	SourceRef       string                 `json:"source_ref"`
	Links           []ReferenceLink        `json:"links"`
	Metadata        map[string]interface{} `json:"metadata"`
	ActorID         string                 `json:"-"`
	ActorSource     string                 `json:"-"`
}

// UpdateFeatureInput holds mutable fields for updating a Feature.
type UpdateFeatureInput struct {
	Name            *string                `json:"name"`
	Summary         *string                `json:"summary"`
	Description     *string                `json:"description"`
	Keywords        *[]string              `json:"keywords"`
	FeatureType     *string                `json:"feature_type"`
	FeatureSubtype  *string                `json:"feature_subtype"`
	Status          *string                `json:"status"`
	StatusReason    *string                `json:"status_reason"`
	Priority        *string                `json:"priority"`
	TargetApps      *[]string              `json:"target_apps"`
	ParentFeatureID *string                `json:"parent_feature_id"`
	OwnerID         *string                `json:"owner_id"`
	SourceType      *string                `json:"source_type"`
	SourceDetail    *string                `json:"source_detail"`
	SourceRef       *string                `json:"source_ref"`
	Links           *[]ReferenceLink       `json:"links"`
	Metadata        map[string]interface{} `json:"metadata"`
	ActorID         string                 `json:"-"`
	ActorSource     string                 `json:"-"`
}

// FormatFeatureID formats a positive sequence number as feature-<ddd> (min 3 digits).
func FormatFeatureID(seq int64) string {
	return fmt.Sprintf("feature-%03d", seq)
}

func normalizeTenant(tenantID string) string {
	t := strings.TrimSpace(tenantID)
	if t == "" {
		return DefaultTenant
	}
	return t
}

func normalizeCode(raw string) string {
	return strings.ToLower(strings.TrimSpace(raw))
}

// ValidateCode checks that a vocabulary code matches ^[a-z0-9][a-z0-9_-]{0,63}$.
func ValidateCode(code string) bool {
	return validCodePattern.MatchString(code)
}

// NormalizeStringList trims, drops empties, and deduplicates preserving order.
func NormalizeStringList(items []string) []string {
	out := make([]string, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, raw := range items {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		key := strings.ToLower(s)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, s)
	}
	return out
}

// NormalizeAndValidateLinks validates URLs (http/https only) and deduplicates by URL.
func NormalizeAndValidateLinks(links []ReferenceLink) ([]ReferenceLink, error) {
	out := make([]ReferenceLink, 0, len(links))
	seen := make(map[string]bool, len(links))
	for _, raw := range links {
		u := strings.TrimSpace(raw.URL)
		if u == "" {
			continue
		}
		parsed, err := url.Parse(u)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return nil, fmt.Errorf("%w: invalid link URL %q (must be http:// or https://)", ErrInvalidInput, u)
		}
		key := strings.ToLower(u)
		if seen[key] {
			continue
		}
		seen[key] = true
		lt := normalizeCode(raw.LinkType)
		if lt == "" {
			lt = "reference"
		}
		if !validLinkTypes[lt] {
			return nil, fmt.Errorf("%w: invalid link_type %q", ErrInvalidInput, raw.LinkType)
		}
		title := strings.TrimSpace(raw.Title)
		if title == "" {
			title = parsed.Host + parsed.Path
		}
		out = append(out, ReferenceLink{
			URL:      u,
			Title:    title,
			LinkType: lt,
			Notes:    strings.TrimSpace(raw.Notes),
		})
	}
	return out, nil
}

package topics

import (
	"fmt"
	"strings"
	"time"
)

const (
	// Topic-artifact binding roles.
	BindingRolePrimary   = "primary"
	BindingRoleSecondary = "secondary"
	BindingRoleMentioned = "mentioned"

	// Topic-artifact assignment methods.
	AssignMethodManual              = "manual"
	AssignMethodLineSpanInheritance = "line_span_inheritance"
	AssignMethodDirectLLM           = "direct_llm"
	AssignMethodKeywordInference    = "keyword_inference"
	AssignMethodSemanticEmbedding   = "semantic_embedding"
	AssignMethodRuleBased           = "rule_based"

	// Topic-artifact link statuses.
	LinkStatusActive     = "active"
	LinkStatusSuppressed = "suppressed"

	// Topic-to-topic relation families.
	RelationFamilyTaxonomic    = "taxonomic"
	RelationFamilyLogical      = "logical"
	RelationFamilyWorkflow     = "workflow"
	RelationFamilyLexical      = "lexical"
	RelationFamilySemantic     = "semantic"
	RelationFamilyCoOccurrence = "co_occurrence"
	RelationFamilyBehavioral   = "behavioral"

	// Topic-to-topic relation kinds.
	RelKindBroader             = "broader"
	RelKindNarrower            = "narrower"
	RelKindPrerequisiteOf      = "prerequisite_of"
	RelKindDependsOn           = "depends_on"
	RelKindCauses              = "causes"
	RelKindCausedBy            = "caused_by"
	RelKindPartOf              = "part_of"
	RelKindHasPart             = "has_part"
	RelKindGoverns             = "governs"
	RelKindGovernedBy          = "governed_by"
	RelKindSupersedes          = "supersedes"
	RelKindSupersededBy        = "superseded_by"
	RelKindContradicts         = "contradicts"
	RelKindRelated             = "related"
	RelKindNextStep            = "next_step"
	RelKindPreviousStep        = "previous_step"
	RelKindAlternativeTo       = "alternative_to"
	RelKindFallbackFor         = "fallback_for"
	RelKindSharedKeywords      = "shared_keywords"
	RelKindSemanticallySimilar = "semantically_similar"
	RelKindCoOccursWith        = "co_occurs_with"
	RelKindCoViewedWith        = "co_viewed_with"
	RelKindFollowedByView      = "followed_by_view"

	// Topic-to-topic relation sources.
	RelSourceManual               = "manual"
	RelSourceLLM                  = "llm"
	RelSourceImport               = "import"
	RelSourceComputedKeyword      = "computed_keyword"
	RelSourceComputedEmbedding    = "computed_embedding"
	RelSourceComputedCoOccurrence = "computed_cooccurrence"
	RelSourceComputedBehavioral   = "computed_behavioral"

	// Topic-to-topic relation statuses.
	RelStatusActive     = "active"
	RelStatusProposed   = "proposed"
	RelStatusSuppressed = "suppressed"

	// Phase C line-span inheritance thresholds (Confirmed Decision #1: Option B).
	DefaultMinLineOverlapRatio = 0.25
	DefaultPrimaryOverlapRatio = 0.60
)

// AllowedArtifactTypes is the canonical allowlist of connectable artifact_type values
// aligned with kb.search_artifacts partitions and +CAPSULE.md (20261211-03-rqmt).
var AllowedArtifactTypes = map[string]bool{
	// Implemented doc-processor artifacts
	"chunk":               true,
	"metric":              true,
	"provision":           true,
	"reference":           true,
	"inventory_item":      true,
	"product":             true,
	"summary":             true,
	"scene_block":         true,
	"semantic_projection": true,
	"entity":              true,
	"relation":            true,
	"doc_image":           true,
	// Document & platform-level artifacts
	"document":  true,
	"agent_doc": true,
	"knowledge": true,
	"feature":   true,
	// Forward-compatible proposed doc-processor artifacts
	"identifier":        true,
	"fact":              true,
	"decision":          true,
	"conclusion":        true,
	"conflict":          true,
	"historical_change": true,
	"open_question":     true,
	"workflow":          true,
}

var relationKindFamily = map[string]string{
	RelKindBroader:             RelationFamilyTaxonomic,
	RelKindNarrower:            RelationFamilyTaxonomic,
	RelKindPrerequisiteOf:      RelationFamilyLogical,
	RelKindDependsOn:           RelationFamilyLogical,
	RelKindCauses:              RelationFamilyLogical,
	RelKindCausedBy:            RelationFamilyLogical,
	RelKindPartOf:              RelationFamilyLogical,
	RelKindHasPart:             RelationFamilyLogical,
	RelKindGoverns:             RelationFamilyLogical,
	RelKindGovernedBy:          RelationFamilyLogical,
	RelKindSupersedes:          RelationFamilyLogical,
	RelKindSupersededBy:        RelationFamilyLogical,
	RelKindContradicts:         RelationFamilyLogical,
	RelKindRelated:             RelationFamilyLogical,
	RelKindNextStep:            RelationFamilyWorkflow,
	RelKindPreviousStep:        RelationFamilyWorkflow,
	RelKindAlternativeTo:       RelationFamilyWorkflow,
	RelKindFallbackFor:         RelationFamilyWorkflow,
	RelKindSharedKeywords:      RelationFamilyLexical,
	RelKindSemanticallySimilar: RelationFamilySemantic,
	RelKindCoOccursWith:        RelationFamilyCoOccurrence,
	RelKindCoViewedWith:        RelationFamilyBehavioral,
	RelKindFollowedByView:      RelationFamilyBehavioral,
}

var symmetricRelationKinds = map[string]bool{
	RelKindRelated:             true,
	RelKindContradicts:         true,
	RelKindAlternativeTo:       true,
	RelKindSharedKeywords:      true,
	RelKindSemanticallySimilar: true,
	RelKindCoOccursWith:        true,
	RelKindCoViewedWith:        true,
}

var acyclicRelationKinds = map[string]bool{
	RelKindBroader:        true,
	RelKindNarrower:       true,
	RelKindPartOf:         true,
	RelKindHasPart:        true,
	RelKindPrerequisiteOf: true,
	RelKindDependsOn:      true,
}

var inverseRelationKind = map[string]string{
	RelKindBroader:        RelKindNarrower,
	RelKindNarrower:       RelKindBroader,
	RelKindPrerequisiteOf: RelKindDependsOn,
	RelKindDependsOn:      RelKindPrerequisiteOf,
	RelKindCauses:         RelKindCausedBy,
	RelKindCausedBy:       RelKindCauses,
	RelKindPartOf:         RelKindHasPart,
	RelKindHasPart:        RelKindPartOf,
	RelKindGoverns:        RelKindGovernedBy,
	RelKindGovernedBy:     RelKindGoverns,
	RelKindSupersedes:     RelKindSupersededBy,
	RelKindSupersededBy:   RelKindSupersedes,
	RelKindNextStep:       RelKindPreviousStep,
	RelKindPreviousStep:   RelKindNextStep,
}

// RelationFamilyForKind returns the canonical family for a relation_kind, or error if unknown.
func RelationFamilyForKind(kind string) (string, error) {
	fam, ok := relationKindFamily[strings.TrimSpace(kind)]
	if !ok {
		return "", fmt.Errorf("unsupported relation_kind %q (MID-20261211-80)", kind)
	}
	return fam, nil
}

// IsSymmetricRelationKind reports whether the relation kind is stored canonically with subject < object.
func IsSymmetricRelationKind(kind string) bool {
	return symmetricRelationKinds[strings.TrimSpace(kind)]
}

// IsAcyclicRelationKind reports whether cycles must be rejected for this relation kind.
func IsAcyclicRelationKind(kind string) bool {
	return acyclicRelationKinds[strings.TrimSpace(kind)]
}

// InverseRelationKind returns the inverse directed relation kind if one exists.
func InverseRelationKind(kind string) string {
	return inverseRelationKind[strings.TrimSpace(kind)]
}

// NormalizeRoleWeight returns the IDF co-topic weight for a binding role.
func NormalizeRoleWeight(role string) float64 {
	switch strings.TrimSpace(role) {
	case BindingRolePrimary:
		return 1.0
	case BindingRoleSecondary:
		return 0.6
	case BindingRoleMentioned:
		return 0.25
	default:
		return 0.6
	}
}

// RoleFromOverlapRatio maps a Phase C line overlap ratio to a binding role (Option B).
// Returns ("", false) when the ratio is below minRatio and should be skipped.
func RoleFromOverlapRatio(overlapRatio float64, singleLineArtifact bool) (string, bool) {
	if singleLineArtifact && overlapRatio > 0 {
		return BindingRolePrimary, true
	}
	if overlapRatio < DefaultMinLineOverlapRatio {
		return "", false
	}
	if overlapRatio >= DefaultPrimaryOverlapRatio {
		return BindingRolePrimary, true
	}
	return BindingRoleSecondary, true
}

// TopicArtifactLink represents one binding between a Canonical Topic and an artifact.
type TopicArtifactLink struct {
	ID                 int64          `json:"id"`
	TenantID           string         `json:"tenant_id"`
	CanonicalTopicID   string         `json:"canonical_topic_id"`
	TopicLabel         string         `json:"topic_label,omitempty"`
	TopicStatus        string         `json:"topic_status,omitempty"`
	ViaTopicID         string         `json:"via_topic_id,omitempty"`
	ArtifactType       string         `json:"artifact_type"`
	ArtifactID         string         `json:"artifact_id"`
	InputRecordID      *int64         `json:"input_record_id,omitempty"`
	Role               string         `json:"role"`
	RelevanceScore     float64        `json:"relevance_score"`
	AssignmentMethod   string         `json:"assignment_method"`
	IsSemanticAutoLink bool           `json:"is_semantic_auto_link"`
	Status             string         `json:"status"`
	Evidence           map[string]any `json:"evidence,omitempty"`
	AssignedBy         string         `json:"assigned_by,omitempty"`
	ReviewedBy         string         `json:"reviewed_by,omitempty"`
	ReviewedAt         *time.Time     `json:"reviewed_at,omitempty"`
	CreatedAt          time.Time      `json:"created_at"`
	UpdatedAt          time.Time      `json:"updated_at"`
}

// TopicArtifactFacet is a per-artifact-type count in a Topic Collection.
type TopicArtifactFacet struct {
	ArtifactType string `json:"artifact_type"`
	Count        int64  `json:"count"`
}

// TopicCollectionFilter filters GET /api/v1/kb/ontology/topics/:term_id/artifacts.
type TopicCollectionFilter struct {
	TenantID         string
	CanonicalTopicID string
	ArtifactTypes    []string
	Role             string
	AssignmentMethod string
	MinRelevance     *float64
	InputRecordID    *int64
	Status           string // default "active"
	IncludeNarrower  bool
	MaxDepth         int
	SortBy           string // "relevance", "updated_at", "artifact_type"
	PreferredLang    string
	Limit            int
	Offset           int
}

// TopicCollectionResult is the paginated response for a Topic's artifact collection.
type TopicCollectionResult struct {
	CanonicalTopicID string               `json:"canonical_topic_id"`
	Items            []TopicArtifactLink  `json:"results"`
	Facets           []TopicArtifactFacet `json:"facets"`
	Total            int64                `json:"total"`
}

// AttachArtifactTopicItem describes one topic attachment in a manual/API request.
type AttachArtifactTopicItem struct {
	CanonicalTopicID string         `json:"canonical_topic_id"`
	Role             string         `json:"role,omitempty"`
	RelevanceScore   *float64       `json:"relevance_score,omitempty"`
	AssignmentMethod string         `json:"assignment_method,omitempty"`
	Evidence         map[string]any `json:"evidence,omitempty"`
}

// AttachArtifactTopicsRequest binds one or more Canonical Topics to an artifact.
type AttachArtifactTopicsRequest struct {
	TenantID      string                    `json:"tenant_id"`
	ArtifactType  string                    `json:"artifact_type"`
	ArtifactID    string                    `json:"artifact_id"`
	InputRecordID *int64                    `json:"input_record_id,omitempty"`
	Actor         string                    `json:"-"`
	Topics        []AttachArtifactTopicItem `json:"topics"`
}

// AutoArtifactLinkInput is used by Phase C line-span inheritance to replace automated links.
type AutoArtifactLinkInput struct {
	CanonicalTopicID   string
	ArtifactType       string
	ArtifactID         string
	InputRecordID      int64
	Role               string
	RelevanceScore     float64
	AssignmentMethod   string
	IsSemanticAutoLink bool
	Evidence           map[string]any
}

// UpdateTopicArtifactLinkRequest updates role, confirms an auto-link, or suppresses/reactivates a link.
type UpdateTopicArtifactLinkRequest struct {
	TenantID string `json:"tenant_id"`
	LinkID   int64  `json:"-"`
	Role     string `json:"role,omitempty"`
	Status   string `json:"status,omitempty"` // "active" or "suppressed"
	Confirm  bool   `json:"confirm,omitempty"`
	Actor    string `json:"-"`
}

// SharedTopicSummary identifies a shared topic contributing to a 2-hop co-topic match.
type SharedTopicSummary struct {
	CanonicalTopicID string  `json:"canonical_topic_id"`
	DisplayLabel     string  `json:"display_label"`
	IDF              float64 `json:"idf"`
	Contribution     float64 `json:"contribution"`
}

// RelatedArtifactItem is an artifact discovered via 2-hop IDF-weighted co-topic traversal.
type RelatedArtifactItem struct {
	ArtifactType  string               `json:"artifact_type"`
	ArtifactID    string               `json:"artifact_id"`
	InputRecordID *int64               `json:"input_record_id,omitempty"`
	Score         float64              `json:"score"`
	SharedTopics  []SharedTopicSummary `json:"shared_topics"`
}

// TopicRelation represents a typed, weighted edge between two Canonical Topics.
type TopicRelation struct {
	ID                 int64          `json:"id"`
	TenantID           string         `json:"tenant_id"`
	SubjectTermID      string         `json:"subject_term_id"`
	ObjectTermID       string         `json:"object_term_id"`
	RelatedTermID      string         `json:"related_term_id,omitempty"`
	RelatedLabel       string         `json:"related_label,omitempty"`
	RelatedStatus      string         `json:"related_status,omitempty"`
	Direction          string         `json:"direction,omitempty"` // "outgoing", "incoming", "symmetric"
	RelationFamily     string         `json:"relation_family"`
	RelationKind       string         `json:"relation_kind"`
	ContextKey         string         `json:"context_key,omitempty"`
	Weight             float64        `json:"weight"`
	Confidence         float64        `json:"confidence"`
	BlendedScore       float64        `json:"blended_score,omitempty"`
	ExplainabilityTag  string         `json:"explainability_tag,omitempty"`
	Source             string         `json:"source"`
	Status             string         `json:"status"`
	Evidence           map[string]any `json:"evidence,omitempty"`
	ComputedAt         *time.Time     `json:"computed_at,omitempty"`
	ExpiresAt          *time.Time     `json:"expires_at,omitempty"`
	CreatedBy          string         `json:"created_by,omitempty"`
	ReviewedBy         string         `json:"reviewed_by,omitempty"`
	ReviewedAt         *time.Time     `json:"reviewed_at,omitempty"`
	CreatedAt          time.Time      `json:"created_at"`
	UpdatedAt          time.Time      `json:"updated_at"`
}

// CreateTopicRelationRequest creates a curated or proposed edge between two topics.
type CreateTopicRelationRequest struct {
	TenantID      string         `json:"tenant_id"`
	SubjectTermID string         `json:"subject_term_id"`
	ObjectTermID  string         `json:"object_term_id"`
	RelationKind  string         `json:"relation_kind"`
	ContextKey    string         `json:"context_key,omitempty"`
	Weight        *float64       `json:"weight,omitempty"`
	Confidence    *float64       `json:"confidence,omitempty"`
	Source        string         `json:"source,omitempty"`
	Status        string         `json:"status,omitempty"`
	Evidence      map[string]any `json:"evidence,omitempty"`
	Actor         string         `json:"-"`
}

// UpdateTopicRelationRequest confirms, edits, or suppresses an existing topic relation.
type UpdateTopicRelationRequest struct {
	TenantID   string         `json:"tenant_id"`
	RelationID int64          `json:"-"`
	Weight     *float64       `json:"weight,omitempty"`
	Confidence *float64       `json:"confidence,omitempty"`
	Status     string         `json:"status,omitempty"` // "active", "proposed", "suppressed"
	Confirm    bool           `json:"confirm,omitempty"`
	Evidence   map[string]any `json:"evidence,omitempty"`
	Actor      string         `json:"-"`
}

// ListTopicRelationsFilter queries relations for a given Canonical Topic.
type ListTopicRelationsFilter struct {
	TenantID      string
	TermID        string
	Family        string // optional filter by relation_family
	Kind          string // optional filter by relation_kind
	Status        string // default "active"
	ContextKey    string
	Blended       bool // when true, compute blended recommendation score & sort by it
	PreferredLang string
	Limit         int
}

// ComputeRelationsOptions configures background/on-demand computed topic relation generation.
type ComputeRelationsOptions struct {
	TenantID            string
	TopK                int     // default 10
	MinSemanticScore    float64 // default 0.72
	MinKeywordJaccard   float64 // default 0.15
	MinCoOccurrence     int     // default 2
	MinSessions         int     // default 5 (behavioral k-anonymity)
	MinActors           int     // default 3 (behavioral k-anonymity)
	HalfLifeDays        float64 // default 30 (behavioral time decay)
	IncludeBehavioral   bool
}

// ComputeRelationsReport summarizes how many edges each generator created/updated.
type ComputeRelationsReport struct {
	TenantID            string `json:"tenant_id"`
	SharedKeywordEdges  int    `json:"shared_keyword_edges"`
	SemanticEdges       int    `json:"semantic_edges"`
	CoOccurrenceEdges   int    `json:"co_occurrence_edges"`
	BehavioralCoView    int    `json:"behavioral_co_view_edges"`
	BehavioralFollowed  int    `json:"behavioral_followed_edges"`
	BehavioralSkipped   bool   `json:"behavioral_skipped"`
	BehavioralSkipCause string `json:"behavioral_skip_cause,omitempty"`
}

// TopicInteractionEvent is an append-only viewing/navigation event written to ClickHouse.
type TopicInteractionEvent struct {
	TenantID         string    `json:"tenant_id"`
	SessionHash      string    `json:"session_hash"`
	ActorHash        string    `json:"actor_hash"`
	CanonicalTopicID string    `json:"canonical_topic_id"`
	ArtifactType     string    `json:"artifact_type"`
	ArtifactID       string    `json:"artifact_id"`
	EventType        string    `json:"event_type"` // "view", "click", "bookmark", "citation_click"
	DwellMs          int64     `json:"dwell_ms"`
	OccurredAt       time.Time `json:"occurred_at"`
}

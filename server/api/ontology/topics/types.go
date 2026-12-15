// Package topics implements per-tenant Canonical Topic ontology objects stored
// in kb.ontology_terms (term_kind = 'topic'), kb.ontology_term_labels, and
// kb.ontology_term_redirects per requirement 20261211-01-rqmt.
package topics

import "time"

const (
	TermKindTopic            = "topic"
	TermKindKeyword          = "keyword"
	DefaultModuleID          = "topics"
	KeywordModuleID          = "keywords"
	DefaultTenant            = "demo"
	DefaultLang              = "en"
	DefaultTopK              = 10
	DefaultAutoLinkThreshold = 0.86
	// DuplicateHintMinScore is the lowest candidate score kept as a "likely
	// duplicate" hint on a topic. Resolve still shows lower-scoring candidates
	// for picking; only the stored hints are cut. With bge-m3, unrelated short
	// labels score about 0.45-0.56 and true duplicates (incl. translations)
	// 0.75 or more.
	DuplicateHintMinScore = 0.72

	StatusProposed   = "proposed"
	StatusApproved   = "approved"
	StatusMerged     = "merged"
	StatusRejected   = "rejected"
	StatusDeprecated = "deprecated"

	SourceManual = "manual"
	SourceLLM    = "llm"
	SourceImport = "import"

	LabelRolePref   = "prefLabel"
	LabelRoleAlt    = "altLabel"
	LabelRoleHidden = "hiddenLabel"

	MatchMethodExact              = "exact"
	MatchMethodSemanticAutoLinked = "semantic_auto_linked"
	MatchMethodProposedNew        = "proposed_new"
	MatchMethodManual             = "manual"
)

// TopicLabel represents a language-tagged SKOS label on a Canonical Topic.
type TopicLabel struct {
	ID            int64     `json:"id"`
	TermID        string    `json:"term_id"`
	TenantID      string    `json:"tenant_id"`
	Label         string    `json:"label"`
	NormalizedKey string    `json:"normalized_key"`
	Lang          string    `json:"lang"`
	LabelRole     string    `json:"label_role"`
	Status        string    `json:"status"`
	CreateTime    time.Time `json:"create_time,omitempty"`
	CreateBy      string    `json:"create_by,omitempty"`
}

// LabelInput is used when creating or updating labels on a topic.
type LabelInput struct {
	Label     string `json:"label"`
	Lang      string `json:"lang"`
	LabelRole string `json:"label_role"`
}

// TopicCandidate is a ranked match returned by exact or hybrid search.
type TopicCandidate struct {
	TermID           string  `json:"term_id"`
	PrefLabel        string  `json:"pref_label"`
	PrefLabelLang    string  `json:"pref_label_lang"`
	MatchedLabel     string  `json:"matched_label"`
	MatchedLabelRole string  `json:"matched_label_role"`
	MatchedLang      string  `json:"matched_lang"`
	Status           string  `json:"status"`
	Definition       string  `json:"definition,omitempty"`
	ScopeNote        string  `json:"scope_note,omitempty"`
	LexicalScore     float64 `json:"lexical_score"`
	SemanticScore    float64 `json:"semantic_score"`
	Score            float64 `json:"score"`
	MatchType        string  `json:"match_type"` // "exact", "redirect", "hybrid", "lexical", "semantic"
	RedirectedFrom   string  `json:"redirected_from,omitempty"`
}

// TopicRevision records an audit log entry for topic curation changes.
type TopicRevision struct {
	ID        int64          `json:"id"`
	TenantID  string         `json:"tenant_id"`
	TermID    string         `json:"term_id"`
	Action    string         `json:"action"`
	Actor     string         `json:"actor"`
	Reason    string         `json:"reason,omitempty"`
	Detail    map[string]any `json:"detail,omitempty"`
	CreatedAt time.Time      `json:"created_at"`
}

// Topic is the canonical ontology topic view returned to callers and UI.
type Topic struct {
	ID                int64             `json:"id"`
	TermID            string            `json:"term_id"`
	Version           int               `json:"version"`
	TenantID          string            `json:"tenant_id"`
	Status            string            `json:"status"`
	Source            string            `json:"source"`
	DisplayLabel      string            `json:"display_label"`
	DisplayLang       string            `json:"display_lang"`
	Definition        string            `json:"definition,omitempty"`
	ScopeNote         string            `json:"scope_note,omitempty"`
	DefinitionsByLang map[string]string `json:"definitions_by_lang,omitempty"`
	ScopeNotesByLang  map[string]string `json:"scope_notes_by_lang,omitempty"`
	BroaderTermID     string            `json:"broader_term_id,omitempty"`
	RedirectTargetID  string            `json:"redirect_target_id,omitempty"`
	Labels            []TopicLabel      `json:"labels"`
	CandidateMatches  []TopicCandidate  `json:"candidate_matches,omitempty"`
	UsageCount        int64             `json:"usage_count"`
	CreateTime        time.Time         `json:"create_time"`
	CreateBy          string            `json:"create_by,omitempty"`
	ModifyTime        time.Time         `json:"modify_time"`
	ModifyBy          string            `json:"modify_by,omitempty"`
	ReviewedBy        string            `json:"reviewed_by,omitempty"`
	ReviewedAt        *time.Time        `json:"reviewed_at,omitempty"`
	Revisions         []TopicRevision   `json:"revisions,omitempty"`
}

// ResolveRequest asks for Step 1 exact lookup + Step 2 hybrid candidate search.
type ResolveRequest struct {
	TenantID string `json:"tenant_id"`
	Query    string `json:"query"`
	Lang     string `json:"lang"`
	TopK     int    `json:"top_k"`
}

// ResolveResult is the interactive resolution response.
type ResolveResult struct {
	Query         string           `json:"query"`
	NormalizedKey string           `json:"normalized_key"`
	Resolution    string           `json:"resolution"` // "exact_unique", "exact_homonyms", "candidates", "no_match"
	ExactMatches  []TopicCandidate `json:"exact_matches,omitempty"`
	Candidates    []TopicCandidate `json:"candidates,omitempty"`
}

// PickCandidateRequest binds to an existing candidate, optionally adding the
// user's entered phrase as an opt-in altLabel alias.
type PickCandidateRequest struct {
	TenantID    string `json:"tenant_id"`
	TermID      string `json:"term_id"`
	EnteredText string `json:"entered_text"`
	Lang        string `json:"lang"`
	AddAlias    bool   `json:"add_alias"`
	Actor       string `json:"actor"`
}

// PickCandidateResult returns the resolved canonical topic and whether an alias was added.
type PickCandidateResult struct {
	Topic      Topic `json:"topic"`
	AliasAdded bool  `json:"alias_added"`
}

// CreateTopicRequest creates a new topic (default proposed; approved if DirectApprove).
type CreateTopicRequest struct {
	TenantID          string            `json:"tenant_id"`
	Label             string            `json:"label"`
	Lang              string            `json:"lang"`
	AdditionalLabels  []LabelInput      `json:"additional_labels,omitempty"`
	Definition        string            `json:"definition,omitempty"`
	ScopeNote         string            `json:"scope_note,omitempty"`
	DefinitionsByLang map[string]string `json:"definitions_by_lang,omitempty"`
	ScopeNotesByLang  map[string]string `json:"scope_notes_by_lang,omitempty"`
	Source            string            `json:"source,omitempty"`
	Actor             string            `json:"actor,omitempty"`
	DirectApprove     bool              `json:"direct_approve,omitempty"`
	CandidateMatches  []TopicCandidate  `json:"candidate_matches,omitempty"`
}

// CreateTopicResult returns the created or deduplicated existing topic.
type CreateTopicResult struct {
	Topic   Topic `json:"topic"`
	Created bool  `json:"created"`
}

// BatchResolveRequest resolves an LLM-extracted topic in non-interactive mode.
type BatchResolveRequest struct {
	TenantID    string `json:"tenant_id"`
	SurfaceText string `json:"surface_text"`
	Lang        string `json:"lang"`
	AltText     string `json:"alt_text,omitempty"`
	AltLang     string `json:"alt_lang,omitempty"`
	Definition  string `json:"definition,omitempty"`
	Actor       string `json:"actor,omitempty"`
}

// BatchResolveResult describes how a batch-extracted topic was resolved.
type BatchResolveResult struct {
	Candidates           []TopicCandidate `json:"candidates,omitempty"`
	CanonicalTopicID     string           `json:"canonical_topic_id"`
	Status               string           `json:"status"`
	MatchMethod          string           `json:"match_method"`
	IsSemanticAutoLink   bool             `json:"is_semantic_auto_link"`
	MatchScore           float64          `json:"match_score"`
	ExtractedSurfaceText string           `json:"extracted_surface_text"`
	CreatedProposed      bool             `json:"created_proposed"`
}

// UpdateTopicRequest edits labels, translations, definition, and scope note.
type UpdateTopicRequest struct {
	TenantID          string            `json:"tenant_id"`
	TermID            string            `json:"term_id"`
	Labels            []LabelInput      `json:"labels,omitempty"`
	Definition        *string           `json:"definition,omitempty"`
	ScopeNote         *string           `json:"scope_note,omitempty"`
	DefinitionsByLang map[string]string `json:"definitions_by_lang,omitempty"`
	ScopeNotesByLang  map[string]string `json:"scope_notes_by_lang,omitempty"`
	Actor             string            `json:"actor"`
	Reason            string            `json:"reason,omitempty"`
}

// ApproveTopicRequest transitions proposed -> approved with optional edits.
type ApproveTopicRequest struct {
	TenantID          string            `json:"tenant_id"`
	TermID            string            `json:"term_id"`
	Labels            []LabelInput      `json:"labels,omitempty"`
	Definition        *string           `json:"definition,omitempty"`
	ScopeNote         *string           `json:"scope_note,omitempty"`
	DefinitionsByLang map[string]string `json:"definitions_by_lang,omitempty"`
	ScopeNotesByLang  map[string]string `json:"scope_notes_by_lang,omitempty"`
	Actor             string            `json:"actor"`
	Reason            string            `json:"reason,omitempty"`
}

// MergeTopicRequest consolidates SourceTermID into TargetTermID.
type MergeTopicRequest struct {
	TenantID     string `json:"tenant_id"`
	SourceTermID string `json:"source_term_id"`
	TargetTermID string `json:"target_term_id"`
	Actor        string `json:"actor"`
	Reason       string `json:"reason,omitempty"`
}

// RejectTopicRequest marks a topic rejected or deprecated.
type RejectTopicRequest struct {
	TenantID          string `json:"tenant_id"`
	TermID            string `json:"term_id"`
	TargetStatus      string `json:"target_status"` // "rejected" (default) or "deprecated"
	RemapToTermID     string `json:"remap_to_term_id,omitempty"`
	UnlinkAssignments bool   `json:"unlink_assignments,omitempty"`
	Actor             string `json:"actor"`
	Reason            string `json:"reason,omitempty"`
}

// ListTopicsFilter filters and sorts the topics list / review queue.
type ListTopicsFilter struct {
	TenantID      string
	Status        string // "", "active" (proposed+approved), "proposed", "approved", "merged", "rejected", "deprecated"
	Source        string // "", "manual", "llm", "import"
	Search        string
	HasCandidates *bool
	SortBy        string // "usage", "candidates", "created_at", "updated_at"
	PreferredLang string
	Limit         int
	Offset        int
}

// SemanticAutoLinkItem represents a kb.topics assignment flagged as semantically auto-linked.
type SemanticAutoLinkItem struct {
	ResolutionState      string           `json:"resolution_state,omitempty"`
	Lines                []string         `json:"lines,omitempty"`
	Lang                 string           `json:"topic_lang,omitempty"`
	Candidates           []TopicCandidate `json:"candidates,omitempty"`
	ID                   int64            `json:"id"`
	InputRecordID        int64            `json:"input_record_id"`
	TopicID              string           `json:"topic_id"`
	TenantID             string           `json:"tenant_id"`
	CanonicalTopicID     string           `json:"canonical_topic_id"`
	CanonicalLabel       string           `json:"canonical_label"`
	CanonicalStatus      string           `json:"canonical_status"`
	ExtractedSurfaceText string           `json:"extracted_surface_text"`
	MatchMethod          string           `json:"match_method"`
	MatchScore           float64          `json:"match_score"`
	TopicDesc            string           `json:"topic_desc"`
	ReviewedBy           string           `json:"reviewed_by,omitempty"`
	ReviewedAt           *time.Time       `json:"reviewed_at,omitempty"`
	UpdatedAt            time.Time        `json:"updated_at"`
}

// OverrideSemanticLinkRequest confirms or remaps a semantically auto-linked assignment.
type OverrideSemanticLinkRequest struct {
	TenantID         string `json:"tenant_id"`
	AssignmentID     int64  `json:"assignment_id"`
	Action           string `json:"action"` // "confirm", "remap", "unlink"
	NewCanonicalID   string `json:"new_canonical_topic_id,omitempty"`
	AddAliasOnTarget bool   `json:"add_alias_on_target,omitempty"`
	Lang             string `json:"lang,omitempty"`
	Actor            string `json:"actor"`
}

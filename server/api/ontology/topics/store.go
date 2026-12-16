package topics

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/loggerutil"
)

var (
	ErrTopicNotFound       = errors.New("canonical topic not found")
	ErrInvalidInput        = errors.New("invalid topic input")
	ErrIllegalTransition   = errors.New("illegal topic status transition")
	ErrDuplicatePrefLabel  = errors.New("at most one active prefLabel per language is allowed")
	ErrSameMergeTarget     = errors.New("cannot merge a topic into itself")
	ErrTenantMismatch      = errors.New("topic does not belong to active tenant")
	ErrMergeTargetInactive = errors.New("merge target must be an active (approved or proposed) topic")
)

// EmbedFunc computes a multilingual embedding vector for text.
// Returning ok=false degrades gracefully to lexical/fuzzy matching.
type EmbedFunc func(ctx context.Context, text string) ([]float64, bool)

// IDGenFunc allocates an immutable canonical term_id for a new topic.
type IDGenFunc func(ctx context.Context, tenantID string) (string, error)

// Store manages per-tenant Canonical Topics backed by kb.ontology_terms,
// kb.ontology_term_labels, kb.ontology_term_redirects, and kb.topics.
type Store struct {
	RefreshRecord             func(context.Context, *sql.Tx, string, int64) (int, error)
	DB                        *sql.DB
	Embed                     EmbedFunc
	RequireEmbedding          bool
	IDGen                     IDGenFunc
	TermKind                  string
	ModuleID                  string
	SemanticAutoLinkThreshold float64
	DefaultTenantLang         string
	NormalizeOpts             NormalizeOptions
	Logger                    ApiTypes.JimoLogger
}

// NewStore creates a Store for Canonical Topics with sensible defaults.
func NewStore(db *sql.DB, embed EmbedFunc) *Store {
	threshold := DefaultAutoLinkThreshold
	if raw := strings.TrimSpace(os.Getenv("ONTOLOGY_TOPIC_SEMANTIC_AUTO_LINK_THRESHOLD")); raw != "" {
		if v, err := strconv.ParseFloat(raw, 64); err == nil && v > 0 && v <= 1 {
			threshold = v
		}
	}
	return &Store{
		DB:                        db,
		Embed:                     embed,
		IDGen:                     NextTopicTermID,
		TermKind:                  TermKindTopic,
		ModuleID:                  DefaultModuleID,
		SemanticAutoLinkThreshold: threshold,
		DefaultTenantLang:         DefaultLang,
		NormalizeOpts:             DefaultNormalizeOptions(),
		Logger:                    loggerutil.CreateDefaultLogger("20261211-402"),
	}
}

// NewKeywordStore creates a Store for per-tenant Canonical Keywords (20261211-02-rqmt)
// sharing the same ontology engine as Canonical Topics.
func NewKeywordStore(db *sql.DB, embed EmbedFunc) *Store {
	threshold := DefaultAutoLinkThreshold
	if raw := strings.TrimSpace(os.Getenv("ONTOLOGY_KEYWORD_SEMANTIC_AUTO_LINK_THRESHOLD")); raw != "" {
		if v, err := strconv.ParseFloat(raw, 64); err == nil && v > 0 && v <= 1 {
			threshold = v
		}
	} else if raw := strings.TrimSpace(os.Getenv("ONTOLOGY_TOPIC_SEMANTIC_AUTO_LINK_THRESHOLD")); raw != "" {
		if v, err := strconv.ParseFloat(raw, 64); err == nil && v > 0 && v <= 1 {
			threshold = v
		}
	}
	return &Store{
		DB:                        db,
		Embed:                     embed,
		IDGen:                     NextKeywordTermID,
		TermKind:                  TermKindKeyword,
		ModuleID:                  KeywordModuleID,
		SemanticAutoLinkThreshold: threshold,
		DefaultTenantLang:         DefaultLang,
		NormalizeOpts:             DefaultNormalizeOptions(),
		Logger:                    loggerutil.CreateDefaultLogger("20261211-403"),
	}
}

func (s *Store) termKind() string {
	if strings.TrimSpace(s.TermKind) != "" {
		return strings.TrimSpace(s.TermKind)
	}
	return TermKindTopic
}

func (s *Store) moduleID() string {
	if strings.TrimSpace(s.ModuleID) != "" {
		return strings.TrimSpace(s.ModuleID)
	}
	if s.termKind() == TermKindKeyword {
		return KeywordModuleID
	}
	return DefaultModuleID
}

func (s *Store) isKeyword() bool {
	return s.termKind() == TermKindKeyword
}

func (s *Store) logger() ApiTypes.JimoLogger {
	if s.Logger != nil {
		return s.Logger
	}
	return topicLogger
}

func (s *Store) defaultLang() string {
	if strings.TrimSpace(s.DefaultTenantLang) != "" {
		return NormalizeLang(s.DefaultTenantLang)
	}
	return DefaultLang
}

func (s *Store) threshold() float64 {
	if s.SemanticAutoLinkThreshold > 0 && s.SemanticAutoLinkThreshold <= 1 {
		return s.SemanticAutoLinkThreshold
	}
	return DefaultAutoLinkThreshold
}

func (s *Store) normalize(raw string) string {
	opt := s.NormalizeOpts
	if !opt.FoldPunctuation && !opt.FoldHyphens && !opt.FoldDiacritics {
		opt = DefaultNormalizeOptions()
	}
	return NormalizeLabel(raw, opt)
}

func (s *Store) nextID(ctx context.Context, tenantID string) (string, error) {
	if s.IDGen != nil {
		return s.IDGen(ctx, tenantID)
	}
	if s.isKeyword() {
		return NextKeywordTermID(ctx, tenantID)
	}
	return NextTopicTermID(ctx, tenantID)
}

func normalizeTenant(tenantID string) string {
	t := strings.TrimSpace(tenantID)
	if t == "" {
		return DefaultTenant
	}
	return t
}

func formatVectorLiteral(vec []float64) any {
	if len(vec) == 0 {
		return nil
	}
	var b strings.Builder
	b.Grow(len(vec) * 10)
	b.WriteByte('[')
	for i, v := range vec {
		if i > 0 {
			b.WriteByte(',')
		}
		if math.IsNaN(v) || math.IsInf(v, 0) {
			b.WriteByte('0')
		} else {
			b.WriteString(strconv.FormatFloat(v, 'f', 6, 64))
		}
	}
	b.WriteByte(']')
	return b.String()
}

func (s *Store) embedText(ctx context.Context, text string) []float64 {
	if s.Embed == nil || strings.TrimSpace(text) == "" {
		return nil
	}
	vec, ok := s.Embed(ctx, text)
	if !ok || len(vec) == 0 {
		return nil
	}
	return vec
}

// followRedirect follows active redirects in kb.ontology_term_redirects within
// the tenant up to 10 hops, returning the final canonical term_id.
func (s *Store) followRedirect(ctx context.Context, q queryer, tenantID, termID string) (string, error) {
	current := strings.TrimSpace(termID)
	for hop := 0; hop < 10; hop++ {
		var next string
		err := q.QueryRowContext(ctx, `
			SELECT target_term_id
			FROM kb.ontology_term_redirects
			WHERE tenant_id = $1 AND source_term_id = $2 AND active = TRUE
			LIMIT 1`, tenantID, current).Scan(&next)
		if errors.Is(err, sql.ErrNoRows) {
			return current, nil
		}
		if err != nil {
			return "", err
		}
		if next == "" || next == current {
			return current, nil
		}
		current = next
	}
	return current, nil
}

type queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// ExactMatch implements Step 1 of the Topic Resolution Workflow (§5.1):
// searches active labels (prefLabel, altLabel, hiddenLabel) within the tenant
// across approved, proposed, and merged topics (following redirects).
func (s *Store) ExactMatch(ctx context.Context, tenantID, rawText, preferredLang string) ([]TopicCandidate, error) {
	if s.DB == nil {
		return nil, fmt.Errorf("db is nil (MID-20261211-188)")
	}
	tenant := normalizeTenant(tenantID)
	normKey := s.normalize(rawText)
	if normKey == "" {
		return nil, nil
	}
	prefLang := NormalizeLang(preferredLang)

	rows, err := s.DB.QueryContext(ctx, `
		SELECT l.term_id, l.label, l.label_role, l.lang, t.status,
		       COALESCE(t.definition, ''), COALESCE(t.scope, '')
		FROM kb.ontology_term_labels l
		JOIN kb.ontology_terms_current t
		  ON t.term_id = l.term_id
		 AND t.tenant_id = l.tenant_id
		WHERE l.tenant_id = $1
		  AND l.normalized_key = $2
		  AND t.term_kind = $3
		  AND t.status IN ('approved', 'proposed', 'merged')
		  AND l.status IN ('approved', 'proposed', 'merged', 'included_in_release', 'auto-promoted')
		ORDER BY CASE t.status WHEN 'approved' THEN 0 WHEN 'proposed' THEN 1 ELSE 2 END,
		         CASE l.label_role WHEN 'prefLabel' THEN 0 WHEN 'altLabel' THEN 1 ELSE 2 END,
		         l.id ASC`,
		tenant, normKey, s.termKind())
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type rawHit struct {
		termID     string
		label      string
		role       string
		lang       string
		status     string
		definition string
		scopeNote  string
	}
	var hits []rawHit
	for rows.Next() {
		var h rawHit
		if err := rows.Scan(&h.termID, &h.label, &h.role, &h.lang, &h.status, &h.definition, &h.scopeNote); err != nil {
			return nil, err
		}
		hits = append(hits, h)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(hits) == 0 {
		return nil, nil
	}

	seen := make(map[string]bool)
	var results []TopicCandidate
	for _, h := range hits {
		canonicalID := h.termID
		redirectedFrom := ""
		matchType := "exact"
		status := h.status
		def := h.definition
		scopeNote := h.scopeNote

		if h.status == StatusMerged {
			targetID, err := s.followRedirect(ctx, s.DB, tenant, h.termID)
			if err != nil {
				return nil, err
			}
			if targetID == h.termID {
				continue
			}
			// Load target status/definition
			err = s.DB.QueryRowContext(ctx, `
				SELECT status, COALESCE(definition, ''), COALESCE(scope, '')
				FROM kb.ontology_terms_current
				WHERE tenant_id = $1 AND term_id = $2 AND term_kind = $3`,
				tenant, targetID, s.termKind()).Scan(&status, &def, &scopeNote)
			if err != nil {
				return nil, err
			}
			if status != StatusApproved && status != StatusProposed {
				continue
			}
			canonicalID = targetID
			redirectedFrom = h.termID
			matchType = "redirect"
		}

		if seen[canonicalID] {
			continue
		}
		seen[canonicalID] = true

		labels, err := s.loadLabelsForTerm(ctx, s.DB, tenant, canonicalID)
		if err != nil {
			return nil, err
		}
		disp, _ := SelectDisplayLabel(labels, prefLang, s.defaultLang())
		matchedLabel := h.label
		if h.role == LabelRoleHidden {
			matchedLabel = disp.Label
		}
		results = append(results, TopicCandidate{
			TermID:           canonicalID,
			PrefLabel:        disp.Label,
			PrefLabelLang:    disp.Lang,
			MatchedLabel:     matchedLabel,
			MatchedLabelRole: h.role,
			MatchedLang:      h.lang,
			Status:           status,
			Definition:       def,
			ScopeNote:        scopeNote,
			LexicalScore:     1.0,
			SemanticScore:    1.0,
			Score:            1.0,
			MatchType:        matchType,
			RedirectedFrom:   redirectedFrom,
		})
	}

	// Prefer approved over proposed deterministically.
	sort.SliceStable(results, func(i, j int) bool {
		if results[i].Status != results[j].Status {
			return results[i].Status == StatusApproved
		}
		return results[i].TermID < results[j].TermID
	})
	return results, nil
}

// SearchCandidates implements Step 2 (§5.2): hybrid lexical/fuzzy + multilingual
// embedding top-K candidate search with approved tie-breaker over proposed.
func (s *Store) SearchCandidates(ctx context.Context, tenantID, rawText, preferredLang string, topK int) ([]TopicCandidate, error) {
	if s.DB == nil {
		return nil, fmt.Errorf("db is nil (MID-20261211-319)")
	}
	tenant := normalizeTenant(tenantID)
	normKey := s.normalize(rawText)
	if normKey == "" {
		return nil, nil
	}
	if topK <= 0 {
		topK = DefaultTopK
	}
	if topK > 50 {
		topK = 50
	}
	prefLang := NormalizeLang(preferredLang)
	queryTokens := tokenize(normKey)

	type aggCand struct {
		termID           string
		status           string
		definition       string
		scopeNote        string
		matchedLabel     string
		matchedLabelRole string
		matchedLang      string
		lexicalScore     float64
		semanticScore    float64
	}
	byTerm := make(map[string]*aggCand)

	// 1. Lexical / fuzzy search (pg_trgm + prefix + ILIKE fallback) across prefLabel & altLabel.
	lexRows, err := s.DB.QueryContext(ctx, `
		SELECT l.term_id, l.label, l.normalized_key, l.label_role, l.lang,
		       t.status, COALESCE(t.definition, ''), COALESCE(t.scope, ''),
		       similarity(l.normalized_key, $2) AS trgm_sim
		FROM kb.ontology_term_labels l
		JOIN kb.ontology_terms_current t
		  ON t.term_id = l.term_id
		 AND t.tenant_id = l.tenant_id
		WHERE l.tenant_id = $1
		  AND t.term_kind = $6
		  AND t.status IN ('approved', 'proposed')
		  AND l.label_role IN ('prefLabel', 'altLabel')
		  AND l.status IN ('approved', 'proposed', 'included_in_release', 'auto-promoted')
		  AND (
		      l.normalized_key % $2
		      OR l.normalized_key LIKE $3
		      OR l.normalized_key LIKE $4
		  )
		ORDER BY trgm_sim DESC
		LIMIT $5`,
		tenant, normKey, normKey+"%", "%"+normKey+"%", topK*4, s.termKind())
	if err != nil {
		return nil, err
	}
	defer lexRows.Close()

	for lexRows.Next() {
		var (
			termID, label, labelNorm, role, lang, status, def, scopeNote string
			trgmSim                                                      float64
		)
		if err := lexRows.Scan(&termID, &label, &labelNorm, &role, &lang, &status, &def, &scopeNote, &trgmSim); err != nil {
			return nil, err
		}
		lexScore := computeLexicalScore(normKey, queryTokens, labelNorm, trgmSim)
		c, ok := byTerm[termID]
		if !ok {
			byTerm[termID] = &aggCand{
				termID:           termID,
				status:           status,
				definition:       def,
				scopeNote:        scopeNote,
				matchedLabel:     label,
				matchedLabelRole: role,
				matchedLang:      lang,
				lexicalScore:     lexScore,
			}
		} else if lexScore > c.lexicalScore {
			c.lexicalScore = lexScore
			c.matchedLabel = label
			c.matchedLabelRole = role
			c.matchedLang = lang
		}
	}
	if err := lexRows.Err(); err != nil {
		return nil, err
	}

	// 2. Multilingual semantic search via pgvector cosine similarity if embedder available.
	vec := s.embedText(ctx, rawText)
	if s.RequireEmbedding && len(vec) != 1024 {
		return nil, fmt.Errorf("Topic comparison unavailable (MID-20261212-62)")
	}
	if len(vec) > 0 {
		vecLit := formatVectorLiteral(vec)
		semRows, err := s.DB.QueryContext(ctx, `
			SELECT l.term_id, l.label, l.label_role, l.lang,
			       t.status, COALESCE(t.definition, ''), COALESCE(t.scope, ''),
			       1.0 - (l.embedding <=> $2::vector) AS cos_sim
			FROM kb.ontology_term_labels l
			JOIN kb.ontology_terms_current t
			  ON t.term_id = l.term_id
			 AND t.tenant_id = l.tenant_id
			WHERE l.tenant_id = $1
			  AND t.term_kind = $4
			  AND t.status IN ('approved', 'proposed')
			  AND l.label_role IN ('prefLabel', 'altLabel')
			  AND l.status IN ('approved', 'proposed', 'included_in_release', 'auto-promoted')
			  AND l.embedding IS NOT NULL
			ORDER BY l.embedding <=> $2::vector ASC
			LIMIT $3`,
			tenant, vecLit, topK*3, s.termKind())
		if err == nil {
			defer semRows.Close()
			for semRows.Next() {
				var (
					termID, label, role, lang, status, def, scopeNote string
					cosSim                                            float64
				)
				if err := semRows.Scan(&termID, &label, &role, &lang, &status, &def, &scopeNote, &cosSim); err != nil {
					return nil, err
				}
				if cosSim < semanticMinCosine() {
					continue
				}
				c, ok := byTerm[termID]
				if !ok {
					byTerm[termID] = &aggCand{
						termID:           termID,
						status:           status,
						definition:       def,
						scopeNote:        scopeNote,
						matchedLabel:     label,
						matchedLabelRole: role,
						matchedLang:      lang,
						semanticScore:    cosSim,
					}
				} else if cosSim > c.semanticScore {
					c.semanticScore = cosSim
					if c.lexicalScore < 0.2 {
						c.matchedLabel = label
						c.matchedLabelRole = role
						c.matchedLang = lang
					}
				}
			}
			if err := semRows.Err(); err != nil {
				return nil, err
			}
		} else {
			return nil, err
		}
	}

	if len(byTerm) == 0 {
		return nil, nil
	}

	candidates := make([]TopicCandidate, 0, len(byTerm))
	for _, c := range byTerm {
		labels, err := s.loadLabelsForTerm(ctx, s.DB, tenant, c.termID)
		if err != nil {
			return nil, err
		}
		disp, _ := SelectDisplayLabel(labels, prefLang, s.defaultLang())

		var combined float64
		matchType := "lexical"
		switch {
		case c.lexicalScore > 0 && c.semanticScore > 0:
			combined = math.Max(c.semanticScore, 0.55*c.semanticScore+0.45*c.lexicalScore)
			matchType = "hybrid"
		case c.semanticScore > 0:
			combined = c.semanticScore
			matchType = "semantic"
		default:
			combined = c.lexicalScore
			matchType = "lexical"
		}

		candidates = append(candidates, TopicCandidate{
			TermID:           c.termID,
			PrefLabel:        disp.Label,
			PrefLabelLang:    disp.Lang,
			MatchedLabel:     c.matchedLabel,
			MatchedLabelRole: c.matchedLabelRole,
			MatchedLang:      c.matchedLang,
			Status:           c.status,
			Definition:       c.definition,
			ScopeNote:        c.scopeNote,
			LexicalScore:     roundScore(c.lexicalScore),
			SemanticScore:    roundScore(c.semanticScore),
			Score:            roundScore(combined),
			MatchType:        matchType,
		})
	}

	// Sort by combined score; tie-break comparable scores (within 0.03) in favor of approved.
	sort.SliceStable(candidates, func(i, j int) bool {
		diff := candidates[i].Score - candidates[j].Score
		if math.Abs(diff) <= 0.03 && candidates[i].Status != candidates[j].Status {
			return candidates[i].Status == StatusApproved
		}
		if diff != 0 {
			return diff > 0
		}
		return candidates[i].TermID < candidates[j].TermID
	})

	if len(candidates) > topK {
		candidates = candidates[:topK]
	}
	return candidates, nil
}

// defaultSemanticMinCosine is the lowest cosine similarity at which a label
// counts as a semantic candidate. bge-m3 scores unrelated phrases around
// 0.4-0.5, so the old 0.35 cutoff (tuned for OpenAI embeddings) admitted
// unrelated topics. Override with TOPIC_SEMANTIC_MIN_COSINE.
const defaultSemanticMinCosine = 0.55

func semanticMinCosine() float64 {
	if raw := strings.TrimSpace(os.Getenv("TOPIC_SEMANTIC_MIN_COSINE")); raw != "" {
		if v, err := strconv.ParseFloat(raw, 64); err == nil && v > 0 && v < 1 {
			return v
		}
	}
	return defaultSemanticMinCosine
}

func computeLexicalScore(queryNorm string, queryTokens []string, labelNorm string, trgmSim float64) float64 {
	if queryNorm == labelNorm {
		return 1.0
	}
	score := trgmSim
	if strings.HasPrefix(labelNorm, queryNorm) {
		score = math.Max(score, 0.85)
	} else if strings.Contains(labelNorm, queryNorm) || strings.Contains(queryNorm, labelNorm) {
		score = math.Max(score, 0.72)
	}
	if len(queryTokens) > 0 {
		labelTokens := tokenize(labelNorm)
		overlap := tokenJaccard(queryTokens, labelTokens)
		if overlap > score {
			score = 0.6*overlap + 0.4*score
		}
	}
	if score > 0.99 {
		score = 0.99
	}
	return score
}

func tokenize(s string) []string {
	return strings.Fields(s)
}

func tokenJaccard(a, b []string) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	setA := make(map[string]struct{}, len(a))
	for _, t := range a {
		setA[t] = struct{}{}
	}
	setB := make(map[string]struct{}, len(b))
	for _, t := range b {
		setB[t] = struct{}{}
	}
	inter := 0
	for t := range setA {
		if _, ok := setB[t]; ok {
			inter++
		}
	}
	union := len(setA) + len(setB) - inter
	if union == 0 {
		return 0
	}
	return float64(inter) / float64(union)
}

func roundScore(v float64) float64 {
	return math.Round(v*10000) / 10000
}

// ResolveInteractive runs Step 1 (Exact Match) and Step 2 (Top-K Hybrid Search).
func (s *Store) ResolveInteractive(ctx context.Context, req ResolveRequest) (ResolveResult, error) {
	query := strings.TrimSpace(req.Query)
	normKey := s.normalize(query)
	res := ResolveResult{
		Query:         query,
		NormalizedKey: normKey,
		Resolution:    "no_match",
	}
	if normKey == "" {
		return res, nil
	}

	exact, err := s.ExactMatch(ctx, req.TenantID, query, req.Lang)
	if err != nil {
		return res, err
	}
	if len(exact) == 1 {
		res.Resolution = "exact_unique"
		res.ExactMatches = exact
		return res, nil
	}
	if len(exact) > 1 {
		res.Resolution = "exact_homonyms"
		res.ExactMatches = exact
		return res, nil
	}

	cands, err := s.SearchCandidates(ctx, req.TenantID, query, req.Lang, req.TopK)
	if err != nil {
		return res, err
	}
	if len(cands) > 0 {
		res.Resolution = "candidates"
		res.Candidates = cands
	}
	return res, nil
}

// PickCandidate binds to an existing candidate topic and optionally adds the
// user's entered phrase as an opt-in altLabel alias (§5.3 & §9).
func (s *Store) PickCandidate(ctx context.Context, req PickCandidateRequest) (PickCandidateResult, error) {
	if s.DB == nil {
		return PickCandidateResult{}, fmt.Errorf("db is nil (MID-20261211-598)")
	}
	tenant := normalizeTenant(req.TenantID)
	termID := strings.TrimSpace(req.TermID)
	if termID == "" {
		return PickCandidateResult{}, fmt.Errorf("%w: term_id is required (MID-20261211-603)", ErrInvalidInput)
	}
	lang := NormalizeLang(req.Lang)

	resolvedID, err := s.followRedirect(ctx, s.DB, tenant, termID)
	if err != nil {
		return PickCandidateResult{}, err
	}

	topic, err := s.GetTopic(ctx, tenant, resolvedID, lang)
	if err != nil {
		return PickCandidateResult{}, err
	}
	if topic.Status != StatusApproved && topic.Status != StatusProposed {
		return PickCandidateResult{}, fmt.Errorf("%w: topic %s is %s (MID-20261211-617)", ErrIllegalTransition, resolvedID, topic.Status)
	}

	aliasAdded := false
	entered := strings.TrimSpace(req.EnteredText)
	enteredNorm := s.normalize(entered)
	if req.AddAlias && entered != "" && enteredNorm != "" {
		exists := false
		for _, l := range topic.Labels {
			if l.NormalizedKey == enteredNorm && strings.EqualFold(NormalizeLang(l.Lang), lang) {
				exists = true
				break
			}
		}
		if !exists {
			vec := s.embedText(ctx, entered)
			_, err := s.DB.ExecContext(ctx, `
				INSERT INTO kb.ontology_term_labels
					(term_id, version, label, lang, label_role, status, tenant_id, normalized_key, embedding, create_by, modify_by)
				VALUES ($1, 1, $2, $3, 'altLabel', $4, $5, $6, $7::vector, $8, $8)
				ON CONFLICT (term_id, version, lang, label_role, label) DO NOTHING`,
				resolvedID, entered, lang, topic.Status, tenant, enteredNorm, formatVectorLiteral(vec), req.Actor)
			if err != nil {
				return PickCandidateResult{}, err
			}
			aliasAdded = true
			_ = s.recordRevision(ctx, s.DB, tenant, resolvedID, "add_alias", req.Actor, "opt-in alias added on candidate pick", map[string]any{
				"label": entered, "lang": lang, "label_role": LabelRoleAlt,
			})
			topic, err = s.GetTopic(ctx, tenant, resolvedID, lang)
			if err != nil {
				return PickCandidateResult{}, err
			}
		}
	}

	return PickCandidateResult{Topic: topic, AliasAdded: aliasAdded}, nil
}

// CreateTopic creates a new Canonical Topic (default status 'proposed', or
// 'approved' when DirectApprove is true) with atomic per-tenant deduplication
// via advisory transaction lock so concurrent jobs converge on one topic (§8).
func (s *Store) CreateTopic(ctx context.Context, req CreateTopicRequest) (CreateTopicResult, error) {
	if s.DB == nil {
		return CreateTopicResult{}, fmt.Errorf("db is nil (MID-20261211-664)")
	}
	tenant := normalizeTenant(req.TenantID)
	label := strings.TrimSpace(req.Label)
	normKey := s.normalize(label)
	if label == "" || normKey == "" {
		return CreateTopicResult{}, fmt.Errorf("%w: label is required (MID-20261211-670)", ErrInvalidInput)
	}
	lang := NormalizeLang(req.Lang)
	source := strings.TrimSpace(req.Source)
	if source == "" {
		source = SourceManual
	}
	targetStatus := StatusProposed
	if req.DirectApprove {
		targetStatus = StatusApproved
	}

	// Pre-compute embedding outside transaction to keep lock duration minimal.
	primaryVec := s.embedText(ctx, label)
	if s.RequireEmbedding && len(primaryVec) != 1024 {
		return CreateTopicResult{}, fmt.Errorf("Subject embedding unavailable (MID-20261212-69)")
	}
	addVecs := make([][]float64, len(req.AdditionalLabels))
	for i, al := range req.AdditionalLabels {
		if strings.TrimSpace(al.Label) != "" {
			addVecs[i] = s.embedText(ctx, al.Label)
			if s.RequireEmbedding && len(addVecs[i]) != 1024 {
				return CreateTopicResult{}, fmt.Errorf("Translation embedding unavailable (MID-20261212-76)")
			}
		}
	}

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return CreateTopicResult{}, err
	}
	defer tx.Rollback()

	// Atomic per-tenant concurrency guard on (tenant_id, term_kind, normalized_key).
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, tenant+":"+s.termKind()+":"+normKey); err != nil {
		return CreateTopicResult{}, err
	}

	// Re-check inside lock for existing active or merged term with same normalized key.
	var existingTermID, existingStatus string
	err = tx.QueryRowContext(ctx, `
		SELECT l.term_id, t.status
		FROM kb.ontology_term_labels l
		JOIN kb.ontology_terms_current t
		  ON t.term_id = l.term_id
		 AND t.tenant_id = l.tenant_id
		WHERE l.tenant_id = $1
		  AND l.normalized_key = $2
		  AND t.term_kind = $3
		  AND t.status IN ('approved', 'proposed', 'merged')
		  AND l.status IN ('approved', 'proposed', 'merged', 'included_in_release', 'auto-promoted')
		ORDER BY CASE t.status WHEN 'approved' THEN 0 WHEN 'proposed' THEN 1 ELSE 2 END, l.id ASC
		LIMIT 1`, tenant, normKey, s.termKind()).Scan(&existingTermID, &existingStatus)
	if err == nil && existingTermID != "" {
		if existingStatus == StatusMerged {
			if targetID, ferr := s.followRedirect(ctx, tx, tenant, existingTermID); ferr == nil && targetID != "" {
				existingTermID = targetID
			}
		}
		if err := tx.Commit(); err != nil {
			return CreateTopicResult{}, err
		}
		existing, err := s.GetTopic(ctx, tenant, existingTermID, lang)
		if err != nil {
			return CreateTopicResult{}, err
		}
		return CreateTopicResult{Topic: existing, Created: false}, nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return CreateTopicResult{}, err
	}

	termID, err := s.nextID(ctx, tenant)
	if err != nil {
		return CreateTopicResult{}, err
	}

	props := make(map[string]any)
	if hints := filterDuplicateHints(req.CandidateMatches); len(hints) > 0 {
		props["candidate_matches"] = hints
	}
	if len(req.DefinitionsByLang) > 0 {
		props["definitions_by_lang"] = req.DefinitionsByLang
	}
	if len(req.ScopeNotesByLang) > 0 {
		props["scope_notes_by_lang"] = req.ScopeNotesByLang
	}
	propsJSON, _ := json.Marshal(props)

	var reviewedBy any = nil
	var reviewedAt any = nil
	if targetStatus == StatusApproved {
		reviewedBy = req.Actor
		reviewedAt = time.Now().UTC()
	}

	_, err = tx.ExecContext(ctx, `
		INSERT INTO kb.ontology_terms
			(term_id, version, term_kind, module_id, status, definition, scope,
			 properties, create_by, modify_by, tenant_id, source, reviewed_by, reviewed_at)
		VALUES ($1, 1, $2, $3, $4, $5, $6, $7::jsonb, $8, $8, $9, $10, $11, $12)`,
		termID, s.termKind(), s.moduleID(), targetStatus, nullableText(req.Definition), nullableText(req.ScopeNote),
		string(propsJSON), nullableText(req.Actor), tenant, source, reviewedBy, reviewedAt)
	if err != nil {
		return CreateTopicResult{}, err
	}

	// Insert primary prefLabel.
	_, err = tx.ExecContext(ctx, `
		INSERT INTO kb.ontology_term_labels
			(term_id, version, label, lang, label_role, status, tenant_id, normalized_key, embedding, create_by, modify_by)
		VALUES ($1, 1, $2, $3, 'prefLabel', $4, $5, $6, $7::vector, $8, $8)`,
		termID, label, lang, targetStatus, tenant, normKey, formatVectorLiteral(primaryVec), nullableText(req.Actor))
	if err != nil {
		return CreateTopicResult{}, err
	}

	// Insert optional additional labels (translations, aliases, hidden labels).
	prefByLang := map[string]bool{strings.ToLower(lang): true}
	for i, al := range req.AdditionalLabels {
		alText := strings.TrimSpace(al.Label)
		alNorm := s.normalize(alText)
		if alText == "" || alNorm == "" {
			continue
		}
		alLang := NormalizeLang(al.Lang)
		role := al.LabelRole
		if role == "" {
			role = LabelRoleAlt
		}
		if role == LabelRolePref {
			if prefByLang[strings.ToLower(alLang)] {
				role = LabelRoleAlt
			} else {
				prefByLang[strings.ToLower(alLang)] = true
			}
		}
		_, err = tx.ExecContext(ctx, `
			INSERT INTO kb.ontology_term_labels
				(term_id, version, label, lang, label_role, status, tenant_id, normalized_key, embedding, create_by, modify_by)
			VALUES ($1, 1, $2, $3, $4, $5, $6, $7, $8::vector, $9, $9)
			ON CONFLICT (term_id, version, lang, label_role, label) DO NOTHING`,
			termID, alText, alLang, role, targetStatus, tenant, alNorm, formatVectorLiteral(addVecs[i]), nullableText(req.Actor))
		if err != nil {
			return CreateTopicResult{}, err
		}
	}

	_ = s.recordRevision(ctx, tx, tenant, termID, "create", req.Actor, "", map[string]any{
		"status": targetStatus,
		"source": source,
		"label":  label,
		"lang":   lang,
	})

	if err := tx.Commit(); err != nil {
		return CreateTopicResult{}, err
	}

	created, err := s.GetTopic(ctx, tenant, termID, lang)
	if err != nil {
		return CreateTopicResult{}, err
	}
	return CreateTopicResult{Topic: created, Created: true}, nil
}

// ResolveBatch implements Non-Interactive / Batch Mode (§5.3):
//  1. Exact match -> bind directly (following redirects)
//  2. High-confidence semantic match (>= threshold) -> auto-link with explicit
//     is_semantic_auto_link = true flag, similarity score, and original surface text
//  3. Otherwise -> atomically create/reuse a proposed topic with top-K candidate hints.
func (s *Store) ResolveBatch(ctx context.Context, req BatchResolveRequest) (BatchResolveResult, error) {
	surface := strings.TrimSpace(req.SurfaceText)
	if surface == "" {
		return BatchResolveResult{}, fmt.Errorf("%w: surface_text is required (MID-20261211-817)", ErrInvalidInput)
	}
	tenant := normalizeTenant(req.TenantID)
	lang := NormalizeLang(req.Lang)

	// Step 1: exact match (surface text, then optional alt text e.g. English translation)
	exact, err := s.ExactMatch(ctx, tenant, surface, lang)
	if err != nil {
		return BatchResolveResult{}, err
	}
	if len(exact) == 0 && strings.TrimSpace(req.AltText) != "" {
		exact, err = s.ExactMatch(ctx, tenant, req.AltText, req.AltLang)
		if err != nil {
			return BatchResolveResult{}, err
		}
	}
	if len(exact) > 1 && !s.isKeyword() {
		return BatchResolveResult{MatchMethod: "ambiguous", ExtractedSurfaceText: surface, Candidates: exact}, nil
	}
	if len(exact) > 0 {
		best := exact[0]
		return BatchResolveResult{
			CanonicalTopicID:     best.TermID,
			Status:               best.Status,
			MatchMethod:          MatchMethodExact,
			IsSemanticAutoLink:   false,
			MatchScore:           1.0,
			ExtractedSurfaceText: surface,
		}, nil
	}

	// Step 2: hybrid candidate search
	cands, err := s.SearchCandidates(ctx, tenant, surface, lang, DefaultTopK)
	if err != nil {
		return BatchResolveResult{}, err
	}
	if len(cands) > 0 && cands[0].SemanticScore >= s.threshold() {
		best := cands[0]
		return BatchResolveResult{
			CanonicalTopicID:     best.TermID,
			Status:               best.Status,
			MatchMethod:          MatchMethodSemanticAutoLinked,
			IsSemanticAutoLink:   true,
			MatchScore:           best.SemanticScore,
			ExtractedSurfaceText: surface,
		}, nil
	}

	// Step 3: create proposed topic atomically with candidate hints
	var extra []LabelInput
	if alt := strings.TrimSpace(req.AltText); alt != "" && s.normalize(alt) != s.normalize(surface) {
		altLang := NormalizeLang(req.AltLang)
		role := LabelRolePref
		if strings.EqualFold(altLang, lang) {
			role = LabelRoleAlt
		}
		extra = append(extra, LabelInput{Label: alt, Lang: altLang, LabelRole: role})
	}

	created, err := s.CreateTopic(ctx, CreateTopicRequest{
		TenantID:         tenant,
		Label:            surface,
		Lang:             lang,
		AdditionalLabels: extra,
		Definition:       strings.TrimSpace(req.Definition),
		Source:           SourceLLM,
		Actor:            req.Actor,
		CandidateMatches: cands,
	})
	if err != nil {
		return BatchResolveResult{}, err
	}
	method := MatchMethodProposedNew
	if !created.Created {
		method = MatchMethodExact
	}
	return BatchResolveResult{
		CanonicalTopicID:     created.Topic.TermID,
		Status:               created.Topic.Status,
		MatchMethod:          method,
		IsSemanticAutoLink:   false,
		MatchScore:           1.0,
		ExtractedSurfaceText: surface,
		CreatedProposed:      created.Created,
	}, nil
}

// GetTopic loads a single canonical topic with labels, usage count, redirect
// target (if merged), and revision history.
func (s *Store) GetTopic(ctx context.Context, tenantID, termID, preferredLang string) (Topic, error) {
	if s.DB == nil {
		return Topic{}, fmt.Errorf("db is nil (MID-20261211-907)")
	}
	tenant := normalizeTenant(tenantID)
	termID = strings.TrimSpace(termID)

	var (
		t          Topic
		def, scope sql.NullString
		propsBytes []byte
		broader    sql.NullString
		createBy   sql.NullString
		modifyBy   sql.NullString
		reviewedBy sql.NullString
		reviewedAt sql.NullTime
	)
	err := s.DB.QueryRowContext(ctx, `
		SELECT id, term_id, version, tenant_id, status, COALESCE(source, ''),
		       definition, scope, properties, broader_term_id,
		       create_time, create_by, modify_time, modify_by, reviewed_by, reviewed_at
		FROM kb.ontology_terms_current
		WHERE tenant_id = $1 AND term_id = $2 AND term_kind = $3`,
		tenant, termID, s.termKind()).Scan(
		&t.ID, &t.TermID, &t.Version, &t.TenantID, &t.Status, &t.Source,
		&def, &scope, &propsBytes, &broader,
		&t.CreateTime, &createBy, &t.ModifyTime, &modifyBy, &reviewedBy, &reviewedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Topic{}, ErrTopicNotFound
	}
	if err != nil {
		return Topic{}, err
	}
	t.Definition = def.String
	t.ScopeNote = scope.String
	t.BroaderTermID = broader.String
	t.CreateBy = createBy.String
	t.ModifyBy = modifyBy.String
	t.ReviewedBy = reviewedBy.String
	if reviewedAt.Valid {
		ts := reviewedAt.Time
		t.ReviewedAt = &ts
	}
	parseTopicProperties(propsBytes, &t)

	labels, err := s.loadLabelsForTerm(ctx, s.DB, tenant, termID)
	if err != nil {
		return Topic{}, err
	}
	t.Labels = labels
	if disp, ok := SelectDisplayLabel(labels, preferredLang, s.defaultLang()); ok {
		t.DisplayLabel = disp.Label
		t.DisplayLang = disp.Lang
	}
	if t.CandidateMatches, err = s.currentDuplicateHints(ctx, tenant, t.TermID, t.CandidateMatches, preferredLang); err != nil {
		return Topic{}, err
	}

	if s.isKeyword() {
		_ = s.DB.QueryRowContext(ctx, `
			SELECT COUNT(*) FROM kb.keyword_occurrences WHERE tenant_id = $1 AND canonical_keyword_id = $2`,
			tenant, termID).Scan(&t.UsageCount)
	} else {
		// Uses = documents tagged with the topic + Agent Docs that list it.
		_ = s.DB.QueryRowContext(ctx, `
			SELECT (SELECT COUNT(*) FROM kb.topics WHERE tenant_id = $1 AND canonical_topic_id = $2)
			     + (SELECT COUNT(*) FROM kb.topic_artifact_links
			        WHERE tenant_id = $1 AND canonical_topic_id = $2 AND artifact_type = $3 AND status = 'active')`,
			tenant, termID, ArtifactTypeAgentDoc).Scan(&t.UsageCount)
	}

	if t.Status == StatusMerged {
		if target, ferr := s.followRedirect(ctx, s.DB, tenant, termID); ferr == nil && target != termID {
			t.RedirectTargetID = target
		}
	}

	revs, err := s.loadRevisions(ctx, tenant, termID)
	if err == nil {
		t.Revisions = revs
	}
	return t, nil
}

// ListTopics returns tenant-scoped topics for the Review Queue or general browse.
func (s *Store) ListTopics(ctx context.Context, filter ListTopicsFilter) ([]Topic, int, error) {
	if s.DB == nil {
		return nil, 0, fmt.Errorf("db is nil (MID-20261211-977)")
	}
	tenant := normalizeTenant(filter.TenantID)
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 1000 {
		limit = 1000
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}

	where := []string{"t.tenant_id = $1", "t.term_kind = $2"}
	args := []any{tenant, s.termKind()}
	argIdx := 3

	switch strings.TrimSpace(filter.Status) {
	case "", "active":
		if filter.Status == "active" {
			where = append(where, "t.status IN ('proposed', 'approved')")
		}
	default:
		where = append(where, fmt.Sprintf("t.status = $%d", argIdx))
		args = append(args, strings.TrimSpace(filter.Status))
		argIdx++
	}

	if src := strings.TrimSpace(filter.Source); src != "" {
		where = append(where, fmt.Sprintf("t.source = $%d", argIdx))
		args = append(args, src)
		argIdx++
	}

	if filter.HasCandidates != nil {
		if *filter.HasCandidates {
			where = append(where, duplicateHintCountSQL+" > 0")
		} else {
			where = append(where, duplicateHintCountSQL+" = 0")
		}
	}

	if q := strings.TrimSpace(filter.Search); q != "" {
		normQ := s.normalize(q)
		where = append(where, fmt.Sprintf(`EXISTS (
			SELECT 1 FROM kb.ontology_term_labels l
			WHERE l.tenant_id = t.tenant_id AND l.term_id = t.term_id
			  AND (l.normalized_key LIKE $%d OR l.label ILIKE $%d)
		)`, argIdx, argIdx+1))
		args = append(args, "%"+normQ+"%", "%"+q+"%")
		argIdx += 2
	}

	whereSQL := strings.Join(where, " AND ")

	var total int
	if err := s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM kb.ontology_terms_current t WHERE "+whereSQL, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	orderSQL := "usage_count DESC, t.create_time DESC"
	switch filter.SortBy {
	case "candidates":
		orderSQL = duplicateHintCountSQL + " DESC, usage_count DESC, t.create_time DESC"
	case "created_at":
		orderSQL = "t.create_time DESC"
	case "updated_at":
		orderSQL = "t.modify_time DESC"
	case "usage", "":
		orderSQL = "usage_count DESC, " + duplicateHintCountSQL + " DESC, t.create_time DESC"
	}

	usageJoinSQL := `
		LEFT JOIN (
			SELECT ref_term_id, COUNT(*) AS cnt
			FROM (
				SELECT canonical_topic_id AS ref_term_id
				FROM kb.topics
				WHERE tenant_id = $1 AND canonical_topic_id IS NOT NULL
				UNION ALL
				SELECT canonical_topic_id
				FROM kb.topic_artifact_links
				WHERE tenant_id = $1 AND artifact_type = 'agent_doc' AND status = 'active'
			) uses
			GROUP BY ref_term_id
		) u ON u.ref_term_id = t.term_id`
	if s.isKeyword() {
		usageJoinSQL = `
		LEFT JOIN (
			SELECT canonical_keyword_id AS ref_term_id, COUNT(*) AS cnt
			FROM kb.keyword_occurrences
			WHERE tenant_id = $1 AND canonical_keyword_id IS NOT NULL
			GROUP BY canonical_keyword_id
		) u ON u.ref_term_id = t.term_id`
	}

	querySQL := fmt.Sprintf(`
		SELECT t.id, t.term_id, t.version, t.tenant_id, t.status, COALESCE(t.source, ''),
		       t.definition, t.scope, t.properties, t.broader_term_id,
		       t.create_time, t.create_by, t.modify_time, t.modify_by, t.reviewed_by, t.reviewed_at,
		       COALESCE(u.cnt, 0) AS usage_count
		FROM kb.ontology_terms_current t
		%s
		WHERE %s
		ORDER BY %s
		LIMIT $%d OFFSET $%d`, usageJoinSQL, whereSQL, orderSQL, argIdx, argIdx+1)
	args = append(args, limit, offset)

	rows, err := s.DB.QueryContext(ctx, querySQL, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var list []Topic
	for rows.Next() {
		var (
			t          Topic
			def, scope sql.NullString
			propsBytes []byte
			broader    sql.NullString
			createBy   sql.NullString
			modifyBy   sql.NullString
			reviewedBy sql.NullString
			reviewedAt sql.NullTime
		)
		if err := rows.Scan(
			&t.ID, &t.TermID, &t.Version, &t.TenantID, &t.Status, &t.Source,
			&def, &scope, &propsBytes, &broader,
			&t.CreateTime, &createBy, &t.ModifyTime, &modifyBy, &reviewedBy, &reviewedAt,
			&t.UsageCount,
		); err != nil {
			return nil, 0, err
		}
		t.Definition = def.String
		t.ScopeNote = scope.String
		t.BroaderTermID = broader.String
		t.CreateBy = createBy.String
		t.ModifyBy = modifyBy.String
		t.ReviewedBy = reviewedBy.String
		if reviewedAt.Valid {
			ts := reviewedAt.Time
			t.ReviewedAt = &ts
		}
		parseTopicProperties(propsBytes, &t)
		list = append(list, t)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}

	for i := range list {
		labels, err := s.loadLabelsForTerm(ctx, s.DB, tenant, list[i].TermID)
		if err != nil {
			return nil, 0, err
		}
		list[i].Labels = labels
		if disp, ok := SelectDisplayLabel(labels, filter.PreferredLang, s.defaultLang()); ok {
			list[i].DisplayLabel = disp.Label
			list[i].DisplayLang = disp.Lang
		}
		if list[i].CandidateMatches, err = s.currentDuplicateHints(ctx, tenant, list[i].TermID, list[i].CandidateMatches, filter.PreferredLang); err != nil {
			return nil, 0, err
		}
		if list[i].Status == StatusMerged {
			if target, ferr := s.followRedirect(ctx, s.DB, tenant, list[i].TermID); ferr == nil && target != list[i].TermID {
				list[i].RedirectTargetID = target
			}
		}
	}

	return list, total, nil
}

// UpdateTopic edits labels, translations, definition, and scope notes on an
// existing topic, creating a new revision row in kb.ontology_terms.
func (s *Store) UpdateTopic(ctx context.Context, req UpdateTopicRequest) (Topic, error) {
	if s.DB == nil {
		return Topic{}, fmt.Errorf("db is nil (MID-20261211-1126)")
	}
	tenant := normalizeTenant(req.TenantID)
	cur, err := s.GetTopic(ctx, tenant, req.TermID, s.defaultLang())
	if err != nil {
		return Topic{}, err
	}
	if cur.Status == StatusMerged {
		return Topic{}, fmt.Errorf("%w: cannot edit a merged topic (MID-20261211-1134)", ErrIllegalTransition)
	}

	return s.applyTopicUpdate(ctx, cur, cur.Status, req.Labels, req.Definition, req.ScopeNote, req.DefinitionsByLang, req.ScopeNotesByLang, req.Actor, req.Reason, "update", false)
}

// ApproveTopic transitions a proposed topic to approved, optionally applying
// label/definition normalization edits in the same transaction (§6).
func (s *Store) ApproveTopic(ctx context.Context, req ApproveTopicRequest) (Topic, error) {
	if s.DB == nil {
		return Topic{}, fmt.Errorf("db is nil (MID-20261211-1145)")
	}
	tenant := normalizeTenant(req.TenantID)
	cur, err := s.GetTopic(ctx, tenant, req.TermID, s.defaultLang())
	if err != nil {
		return Topic{}, err
	}
	if cur.Status != StatusProposed && cur.Status != StatusApproved {
		return Topic{}, fmt.Errorf("%w: cannot approve topic in status %q (MID-20261211-1153)", ErrIllegalTransition, cur.Status)
	}

	action := "approve"
	if len(req.Labels) > 0 || req.Definition != nil || req.ScopeNote != nil {
		action = "normalize_and_approve"
	}
	return s.applyTopicUpdate(ctx, cur, StatusApproved, req.Labels, req.Definition, req.ScopeNote, req.DefinitionsByLang, req.ScopeNotesByLang, req.Actor, req.Reason, action, true)
}

func (s *Store) applyTopicUpdate(
	ctx context.Context,
	cur Topic,
	newStatus string,
	newLabels []LabelInput,
	definition *string,
	scopeNote *string,
	defsByLang map[string]string,
	scopesByLang map[string]string,
	actor string,
	reason string,
	action string,
	markReviewed bool,
) (Topic, error) {
	// Validate at most one prefLabel per language if labels are supplied.
	var labelVecs [][]float64
	if len(newLabels) > 0 {
		prefSeen := make(map[string]bool)
		labelVecs = make([][]float64, len(newLabels))
		for i, l := range newLabels {
			txt := strings.TrimSpace(l.Label)
			if txt == "" {
				continue
			}
			lang := NormalizeLang(l.Lang)
			role := l.LabelRole
			if role == "" {
				role = LabelRoleAlt
			}
			if role == LabelRolePref {
				k := strings.ToLower(lang)
				if prefSeen[k] {
					return Topic{}, fmt.Errorf("%w: duplicate prefLabel for language %s (MID-20261211-1193)", ErrDuplicatePrefLabel, lang)
				}
				prefSeen[k] = true
			}
			labelVecs[i] = s.embedText(ctx, txt)
		}
	}

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return Topic{}, err
	}
	defer tx.Rollback()

	defVal := cur.Definition
	if definition != nil {
		defVal = strings.TrimSpace(*definition)
	}
	scopeVal := cur.ScopeNote
	if scopeNote != nil {
		scopeVal = strings.TrimSpace(*scopeNote)
	}

	props := make(map[string]any)
	if len(cur.CandidateMatches) > 0 && newStatus == StatusProposed {
		props["candidate_matches"] = cur.CandidateMatches
	}
	if len(defsByLang) > 0 {
		props["definitions_by_lang"] = defsByLang
	} else if len(cur.DefinitionsByLang) > 0 {
		props["definitions_by_lang"] = cur.DefinitionsByLang
	}
	if len(scopesByLang) > 0 {
		props["scope_notes_by_lang"] = scopesByLang
	} else if len(cur.ScopeNotesByLang) > 0 {
		props["scope_notes_by_lang"] = cur.ScopeNotesByLang
	}
	propsJSON, _ := json.Marshal(props)

	var reviewedBy any = nullableText(cur.ReviewedBy)
	var reviewedAt any = cur.ReviewedAt
	if markReviewed {
		reviewedBy = nullableText(actor)
		now := time.Now().UTC()
		reviewedAt = now
	}

	newVer := cur.Version + 1
	_, err = tx.ExecContext(ctx, `
		INSERT INTO kb.ontology_terms
			(term_id, version, term_kind, module_id, status, definition, scope,
			 properties, create_by, modify_by, tenant_id, broader_term_id, source, reviewed_by, reviewed_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8::jsonb, $9, $10, $11, $12, $13, $14, $15)`,
		cur.TermID, newVer, s.termKind(), s.moduleID(), newStatus, nullableText(defVal), nullableText(scopeVal),
		string(propsJSON), nullableText(cur.CreateBy), nullableText(actor), cur.TenantID,
		nullableText(cur.BroaderTermID), cur.Source, reviewedBy, reviewedAt)
	if err != nil {
		return Topic{}, err
	}

	if len(newLabels) > 0 {
		// Retire previous active labels for this topic and insert the updated set.
		if _, err := tx.ExecContext(ctx, `
			DELETE FROM kb.ontology_term_labels
			WHERE tenant_id = $1 AND term_id = $2`, cur.TenantID, cur.TermID); err != nil {
			return Topic{}, err
		}
		for i, l := range newLabels {
			txt := strings.TrimSpace(l.Label)
			normKey := s.normalize(txt)
			if txt == "" || normKey == "" {
				continue
			}
			lang := NormalizeLang(l.Lang)
			role := l.LabelRole
			if role == "" {
				role = LabelRoleAlt
			}
			_, err := tx.ExecContext(ctx, `
				INSERT INTO kb.ontology_term_labels
					(term_id, version, label, lang, label_role, status, tenant_id, normalized_key, embedding, create_by, modify_by)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9::vector, $10, $10)
				ON CONFLICT (term_id, version, lang, label_role, label) DO NOTHING`,
				cur.TermID, newVer, txt, lang, role, newStatus, cur.TenantID, normKey, formatVectorLiteral(labelVecs[i]), nullableText(actor))
			if err != nil {
				return Topic{}, err
			}
		}
	} else if newStatus != cur.Status {
		if _, err := tx.ExecContext(ctx, `
			UPDATE kb.ontology_term_labels
			SET status = $3, modify_time = NOW(), modify_by = $4
			WHERE tenant_id = $1 AND term_id = $2`,
			cur.TenantID, cur.TermID, newStatus, nullableText(actor)); err != nil {
			return Topic{}, err
		}
	}

	_ = s.recordRevision(ctx, tx, cur.TenantID, cur.TermID, action, actor, reason, map[string]any{
		"from_status": cur.Status,
		"to_status":   newStatus,
		"version":     newVer,
	})

	if err := tx.Commit(); err != nil {
		return Topic{}, err
	}
	return s.GetTopic(ctx, cur.TenantID, cur.TermID, s.defaultLang())
}

// MergeTopic consolidates SourceTermID into TargetTermID within the same tenant (§6):
// (a) transfers non-conflicting labels/aliases/translations to the target
// (b) records a permanent redirect in kb.ontology_term_redirects
// (c) re-points all existing kb.topics assignments to the target
// (d) marks the source topic merged and records revision history on both.
func (s *Store) MergeTopic(ctx context.Context, req MergeTopicRequest) (Topic, error) {
	if s.DB == nil {
		return Topic{}, fmt.Errorf("db is nil (MID-20261211-1305)")
	}
	tenant := normalizeTenant(req.TenantID)
	srcID := strings.TrimSpace(req.SourceTermID)
	dstID := strings.TrimSpace(req.TargetTermID)
	if srcID == "" || dstID == "" {
		return Topic{}, fmt.Errorf("%w: source_term_id and target_term_id are required (MID-20261211-1311)", ErrInvalidInput)
	}
	if srcID == dstID {
		return Topic{}, ErrSameMergeTarget
	}

	src, err := s.GetTopic(ctx, tenant, srcID, s.defaultLang())
	if err != nil {
		return Topic{}, err
	}
	if src.Status != StatusProposed && src.Status != StatusApproved {
		return Topic{}, fmt.Errorf("%w: cannot merge topic in status %q (MID-20261211-1322)", ErrIllegalTransition, src.Status)
	}

	// Follow any redirect on target first so we always merge into a live canonical target.
	resolvedDst, err := s.followRedirect(ctx, s.DB, tenant, dstID)
	if err != nil {
		return Topic{}, err
	}
	if resolvedDst == srcID {
		return Topic{}, ErrSameMergeTarget
	}
	dst, err := s.GetTopic(ctx, tenant, resolvedDst, s.defaultLang())
	if err != nil {
		return Topic{}, err
	}
	if dst.Status != StatusApproved && dst.Status != StatusProposed {
		return Topic{}, ErrMergeTargetInactive
	}

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return Topic{}, err
	}
	defer tx.Rollback()

	// (a) Transfer non-conflicting labels/aliases/translations to target.
	dstPrefLangs := make(map[string]bool)
	dstExistingKeys := make(map[string]bool)
	for _, l := range dst.Labels {
		if l.LabelRole == LabelRolePref {
			dstPrefLangs[strings.ToLower(NormalizeLang(l.Lang))] = true
		}
		dstExistingKeys[strings.ToLower(NormalizeLang(l.Lang))+"|"+l.NormalizedKey] = true
	}

	transferred := 0
	for _, l := range src.Labels {
		key := strings.ToLower(NormalizeLang(l.Lang)) + "|" + l.NormalizedKey
		if dstExistingKeys[key] {
			continue
		}
		role := l.LabelRole
		if role == LabelRolePref && dstPrefLangs[strings.ToLower(NormalizeLang(l.Lang))] {
			role = LabelRoleAlt
		} else if role == LabelRolePref {
			dstPrefLangs[strings.ToLower(NormalizeLang(l.Lang))] = true
		}
		_, err := tx.ExecContext(ctx, `
			INSERT INTO kb.ontology_term_labels
				(term_id, version, label, lang, label_role, status, tenant_id, normalized_key, embedding, create_by, modify_by)
			SELECT $1, $2, label, lang, $3, $4, tenant_id, normalized_key, embedding, $5, $5
			FROM kb.ontology_term_labels
			WHERE id = $6
			ON CONFLICT (term_id, version, lang, label_role, label) DO NOTHING`,
			dst.TermID, dst.Version, role, dst.Status, nullableText(req.Actor), l.ID)
		if err != nil {
			return Topic{}, err
		}
		dstExistingKeys[key] = true
		transferred++
	}

	// (b) Record permanent redirect in kb.ontology_term_redirects.
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		reason = "merged duplicate topic"
	}
	evidenceJSON, _ := json.Marshal(map[string]any{
		"tenant_id":          tenant,
		"transferred_labels": transferred,
	})
	_, err = tx.ExecContext(ctx, `
		INSERT INTO kb.ontology_term_redirects
			(source_term_id, target_term_id, active, reason, evidence, create_by, tenant_id)
		VALUES ($1, $2, TRUE, $3, $4::jsonb, $5, $6)`,
		src.TermID, dst.TermID, reason, string(evidenceJSON), nullableText(req.Actor), tenant)
	if err != nil {
		return Topic{}, err
	}

	records, err := s.affectedTopicRecords(ctx, tx, tenant, src.TermID)
	if err != nil {
		return Topic{}, err
	}
	// (c) Re-point all existing assignments from source -> target.
	var res sql.Result
	if s.isKeyword() {
		res, err = tx.ExecContext(ctx, `
			UPDATE kb.keyword_occurrences
			SET canonical_keyword_id = $3, updated_at = NOW()
			WHERE tenant_id = $1 AND canonical_keyword_id = $2`,
			tenant, src.TermID, dst.TermID)
	} else {
		res, err = tx.ExecContext(ctx, `
			UPDATE kb.topics
			SET canonical_topic_id = $3, updated_at = NOW()
			WHERE tenant_id = $1 AND canonical_topic_id = $2`,
			tenant, src.TermID, dst.TermID)
	}
	if err != nil {
		return Topic{}, err
	}
	repointed, _ := res.RowsAffected()

	if !s.isKeyword() {
		if err := s.propagateLinksOnMergeTx(ctx, tx, tenant, src.TermID, dst.TermID); err != nil {
			return Topic{}, err
		}
		if err := s.propagateRelationsOnMergeTx(ctx, tx, tenant, src.TermID, dst.TermID); err != nil {
			return Topic{}, err
		}
	}

	for _, id := range records {
		if _, err = s.RefreshRecord(ctx, tx, tenant, id); err != nil {
			return Topic{}, err
		}
	}
	// (d) Mark source term and its labels as merged.
	now := time.Now().UTC()
	_, err = tx.ExecContext(ctx, `
		INSERT INTO kb.ontology_terms
			(term_id, version, term_kind, module_id, status, definition, scope,
			 properties, create_by, modify_by, tenant_id, broader_term_id, source, reviewed_by, reviewed_at)
		VALUES ($1, $2, $3, $4, 'merged', $5, $6, '{}'::jsonb, $7, $8, $9, $10, $11, $8, $12)`,
		src.TermID, src.Version+1, s.termKind(), s.moduleID(), nullableText(src.Definition), nullableText(src.ScopeNote),
		nullableText(src.CreateBy), nullableText(req.Actor), tenant, nullableText(src.BroaderTermID), src.Source, now)
	if err != nil {
		return Topic{}, err
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE kb.ontology_term_labels
		SET status = 'merged', modify_time = NOW(), modify_by = $3
		WHERE tenant_id = $1 AND term_id = $2`,
		tenant, src.TermID, nullableText(req.Actor)); err != nil {
		return Topic{}, err
	}

	_ = s.recordRevision(ctx, tx, tenant, src.TermID, "merge_out", req.Actor, reason, map[string]any{
		"target_term_id":        dst.TermID,
		"transferred_labels":    transferred,
		"repointed_assignments": repointed,
	})
	_ = s.recordRevision(ctx, tx, tenant, dst.TermID, "merge_in", req.Actor, reason, map[string]any{
		"source_term_id":        src.TermID,
		"transferred_labels":    transferred,
		"repointed_assignments": repointed,
	})

	if err := tx.Commit(); err != nil {
		return Topic{}, err
	}
	return s.GetTopic(ctx, tenant, dst.TermID, s.defaultLang())
}

// RejectTopic marks a topic rejected or deprecated and optionally remaps or
// unlinks existing kb.topics assignments (§6).
func (s *Store) RejectTopic(ctx context.Context, req RejectTopicRequest) (Topic, error) {
	if s.DB == nil {
		return Topic{}, fmt.Errorf("db is nil (MID-20261211-1455)")
	}
	tenant := normalizeTenant(req.TenantID)
	cur, err := s.GetTopic(ctx, tenant, req.TermID, s.defaultLang())
	if err != nil {
		return Topic{}, err
	}
	targetStatus := strings.TrimSpace(req.TargetStatus)
	if targetStatus == "" {
		if cur.Status == StatusApproved {
			targetStatus = StatusDeprecated
		} else {
			targetStatus = StatusRejected
		}
	}
	if targetStatus != StatusRejected && targetStatus != StatusDeprecated {
		return Topic{}, fmt.Errorf("%w: target_status must be rejected or deprecated (MID-20261211-1471)", ErrInvalidInput)
	}
	if cur.Status == StatusMerged {
		return Topic{}, fmt.Errorf("%w: cannot reject a merged topic (MID-20261211-1474)", ErrIllegalTransition)
	}

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return Topic{}, err
	}
	defer tx.Rollback()

	now := time.Now().UTC()
	_, err = tx.ExecContext(ctx, `
		INSERT INTO kb.ontology_terms
			(term_id, version, term_kind, module_id, status, definition, scope,
			 properties, create_by, modify_by, tenant_id, broader_term_id, source, reviewed_by, reviewed_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, '{}'::jsonb, $8, $9, $10, $11, $12, $9, $13)`,
		cur.TermID, cur.Version+1, s.termKind(), s.moduleID(), targetStatus, nullableText(cur.Definition), nullableText(cur.ScopeNote),
		nullableText(cur.CreateBy), nullableText(req.Actor), tenant, nullableText(cur.BroaderTermID), cur.Source, now)
	if err != nil {
		return Topic{}, err
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE kb.ontology_term_labels
		SET status = $3, modify_time = NOW(), modify_by = $4
		WHERE tenant_id = $1 AND term_id = $2`,
		tenant, cur.TermID, targetStatus, nullableText(req.Actor)); err != nil {
		return Topic{}, err
	}

	records, err := s.affectedTopicRecords(ctx, tx, tenant, cur.TermID)
	if err != nil {
		return Topic{}, err
	}
	var affected int64
	if remap := strings.TrimSpace(req.RemapToTermID); remap != "" {
		if !s.isKeyword() {
			var active bool
			if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM kb.ontology_terms_current WHERE tenant_id=$1 AND term_id=$2 AND term_kind='topic' AND status IN ('approved','proposed'))`, tenant, remap).Scan(&active); err != nil {
				return Topic{}, err
			}
			if !active {
				return Topic{}, ErrInvalidInput
			}
		}
		var res sql.Result
		if s.isKeyword() {
			res, err = tx.ExecContext(ctx, `
				UPDATE kb.keyword_occurrences
				SET canonical_keyword_id = $3, updated_at = NOW()
				WHERE tenant_id = $1 AND canonical_keyword_id = $2`,
				tenant, cur.TermID, remap)
		} else {
			res, err = tx.ExecContext(ctx, `
				UPDATE kb.topics
 SET canonical_topic_id = $3,updated_at=NOW(), reviewed_at=NOW(),reviewed_by=$4,
 match_method='manual',is_semantic_auto_link=false,match_score=NULL
 WHERE tenant_id=$1 AND canonical_topic_id=$2`,
				tenant, cur.TermID, remap, nullableText(req.Actor))
		}
		if err != nil {
			return Topic{}, err
		}
		affected, _ = res.RowsAffected()
	} else if req.UnlinkAssignments {
		var res sql.Result
		if s.isKeyword() {
			res, err = tx.ExecContext(ctx, `
				UPDATE kb.keyword_occurrences
				SET canonical_keyword_id = NULL, is_semantic_auto_link = FALSE, updated_at = NOW()
				WHERE tenant_id = $1 AND canonical_keyword_id = $2`,
				tenant, cur.TermID)
		} else {
			res, err = tx.ExecContext(ctx, `
				UPDATE kb.topics
 SET canonical_topic_id=NULL,is_semantic_auto_link=false,updated_at=NOW(),reviewed_at=NOW(),
 reviewed_by=$3,match_method='manual',match_score=NULL
 WHERE tenant_id=$1 AND canonical_topic_id=$2`,
				tenant, cur.TermID, nullableText(req.Actor))
		}
		if err != nil {
			return Topic{}, err
		}
		affected, _ = res.RowsAffected()
	}

	if !s.isKeyword() {
		if err := s.handleLinksOnRejectTx(ctx, tx, tenant, cur.TermID, strings.TrimSpace(req.RemapToTermID), req.UnlinkAssignments); err != nil {
			return Topic{}, err
		}
		if targetStatus == StatusRejected {
			if err := s.handleRelationsOnRejectTx(ctx, tx, tenant, cur.TermID); err != nil {
				return Topic{}, err
			}
		}
	}

	if affected > 0 {
		for _, id := range records {
			if _, err = s.RefreshRecord(ctx, tx, tenant, id); err != nil {
				return Topic{}, err
			}
		}
	}
	_ = s.recordRevision(ctx, tx, tenant, cur.TermID, targetStatus, req.Actor, req.Reason, map[string]any{
		"from_status":          cur.Status,
		"to_status":            targetStatus,
		"remap_to_term_id":     strings.TrimSpace(req.RemapToTermID),
		"unlink_assignments":   req.UnlinkAssignments,
		"affected_assignments": affected,
	})

	if err := tx.Commit(); err != nil {
		return Topic{}, err
	}
	return s.GetTopic(ctx, tenant, cur.TermID, s.defaultLang())
}

func (s *Store) affectedTopicRecords(ctx context.Context, tx *sql.Tx, tenant, term string) ([]int64, error) {
	if s.isKeyword() || s.RefreshRecord == nil {
		return nil, nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT input_record_id FROM kb.topics WHERE tenant_id=$1 AND canonical_topic_id=$2 ORDER BY input_record_id`, tenant, term)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// ListSemanticAutoLinks lists kb.topics assignments flagged as semantically
// auto-linked for curator review/audit (§6).
func (s *Store) ListSemanticAutoLinks(ctx context.Context, tenantID, preferredLang string, limit, offset int) ([]SemanticAutoLinkItem, int, error) {
	return s.ListTopicReviews(ctx, tenantID, preferredLang, limit, offset, "semantic")
}

func (s *Store) ListTopicReviews(ctx context.Context, tenantID, preferredLang string, limit, offset int, filter string) ([]SemanticAutoLinkItem, int, error) {
	if s.DB == nil {
		return nil, 0, fmt.Errorf("db is nil (MID-20261211-1545)")
	}
	tenant := normalizeTenant(tenantID)
	if limit <= 0 {
		limit = 50
	}
	if limit > 1000 {
		limit = 1000
	}
	if offset < 0 {
		offset = 0
	}

	var total int
	var rows *sql.Rows
	var err error
	if s.isKeyword() {
		if err := s.DB.QueryRowContext(ctx, `
			SELECT COUNT(*) FROM kb.keyword_occurrences
			WHERE tenant_id = $1 AND is_semantic_auto_link = TRUE`, tenant).Scan(&total); err != nil {
			return nil, 0, err
		}
		rows, err = s.DB.QueryContext(ctx, `
			SELECT ko.occurrence_id, 0::bigint AS input_record_id,
			       COALESCE(NULLIF(ko.artifact_type, '') || ':' || ko.artifact_id, ko.occurrence_id::text),
			       ko.tenant_id,
			       COALESCE(ko.canonical_keyword_id, ''),
			       COALESCE(ot.status, ''),
			       COALESCE(ko.raw_name, ''),
			       COALESCE(ko.match_method, ''),
			       COALESCE(ko.match_score, 0),
			       COALESCE(ko.field_path, ''),
			       COALESCE(ko.reviewed_by, ''),
			       ko.reviewed_at,
			       ko.updated_at,'[]','','[]',''
			FROM kb.keyword_occurrences ko
			LEFT JOIN kb.ontology_terms_current ot
			  ON ot.term_id = ko.canonical_keyword_id
			 AND ot.tenant_id = ko.tenant_id
			WHERE ko.tenant_id = $1
			  AND ko.is_semantic_auto_link = TRUE
			ORDER BY ko.reviewed_at NULLS FIRST, ko.updated_at DESC
			LIMIT $2 OFFSET $3`, tenant, limit, offset)
	} else {
		predicate := "tp.is_semantic_auto_link"
		switch filter {
		case "ambiguous":
			predicate = "tp.resolution_state IN ('ambiguous','needs_review')"
		case "needs_label":
			predicate = "tp.resolution_state='needs_label'"
		}
		if err := s.DB.QueryRowContext(ctx, `SELECT count(*) FROM kb.topics tp WHERE tp.tenant_id=$1 AND `+predicate, tenant).Scan(&total); err != nil {
			return nil, 0, err
		}
		rows, err = s.DB.QueryContext(ctx, `
			SELECT tp.id, tp.input_record_id, tp.topic_id, tp.tenant_id,
			       COALESCE(tp.canonical_topic_id, ''),
			       COALESCE(ot.status, ''),
			       COALESCE(tp.extracted_surface_text, ''),
			       COALESCE(tp.match_method, ''),
			       COALESCE(tp.match_score, 0),
			       COALESCE(tp.topic_desc, ''),
			       COALESCE(tp.reviewed_by, ''),
			       tp.reviewed_at,
			       tp.updated_at,tp.resolution_candidates,tp.resolution_state,tp.source_line_spans,tp.topic_lang
			FROM kb.topics tp
			LEFT JOIN kb.ontology_terms_current ot
			  ON ot.term_id = tp.canonical_topic_id
			 AND ot.tenant_id = tp.tenant_id
			WHERE tp.tenant_id = $1
			  AND `+predicate+`
 ORDER BY tp.reviewed_at NULLS FIRST,tp.id
			LIMIT $2 OFFSET $3`, tenant, limit, offset)
	}
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var items []SemanticAutoLinkItem
	for rows.Next() {
		var (
			it                SemanticAutoLinkItem
			candidates, lines []byte
			reviewedAt        sql.NullTime
		)
		if err := rows.Scan(
			&it.ID, &it.InputRecordID, &it.TopicID, &it.TenantID,
			&it.CanonicalTopicID, &it.CanonicalStatus,
			&it.ExtractedSurfaceText, &it.MatchMethod, &it.MatchScore,
			&it.TopicDesc, &it.ReviewedBy, &reviewedAt, &it.UpdatedAt, &candidates, &it.ResolutionState, &lines, &it.Lang,
		); err != nil {
			return nil, 0, err
		}
		if err := json.Unmarshal(candidates, &it.Candidates); err != nil {
			return nil, 0, err
		}
		if err := json.Unmarshal(lines, &it.Lines); err != nil {
			return nil, 0, err
		}
		if reviewedAt.Valid {
			ts := reviewedAt.Time
			it.ReviewedAt = &ts
		}
		if it.CanonicalTopicID != "" {
			if labels, lerr := s.loadLabelsForTerm(ctx, s.DB, tenant, it.CanonicalTopicID); lerr == nil {
				if disp, ok := SelectDisplayLabel(labels, preferredLang, s.defaultLang()); ok {
					it.CanonicalLabel = disp.Label
				}
			}
		}
		items = append(items, it)
	}
	return items, total, rows.Err()
}

// OverrideSemanticAutoLink lets a curator confirm, remap, or unlink a
// semantically auto-linked assignment in kb.topics.
func (s *Store) OverrideSemanticAutoLink(ctx context.Context, req OverrideSemanticLinkRequest) error {
	if s.DB == nil {
		return fmt.Errorf("db is nil (MID-20261211-1623)")
	}
	tenant := normalizeTenant(req.TenantID)
	if req.AssignmentID <= 0 {
		return fmt.Errorf("%w: assignment_id is required (MID-20261211-1627)", ErrInvalidInput)
	}

	if !s.isKeyword() {
		return s.reviewOccurrence(ctx, req, tenant)
	}
	var surface, currentCanonical string
	var err error
	err = s.DB.QueryRowContext(ctx, `
			SELECT COALESCE(raw_name, ''), COALESCE(canonical_keyword_id, '')
			FROM kb.keyword_occurrences
			WHERE occurrence_id = $1 AND tenant_id = $2`, req.AssignmentID, tenant).Scan(&surface, &currentCanonical)

	if errors.Is(err, sql.ErrNoRows) {
		return ErrTopicNotFound
	}
	if err != nil {
		return err
	}

	switch req.Action {
	case "confirm":
		_, err = s.DB.ExecContext(ctx, `
				UPDATE kb.keyword_occurrences
				SET reviewed_by = $3, reviewed_at = NOW(), updated_at = NOW()
				WHERE occurrence_id = $1 AND tenant_id = $2`,
			req.AssignmentID, tenant, nullableText(req.Actor))

		if err != nil {
			return err
		}
		if req.AddAliasOnTarget && currentCanonical != "" && strings.TrimSpace(surface) != "" {
			_, _ = s.PickCandidate(ctx, PickCandidateRequest{
				TenantID:    tenant,
				TermID:      currentCanonical,
				EnteredText: surface,
				Lang:        req.Lang,
				AddAlias:    true,
				Actor:       req.Actor,
			})
		}
		return nil

	case "remap":
		newTarget := strings.TrimSpace(req.NewCanonicalID)
		if newTarget == "" {
			return fmt.Errorf("%w: new_canonical_topic_id is required for remap (MID-20261211-1667)", ErrInvalidInput)
		}
		_, err = s.DB.ExecContext(ctx, `
				UPDATE kb.keyword_occurrences
				SET canonical_keyword_id = $3, match_method = 'manual', is_semantic_auto_link = FALSE,
				    reviewed_by = $4, reviewed_at = NOW(), updated_at = NOW()
				WHERE occurrence_id = $1 AND tenant_id = $2`,
			req.AssignmentID, tenant, newTarget, nullableText(req.Actor))

		if err != nil {
			return err
		}
		if req.AddAliasOnTarget && strings.TrimSpace(surface) != "" {
			_, _ = s.PickCandidate(ctx, PickCandidateRequest{
				TenantID:    tenant,
				TermID:      newTarget,
				EnteredText: surface,
				Lang:        req.Lang,
				AddAlias:    true,
				Actor:       req.Actor,
			})
		}
		return nil

	case "unlink":
		_, err = s.DB.ExecContext(ctx, `
				UPDATE kb.keyword_occurrences
				SET canonical_keyword_id = NULL, match_method = 'manual', is_semantic_auto_link = FALSE,
				    reviewed_by = $3, reviewed_at = NOW(), updated_at = NOW()
				WHERE occurrence_id = $1 AND tenant_id = $2`,
			req.AssignmentID, tenant, nullableText(req.Actor))

		return err

	default:
		return fmt.Errorf("%w: unsupported action %q (MID-20261211-1700)", ErrInvalidInput, req.Action)
	}
}

func (s *Store) reviewOccurrence(ctx context.Context, req OverrideSemanticLinkRequest, tenant string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var surface, target, lang string
	var recordID int64
	// Keep the same lock order as document replacement and Phase C.
	if s.RefreshRecord != nil {
		err = tx.QueryRowContext(ctx, `SELECT i.id FROM kb.inputs i JOIN kb.topics t ON t.input_record_id=i.id
 WHERE t.id=$1 AND t.tenant_id=$2 FOR UPDATE OF i`, req.AssignmentID, tenant).Scan(&recordID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrTopicNotFound
		}
		if err != nil {
			return err
		}
	}
	err = tx.QueryRowContext(ctx, `SELECT input_record_id,extracted_surface_text,COALESCE(canonical_topic_id,''),topic_lang
 FROM kb.topics WHERE id=$1 AND tenant_id=$2 FOR UPDATE`, req.AssignmentID, tenant).Scan(&recordID, &surface, &target, &lang)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrTopicNotFound
	}
	if err != nil {
		return err
	}
	switch req.Action {
	case "confirm":
		if target == "" {
			return ErrInvalidInput
		}
	case "remap":
		target = strings.TrimSpace(req.NewCanonicalID)
		if target == "" {
			return ErrInvalidInput
		}
	case "unlink":
		target = ""
	default:
		return ErrInvalidInput
	}
	if target != "" {
		var active bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM kb.ontology_terms_current WHERE tenant_id=$1 AND term_id=$2 AND term_kind='topic' AND status IN ('approved','proposed'))`, tenant, target).Scan(&active); err != nil {
			return err
		}
		if !active {
			return ErrTopicNotFound
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE kb.topics SET canonical_topic_id=NULLIF($3,''),
 match_method=CASE WHEN $4 THEN match_method ELSE 'manual' END,
 is_semantic_auto_link=is_semantic_auto_link AND $4,
 match_score=CASE WHEN $4 THEN match_score END, reviewed_by=$5,reviewed_at=NOW(),updated_at=NOW()
 WHERE id=$1 AND tenant_id=$2`, req.AssignmentID, tenant, target, req.Action == "confirm", nullableText(req.Actor))
	if err != nil {
		return err
	}
	if req.Action != "confirm" && s.RefreshRecord != nil {
		if _, err = s.RefreshRecord(ctx, tx, tenant, recordID); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if req.AddAliasOnTarget && target != "" && surface != "" {
		if lang == "" {
			lang = req.Lang
		}
		_, err = s.PickCandidate(ctx, PickCandidateRequest{TenantID: tenant, TermID: target, EnteredText: surface, Lang: lang, AddAlias: true, Actor: req.Actor})
	}
	return err
}

func (s *Store) loadLabelsForTerm(ctx context.Context, q queryer, tenantID, termID string) ([]TopicLabel, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT id, term_id, tenant_id, label, normalized_key, lang, label_role, status, create_time, COALESCE(create_by, '')
		FROM kb.ontology_term_labels
		WHERE tenant_id = $1 AND term_id = $2
		ORDER BY CASE label_role WHEN 'prefLabel' THEN 0 WHEN 'altLabel' THEN 1 ELSE 2 END,
		         lang ASC, id ASC`, tenantID, termID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var labels []TopicLabel
	for rows.Next() {
		var l TopicLabel
		if err := rows.Scan(&l.ID, &l.TermID, &l.TenantID, &l.Label, &l.NormalizedKey, &l.Lang, &l.LabelRole, &l.Status, &l.CreateTime, &l.CreateBy); err != nil {
			return nil, err
		}
		labels = append(labels, l)
	}
	return labels, rows.Err()
}

func (s *Store) loadRevisions(ctx context.Context, tenantID, termID string) ([]TopicRevision, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT id, tenant_id, term_id, action, actor, reason, detail, created_at
		FROM kb.ontology_topic_revisions
		WHERE tenant_id = $1 AND term_id = $2
		ORDER BY created_at DESC, id DESC
		LIMIT 50`, tenantID, termID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var revs []TopicRevision
	for rows.Next() {
		var (
			r           TopicRevision
			detailBytes []byte
		)
		if err := rows.Scan(&r.ID, &r.TenantID, &r.TermID, &r.Action, &r.Actor, &r.Reason, &detailBytes, &r.CreatedAt); err != nil {
			return nil, err
		}
		if len(detailBytes) > 0 {
			_ = json.Unmarshal(detailBytes, &r.Detail)
		}
		revs = append(revs, r)
	}
	return revs, rows.Err()
}

func (s *Store) recordRevision(ctx context.Context, q queryer, tenantID, termID, action, actor, reason string, detail map[string]any) error {
	detailJSON, _ := json.Marshal(detail)
	if len(detailJSON) == 0 {
		detailJSON = []byte("{}")
	}
	_, err := q.ExecContext(ctx, `
		INSERT INTO kb.ontology_topic_revisions (tenant_id, term_id, action, actor, reason, detail)
		VALUES ($1, $2, $3, $4, $5, $6::jsonb)`,
		tenantID, termID, action, actor, reason, string(detailJSON))
	return err
}

// duplicateHintCountSQL counts a topic's stored hints that reach
// DuplicateHintMinScore, matching what filterDuplicateHints returns.
var duplicateHintCountSQL = fmt.Sprintf(`(SELECT COUNT(*) FROM jsonb_array_elements(COALESCE(t.properties->'candidate_matches', '[]'::jsonb)) h
	WHERE COALESCE((h->>'score')::float8, 0) >= %v)`, DuplicateHintMinScore)

// filterDuplicateHints keeps the candidates similar enough to be likely
// duplicates. Topics created before the cut-off existed stored every Resolve
// candidate, so it is applied on read as well as on write.
func filterDuplicateHints(cands []TopicCandidate) []TopicCandidate {
	var out []TopicCandidate
	for _, c := range cands {
		if c.Score >= DuplicateHintMinScore {
			out = append(out, c)
		}
	}
	return out
}

// currentDuplicateHints brings a topic's stored hints up to date. Hints are
// saved when the topic is created, so a hinted topic may since have been
// merged (follow the redirect to the live topic and show its label), rejected
// or deprecated (drop it), or merged into this very topic (drop it).
func (s *Store) currentDuplicateHints(ctx context.Context, tenant, selfID string, hints []TopicCandidate, lang string) ([]TopicCandidate, error) {
	if len(hints) == 0 {
		return hints, nil
	}
	out := make([]TopicCandidate, 0, len(hints))
	seen := map[string]bool{selfID: true}
	for _, h := range hints {
		id, err := s.followRedirect(ctx, s.DB, tenant, h.TermID)
		if err != nil {
			return nil, err
		}
		if seen[id] {
			continue
		}
		var status string
		err = s.DB.QueryRowContext(ctx, `
			SELECT status FROM kb.ontology_terms_current
			WHERE tenant_id = $1 AND term_id = $2 AND term_kind = $3`,
			tenant, id, s.termKind()).Scan(&status)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if status != StatusApproved && status != StatusProposed {
			continue
		}
		seen[id] = true
		h.Status = status
		if id != h.TermID {
			h.RedirectedFrom = h.TermID
			h.TermID = id
			labels, err := s.loadLabelsForTerm(ctx, s.DB, tenant, id)
			if err != nil {
				return nil, err
			}
			if disp, ok := SelectDisplayLabel(labels, lang, s.defaultLang()); ok {
				h.PrefLabel = disp.Label
				h.PrefLabelLang = disp.Lang
			}
		}
		out = append(out, h)
	}
	return out, nil
}

func parseTopicProperties(raw []byte, t *Topic) {
	if len(raw) == 0 {
		return
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return
	}
	if b, ok := m["candidate_matches"]; ok {
		var cands []TopicCandidate
		if json.Unmarshal(b, &cands) == nil {
			t.CandidateMatches = filterDuplicateHints(cands)
		}
	}
	if b, ok := m["definitions_by_lang"]; ok {
		var defs map[string]string
		if json.Unmarshal(b, &defs) == nil {
			t.DefinitionsByLang = defs
		}
	}
	if b, ok := m["scope_notes_by_lang"]; ok {
		var scopes map[string]string
		if json.Unmarshal(b, &scopes) == nil {
			t.ScopeNotesByLang = scopes
		}
	}
}

func nullableText(s string) any {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	return s
}

package productreviews

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/chendingplano/deepdoc/server/api/ontology/keywords"
	"github.com/lib/pq"
)

// conceptScope is the keyword-concept scope product scope nodes ground to.
const conceptScope = "metric_subject"

// nodeNames returns every name a scope node is known by — label, English label
// and aliases, in any language — trimmed and de-duplicated. Grounding matches
// all of them, so "button" and "按钮" find the same concept or term.
func nodeNames(n ProfileNode) []string {
	return dedupeStrings(append([]string{n.Label, n.LabelEN}, n.Aliases...))
}

func (s Store) nodeNamesByID(ctx context.Context, profileID, nodeID int64) []string {
	var n ProfileNode
	var aliases []byte
	err := s.DB.QueryRowContext(ctx, `SELECT label, label_en, COALESCE(aliases, '[]'::jsonb)
		FROM kb.product_profile_nodes WHERE profile_id = $1 AND id = $2`, profileID, nodeID).Scan(&n.Label, &n.LabelEN, &aliases)
	if err != nil {
		return nil
	}
	n.Aliases = jsonStrings(aliases)
	return nodeNames(n)
}

// lowerNames returns the lower-cased and normalized spellings of names, for
// case-insensitive equality against stored labels.
func lowerNames(names []string) []string {
	var out []string
	for _, n := range names {
		n = strings.TrimSpace(n)
		if n == "" {
			continue
		}
		out = append(out, strings.ToLower(n))
		if v := normalizeName(n); v != "" {
			out = append(out, v)
		}
	}
	return dedupeStrings(out)
}

// conceptHit is a keyword concept matched to a name.
type conceptHit struct {
	ConceptID string
	Label     string
	Gloss     string
	Method    string // tier0_exact | tier1_norm | tier2_altkey | tier3_rewrite | tier4_initials | tier5_fuzzy | contains
}

func (h conceptHit) fuzzy() bool { return h.Method == "tier5_fuzzy" }

// activeConcept returns a concept in the grounding scope that is active or provisional
// (merged and deprecated concepts are never linked).
func (s Store) activeConcept(ctx context.Context, conceptID string) (label, gloss string, ok bool) {
	err := s.DB.QueryRowContext(ctx, `SELECT pref_label, COALESCE(gloss, '') FROM kb.keyword_concepts
		WHERE concept_id = $1 AND scope = $2 AND status IN ('active', 'provisional')`, conceptID, conceptScope).Scan(&label, &gloss)
	return label, gloss, err == nil
}

// findConcepts matches names against the keyword lexicon (every surface of a
// concept — preferred, alternate and hidden, in any language — via the tiered
// keyword resolver). Fuzzy near-matches are returned only when includeFuzzy is
// set: they may be suggested to a person but never grounded automatically.
func (s Store) findConcepts(ctx context.Context, names []string, includeFuzzy bool, limit int) []conceptHit {
	kf := &keywords.KeywordFamily{DB: s.DB, ResolverMode: "on"}
	var out []conceptHit
	seen := map[string]bool{}
	for _, name := range names {
		cands, err := kf.CandidateNodes(ctx, name, conceptScope)
		if err != nil {
			continue
		}
		for _, c := range cands {
			if seen[c.NodeID] || (c.Method == "tier5_fuzzy" && !includeFuzzy) {
				continue
			}
			label, gloss, ok := s.activeConcept(ctx, c.NodeID)
			if !ok {
				continue
			}
			seen[c.NodeID] = true
			out = append(out, conceptHit{ConceptID: c.NodeID, Label: label, Gloss: gloss, Method: c.Method})
			if limit > 0 && len(out) >= limit {
				return out
			}
		}
	}
	return out
}

// containsConcepts finds active concepts with a surface that contains text.
func (s Store) containsConcepts(ctx context.Context, text string, limit int) []conceptHit {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT c.concept_id, c.pref_label, COALESCE(c.gloss, '')
		FROM kb.keyword_concepts c
		WHERE c.scope = $1 AND c.status IN ('active', 'provisional')
		  AND EXISTS (SELECT 1 FROM kb.keyword_surfaces s
		              WHERE s.concept_id = c.concept_id AND lower(s.surface) LIKE '%' || lower($2) || '%')
		ORDER BY length(c.pref_label), c.concept_id
		LIMIT $3`, conceptScope, text, limit)
	if err != nil {
		return nil
	}
	defer func() { _ = rows.Close() }()
	var out []conceptHit
	for rows.Next() {
		var h conceptHit
		if rows.Scan(&h.ConceptID, &h.Label, &h.Gloss) == nil {
			h.Method = "contains"
			out = append(out, h)
		}
	}
	return out
}

// termHit is an ontology term matched through one of its labels.
type termHit struct {
	TermID string
	Label  string
	Lang   string
	Role   string
	Exact  bool
}

// findTerms matches names against every non-rejected, non-superseded label of
// ontology terms (preferred, alternate, hidden; any language). When contains
// is set it also returns labels that merely contain text.
func (s Store) findTerms(ctx context.Context, names []string, contains string, limit int) []termHit {
	lower := lowerNames(names)
	if len(lower) == 0 && contains == "" {
		return nil
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT DISTINCT ON (l.term_id) l.term_id, l.label, l.lang, l.label_role,
		       lower(btrim(l.label)) = ANY($1) AS exact
		FROM kb.ontology_term_labels l
		WHERE l.status NOT IN ('rejected', 'superseded')
		  AND (lower(btrim(l.label)) = ANY($1) OR ($2 <> '' AND lower(l.label) LIKE '%' || lower($2) || '%'))
		ORDER BY l.term_id, (lower(btrim(l.label)) = ANY($1)) DESC, (l.label_role = 'prefLabel') DESC, l.version DESC`,
		pq.Array(lower), strings.TrimSpace(contains))
	if err != nil {
		return nil
	}
	defer func() { _ = rows.Close() }()
	var out []termHit
	for rows.Next() {
		var h termHit
		if rows.Scan(&h.TermID, &h.Label, &h.Lang, &h.Role, &h.Exact) == nil {
			out = append(out, h)
		}
	}
	// exact hits first, then the rest; cap after ordering.
	exact, rest := []termHit{}, []termHit{}
	for _, h := range out {
		if h.Exact {
			exact = append(exact, h)
		} else {
			rest = append(rest, h)
		}
	}
	out = append(exact, rest...)
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

func (s Store) termExists(ctx context.Context, termID string) bool {
	var one int
	return s.DB.QueryRowContext(ctx, `SELECT 1 FROM kb.ontology_term_labels
		WHERE term_id = $1 AND status NOT IN ('rejected', 'superseded') LIMIT 1`, termID).Scan(&one) == nil
}

func jsonStrings(raw []byte) []string {
	var out []string
	_ = json.Unmarshal(raw, &out)
	return out
}

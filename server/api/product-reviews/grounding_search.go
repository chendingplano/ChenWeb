package productreviews

import (
	"context"
	"database/sql"
	"net/http"
	"strings"

	docprocessing "github.com/chendingplano/deepdoc/server/api/doc-processing"
	"github.com/chendingplano/deepdoc/server/api/kbsearch"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/labstack/echo/v4"
	"github.com/lib/pq"
)

const groundingCandidateLimit = 20

// withGroundingUser tags ctx with the signed-in user so the LLM usage events of
// this request carry user_id. An anonymous request keeps the context unchanged.
func withGroundingUser(ctx context.Context, u *ApiTypes.UserInfo) context.Context {
	if u == nil {
		return ctx
	}
	return docprocessing.WithLLMUserID(ctx, u.UserId)
}

// Similarity floors for suggestions shown to a person (cosine, bge-m3 1024-d).
// Measured on the dev knowledge base: near-identical names score 0.83-0.85,
// cross-language equivalents 0.72-0.76, unrelated objects about 0.57-0.58 and
// loosely related single-word terms 0.58-0.67. Objects therefore start at 0.60;
// terms and concepts are short labels with noisier neighbours, so 0.65.
// Automatic grounding uses the much stricter [grounding] object_embedding_min.
const (
	groundingObjectSimMin = 0.60
	groundingRefSimMin    = 0.65
)

// GroundingCandidate is one canonical object proposed for an ungrounded node.
// Signals explain why it was proposed: "exact" (a name, alias or synonym equals
// the query, in any language), "keyword" (lexical match), "fuzzy" (near spelling,
// concepts only) and "semantic" (embedding neighbour).
type GroundingCandidate struct {
	// Kind is "object", "concept" or "term"; ID is the object_id, concept_id or term_id.
	Kind            string   `json:"kind"`
	ID              string   `json:"id"`
	ObjectID        string   `json:"object_id"`
	CanonicalName   string   `json:"canonical_name"`
	CanonicalNameEN string   `json:"canonical_name_en"`
	ObjectType      string   `json:"object_type"`
	ReconcileStatus string   `json:"reconcile_status"`
	Score           float64  `json:"score"`
	VectorSim       float64  `json:"vector_sim"`
	Signals         []string `json:"signals"`
}

// SearchGroundingCandidates runs a hybrid search over kb.object_nodes: a lexical
// ranking (names, aliases, search document) and — when vec is non-empty — a
// pgvector cosine ranking, fused by Reciprocal Rank Fusion. Exact name/alias
// matches always sort first. Rejected and merged objects are never proposed.
// It never calls an LLM; the query vector is computed by the caller.
func (s Store) SearchGroundingCandidates(ctx context.Context, queryText string, vec []float64, limit int) ([]GroundingCandidate, error) {
	queryText = strings.TrimSpace(queryText)
	if queryText == "" {
		return []GroundingCandidate{}, nil
	}
	if limit <= 0 {
		limit = groundingCandidateLimit
	}
	norm := []string{}
	if n := normalizeName(queryText); n != "" {
		norm = append(norm, n)
	}
	var vecArg sql.NullString
	if len(vec) > 0 {
		vecArg = sql.NullString{String: formatVector(vec), Valid: true}
	}
	const q = `
WITH lex AS (
	SELECT o.id,
	       ROW_NUMBER() OVER (ORDER BY ts_rank_cd(to_tsvector('simple', COALESCE(o.search_document, '')),
	                                              plainto_tsquery('simple', $1)) DESC, o.id) AS rnk
	FROM kb.object_nodes o
	WHERE o.reconcile_status NOT IN ('rejected', 'merged')
	  AND (to_tsvector('simple', COALESCE(o.search_document, '')) @@ plainto_tsquery('simple', $1)
	       OR o.normalized_names ?| $2
	       OR lower(o.canonical_name) LIKE '%' || lower($1) || '%'
	       OR lower(COALESCE(o.canonical_name_en, '')) LIKE '%' || lower($1) || '%'
	       OR lower(COALESCE(o.canonical_name_zh, '')) LIKE '%' || lower($1) || '%')
	LIMIT $3
), sem AS (
	SELECT o.id,
	       ROW_NUMBER() OVER (ORDER BY o.embedding <=> $4::vector, o.id) AS rnk,
	       1 - (o.embedding <=> $4::vector) AS vecsim
	FROM kb.object_nodes o
	WHERE $4::vector IS NOT NULL AND o.embedding IS NOT NULL
	  AND o.reconcile_status NOT IN ('rejected', 'merged')
	  AND (1 - (o.embedding <=> $4::vector)) >= $6
	ORDER BY rnk
	LIMIT $3
), fused AS (
	SELECT COALESCE(lex.id, sem.id) AS id,
	       COALESCE(1.0 / ($5 + lex.rnk), 0.0) + COALESCE(1.0 / ($5 + sem.rnk), 0.0) AS score,
	       COALESCE(sem.vecsim, 0.0) AS vecsim,
	       lex.id IS NOT NULL AS has_lex, sem.id IS NOT NULL AS has_sem
	FROM lex FULL OUTER JOIN sem ON lex.id = sem.id
)
SELECT o.object_id, o.canonical_name, COALESCE(o.canonical_name_en, ''), o.object_type,
       COALESCE(o.reconcile_status, ''), f.score, f.vecsim, f.has_lex, f.has_sem,
       (o.normalized_names ?| $2 OR lower(o.canonical_name) = lower($1)
        OR lower(COALESCE(o.canonical_name_en, '')) = lower($1)
        OR lower(COALESCE(o.canonical_name_zh, '')) = lower($1)) AS is_exact
FROM fused f JOIN kb.object_nodes o ON o.id = f.id
ORDER BY is_exact DESC, f.score DESC, o.id
LIMIT $3`
	rows, err := s.DB.QueryContext(ctx, q, queryText, pq.Array(norm), limit, vecArg, rrfK, groundingObjectSimMin)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []GroundingCandidate{}
	for rows.Next() {
		var c GroundingCandidate
		var hasLex, hasSem, exact bool
		if err := rows.Scan(&c.ObjectID, &c.CanonicalName, &c.CanonicalNameEN, &c.ObjectType,
			&c.ReconcileStatus, &c.Score, &c.VectorSim, &hasLex, &hasSem, &exact); err != nil {
			return nil, err
		}
		c.Kind, c.ID = "object", c.ObjectID
		c.Signals = []string{}
		if exact {
			c.Signals = append(c.Signals, "exact")
		}
		if hasLex {
			c.Signals = append(c.Signals, "keyword")
		}
		if hasSem {
			c.Signals = append(c.Signals, "semantic")
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// SearchProductProfileGroundingCandidates — POST /kb/product-profiles/:id/grounding/search
// body {"query": "...", "node_id": 12}; returns, for a human to link or reject,
// canonical objects, keyword concepts and ontology terms. Each kind is matched by
// keyword (names, labels, synonyms, any language) and by meaning (embeddings);
// concepts also by near spelling. node_id adds that node's English label and
// aliases to the names searched. semantic is false when the query could not be
// embedded; semantic_missing lists kinds that have no embeddings yet.
func SearchProductProfileGroundingCandidates(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261124-632")
	defer rc.Close()
	profileID, err := idParam(c, "id")
	if err != nil || profileID <= 0 {
		return c.NoContent(http.StatusBadRequest)
	}
	var body struct {
		Query  string `json:"query"`
		NodeID int64  `json:"node_id"`
	}
	if err := c.Bind(&body); err != nil || strings.TrimSpace(body.Query) == "" {
		return c.NoContent(http.StatusBadRequest)
	}
	ctx := withGroundingUser(c.Request().Context(), rc.IsAuthenticated())
	store := Store{DB: ApiTypes.ProjectDBHandle}
	query := strings.TrimSpace(body.Query)
	var vec []float64
	semantic := false
	if kbsearch.SemanticSearchEnabled() {
		if v, ok := docprocessing.EmbedSearchQuery(ctx, query); ok {
			vec, semantic = v, true
		}
	}
	rows, err := store.SearchGroundingCandidates(ctx, query, vec, groundingCandidateLimit)
	if err != nil {
		rc.GetLogger().Error("grounding candidate search failed", "error", err)
		return c.JSON(http.StatusInternalServerError, map[string]any{"status": false, "error_code": "failed"})
	}
	names := dedupeStrings(append([]string{query}, store.nodeNamesByID(ctx, profileID, body.NodeID)...))
	rows = append(rows, store.conceptCandidates(ctx, names, query, vec)...)
	rows = append(rows, store.termCandidates(ctx, names, query, vec)...)
	missing := []string{}
	if semantic {
		o, k, t := store.groundingSemanticCoverage(ctx)
		for _, kv := range []struct {
			kind string
			has  bool
		}{{EmbedKindObject, o}, {EmbedKindConcept, k}, {EmbedKindTerm, t}} {
			if !kv.has {
				missing = append(missing, kv.kind)
			}
		}
	}
	rc.GetLogger().Info("grounding candidates searched", "results", len(rows), "semantic", semantic, "semantic_missing", missing)
	return c.JSON(http.StatusOK, map[string]any{"status": true, "semantic": semantic, "semantic_missing": missing, "rows": rows})
}

func (s Store) conceptCandidates(ctx context.Context, names []string, query string, vec []float64) []GroundingCandidate {
	var out []GroundingCandidate
	index := map[string]int{}
	add := func(h conceptHit) {
		if _, dup := index[h.ConceptID]; dup {
			return
		}
		index[h.ConceptID] = len(out)
		sig := "keyword"
		switch {
		case h.fuzzy():
			sig = "fuzzy"
		case h.Method != "contains":
			sig = "exact"
		}
		out = append(out, GroundingCandidate{Kind: "concept", ID: h.ConceptID, CanonicalName: h.Label,
			CanonicalNameEN: h.Gloss, ObjectType: conceptScope, Signals: []string{sig}})
	}
	for _, h := range s.findConcepts(ctx, names, true, 10) {
		add(h)
	}
	for _, h := range s.containsConcepts(ctx, query, 10) {
		add(h)
	}
	for _, h := range s.semanticRefs(ctx, EmbedKindConcept, vec, groundingRefSimMin, 10) {
		if i, dup := index[h.ID]; dup {
			out[i].Signals, out[i].VectorSim = append(out[i].Signals, "semantic"), h.Sim
			continue
		}
		if label, gloss, ok := s.activeConcept(ctx, h.ID); ok {
			index[h.ID] = len(out)
			out = append(out, GroundingCandidate{Kind: "concept", ID: h.ID, CanonicalName: label, CanonicalNameEN: gloss,
				ObjectType: conceptScope, Signals: []string{"semantic"}, VectorSim: h.Sim})
		}
	}
	return out
}

func (s Store) termCandidates(ctx context.Context, names []string, query string, vec []float64) []GroundingCandidate {
	var out []GroundingCandidate
	index := map[string]int{}
	for _, h := range s.findTerms(ctx, names, query, 10) {
		sig := "keyword"
		if h.Exact {
			sig = "exact"
		}
		index[h.TermID] = len(out)
		out = append(out, GroundingCandidate{Kind: "term", ID: h.TermID, CanonicalName: h.Label,
			CanonicalNameEN: h.TermID + " · " + h.Lang, ObjectType: h.Role, Signals: []string{sig}})
	}
	for _, h := range s.semanticRefs(ctx, EmbedKindTerm, vec, groundingRefSimMin, 10) {
		if i, dup := index[h.ID]; dup {
			out[i].Signals, out[i].VectorSim = append(out[i].Signals, "semantic"), h.Sim
			continue
		}
		var label, lang, role string
		err := s.DB.QueryRowContext(ctx, `SELECT label, lang, label_role FROM kb.ontology_term_labels
			WHERE term_id = $1 AND status NOT IN ('rejected', 'superseded')
			ORDER BY (label_role = 'prefLabel') DESC, version DESC LIMIT 1`, h.ID).Scan(&label, &lang, &role)
		if err != nil {
			continue
		}
		index[h.ID] = len(out)
		out = append(out, GroundingCandidate{Kind: "term", ID: h.ID, CanonicalName: label,
			CanonicalNameEN: h.ID + " · " + lang, ObjectType: role, Signals: []string{"semantic"}, VectorSim: h.Sim})
	}
	return out
}

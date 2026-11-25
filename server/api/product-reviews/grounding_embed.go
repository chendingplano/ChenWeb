package productreviews

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"sync"

	docprocessing "github.com/chendingplano/deepdoc/server/api/doc-processing"
)

// Embedding kinds the grounding search can match by meaning. Objects keep their
// vector in kb.object_nodes.embedding; concepts and terms in kb.grounding_embeddings.
const (
	EmbedKindObject  = "object"
	EmbedKindConcept = "concept"
	EmbedKindTerm    = "term"
)

// embedSelect returns, per kind, a query yielding (ref_id, text) for the rows to
// embed. %s receives extra WHERE conditions; $1 is the optional single ref id
// (” = all) and $2 the reembed flag.
func embedSelect(kind string) (string, error) {
	switch kind {
	case EmbedKindObject:
		return `SELECT o.object_id, ` + docprocessing.ObjectEmbedTextExpr + `
			FROM kb.object_nodes o
			WHERE o.reconcile_status NOT IN ('rejected', 'merged')
			  AND ($1 = '' OR o.object_id = $1) AND ($2 OR o.embedding IS NULL)
			ORDER BY o.id`, nil
	case EmbedKindConcept:
		return `SELECT c.concept_id,
			concat_ws(' | ', c.pref_label, NULLIF(c.gloss, ''),
			  (SELECT string_agg(DISTINCT s.surface, ' | ') FROM kb.keyword_surfaces s WHERE s.concept_id = c.concept_id))
			FROM kb.keyword_concepts c
			WHERE c.scope = 'metric_subject' AND c.status IN ('active', 'provisional') AND ($1 = '' OR c.concept_id = $1)
			  AND ($2 OR NOT EXISTS (SELECT 1 FROM kb.grounding_embeddings g WHERE g.kind = 'concept' AND g.ref_id = c.concept_id))
			ORDER BY c.concept_id`, nil
	case EmbedKindTerm:
		return `SELECT l.term_id, string_agg(DISTINCT l.label, ' | ')
			FROM kb.ontology_term_labels l
			WHERE l.status NOT IN ('rejected', 'superseded') AND ($1 = '' OR l.term_id = $1)
			  AND ($2 OR NOT EXISTS (SELECT 1 FROM kb.grounding_embeddings g WHERE g.kind = 'term' AND g.ref_id = l.term_id))
			GROUP BY l.term_id ORDER BY l.term_id`, nil
	}
	return "", fmt.Errorf("unknown embedding kind %q", kind)
}

// EmbedResult summarizes one backfill call.
type EmbedResult struct {
	Kind      string `json:"kind"`
	Scanned   int    `json:"scanned"`
	Embedded  int    `json:"embedded"`
	Failed    int    `json:"failed"`
	Remaining int    `json:"remaining"`
}

type embedCandidate struct{ id, text string }

func loadEmbedCandidates(ctx context.Context, db *sql.DB, kind, onlyID string, reembed bool) ([]embedCandidate, error) {
	q, err := embedSelect(kind)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, q, onlyID, reembed)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []embedCandidate
	for rows.Next() {
		var c embedCandidate
		if err := rows.Scan(&c.id, &c.text); err != nil {
			return nil, err
		}
		if c.text = strings.TrimSpace(c.text); c.text != "" {
			out = append(out, c)
		}
	}
	return out, rows.Err()
}

func storeEmbedding(ctx context.Context, db *sql.DB, kind string, c embedCandidate, vec []float64) error {
	if kind == EmbedKindObject {
		_, err := db.ExecContext(ctx, `UPDATE kb.object_nodes SET embedding = $2::vector WHERE object_id = $1`, c.id, formatVector(vec))
		return err
	}
	_, err := db.ExecContext(ctx, `INSERT INTO kb.grounding_embeddings (kind, ref_id, embed_text, embedding)
		VALUES ($1, $2, $3, $4::vector)
		ON CONFLICT (kind, ref_id) DO UPDATE SET embed_text = EXCLUDED.embed_text, embedding = EXCLUDED.embedding, updated_at = NOW()`,
		kind, c.id, c.text, formatVector(vec))
	return err
}

// BackfillGroundingEmbeddings embeds objects, concepts or terms that have no
// embedding yet (all of them when reembed is set), at most limit per call
// (<= 0: no bound), with the given number of concurrent embed calls.
func BackfillGroundingEmbeddings(ctx context.Context, db *sql.DB, embed EmbedFunc, kind string, reembed bool, limit, workers int) (EmbedResult, error) {
	res := EmbedResult{Kind: kind}
	if db == nil || embed == nil {
		return res, fmt.Errorf("db and embed func are required")
	}
	cands, err := loadEmbedCandidates(ctx, db, kind, "", reembed)
	if err != nil {
		return res, err
	}
	if limit > 0 && len(cands) > limit {
		res.Remaining = len(cands) - limit
		cands = cands[:limit]
	}
	if workers <= 0 {
		workers = 4
	}
	var mu sync.Mutex
	work := make(chan embedCandidate)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for c := range work {
				vec, ok := embed(ctx, c.text)
				var werr error
				if ok {
					werr = storeEmbedding(ctx, db, kind, c, vec)
				}
				mu.Lock()
				res.Scanned++
				if ok && werr == nil {
					res.Embedded++
				} else {
					res.Failed++
				}
				mu.Unlock()
			}
		}()
	}
	for _, c := range cands {
		if ctx.Err() != nil {
			break
		}
		work <- c
	}
	close(work)
	wg.Wait()
	return res, ctx.Err()
}

// groundingSemanticCoverage reports which kinds have at least one embedding, so
// the UI can say why a semantic search found nothing.
func (s Store) groundingSemanticCoverage(ctx context.Context) (objects, concepts, terms bool) {
	_ = s.DB.QueryRowContext(ctx, `SELECT
		EXISTS (SELECT 1 FROM kb.object_nodes WHERE embedding IS NOT NULL),
		EXISTS (SELECT 1 FROM kb.grounding_embeddings WHERE kind = 'concept'),
		EXISTS (SELECT 1 FROM kb.grounding_embeddings WHERE kind = 'term')`).Scan(&objects, &concepts, &terms)
	return
}

type semanticHit struct {
	ID  string
	Sim float64
}

// semanticRefs returns the nearest concepts or terms to vec at or above minSim.
func (s Store) semanticRefs(ctx context.Context, kind string, vec []float64, minSim float64, limit int) []semanticHit {
	if len(vec) == 0 {
		return nil
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT ref_id, 1 - (embedding <=> $2::vector) AS sim
		FROM kb.grounding_embeddings WHERE kind = $1 AND (1 - (embedding <=> $2::vector)) >= $3
		ORDER BY embedding <=> $2::vector LIMIT $4`, kind, formatVector(vec), minSim, limit)
	if err != nil {
		return nil
	}
	defer func() { _ = rows.Close() }()
	var out []semanticHit
	for rows.Next() {
		var h semanticHit
		if rows.Scan(&h.ID, &h.Sim) == nil {
			out = append(out, h)
		}
	}
	return out
}

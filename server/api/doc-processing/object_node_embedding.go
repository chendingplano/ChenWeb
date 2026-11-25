package docprocessing

import (
	"context"
	"database/sql"

	"github.com/chendingplano/deepdoc/server/api/kbsearch"
)

// ObjectEmbedTextExpr is the SQL expression (over kb.object_nodes aliased `o`)
// for the text an object is embedded from: its names in every language, its
// aliases and its description. Backfills use the same expression.
const ObjectEmbedTextExpr = `concat_ws(' | ', NULLIF(o.canonical_name, ''), NULLIF(o.canonical_name_en, ''), NULLIF(o.canonical_name_zh, ''),
	(SELECT string_agg(a, ' | ') FROM jsonb_array_elements_text(o.aliases) a), NULLIF(o.description, ''))`

// EmbedObjectNode computes and stores the embedding of one object so it can be
// found by meaning (Product Review grounding search, grounding fallback). It is
// best effort: with semantic search off, or on any failure, the object stays
// keyword-searchable and the next backfill picks it up. Call it after the
// transaction that created the object has committed.
func EmbedObjectNode(ctx context.Context, db *sql.DB, objectID string) {
	if db == nil || objectID == "" || !kbsearch.SemanticSearchEnabled() {
		return
	}
	var text string
	if err := db.QueryRowContext(ctx, `SELECT `+ObjectEmbedTextExpr+` FROM kb.object_nodes o WHERE o.object_id = $1`, objectID).Scan(&text); err != nil || text == "" {
		return
	}
	vec, ok := embedQueryText(ctx, text)
	if !ok {
		return
	}
	_, _ = db.ExecContext(ctx, `UPDATE kb.object_nodes SET embedding = $2::vector WHERE object_id = $1`, objectID, kbsearch.FormatVectorLiteral(vec))
}

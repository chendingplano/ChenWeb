package searchengine

import (
	"context"
	"database/sql"
	"os"
	"strconv"
	"testing"

	_ "github.com/lib/pq"
)

// TestVectorListLiveStoreScope runs both meaning-search paths against a real database: exact
// comparison for a small store selection and the index walk for a large one. It runs only when
// KNOWLEDGE_STORE_LIVE_DSN is set (credentials through PGUSER and PGPASSWORD) and only reads.
func TestVectorListLiveStoreScope(t *testing.T) {
	dsn := os.Getenv("KNOWLEDGE_STORE_LIVE_DSN")
	if dsn == "" {
		t.Skip("KNOWLEDGE_STORE_LIVE_DSN is not set")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	var store int64
	var pieces int
	var vec string
	err = db.QueryRow(`
SELECT m.knowledge_store_id, count(*) OVER (PARTITION BY m.knowledge_store_id), sa.embedding::text
FROM kb.search_artifacts sa JOIN kb.knowledge_store_inputs m ON m.input_id = sa.input_record_id
JOIN kb.knowledge_stores s ON s.id = m.knowledge_store_id AND s.status = 'active'
WHERE sa.embedding IS NOT NULL
ORDER BY 2, sa.artifact_id LIMIT 1`).Scan(&store, &pieces, &vec)
	if err != nil {
		t.Skipf("no store with meaning entries: %v", err)
	}
	ctx := context.Background()
	f := Filters{KnowledgeStoreIDs: []int64{store}}

	t.Setenv("SEARCH_EXACT_VECTOR_MAX_ROWS", strconv.Itoa(pieces+1000))
	exact, err := vectorList(ctx, db, vec, f, nil, 50)
	if err != nil {
		t.Fatalf("exact path: %v", err)
	}
	if len(exact) == 0 || exact[0].distance > 0.0001 {
		t.Fatalf("exact path: %d hits, first distance %v; the query vector's own piece should come first", len(exact), exact)
	}

	t.Setenv("SEARCH_EXACT_VECTOR_MAX_ROWS", "0")
	walked, err := vectorList(ctx, db, vec, f, nil, 50)
	if err != nil {
		t.Fatalf("index path: %v", err)
	}
	t.Logf("store %d (%d pieces with a meaning entry): exact %d hits, index walk %d hits", store, pieces, len(exact), len(walked))
}

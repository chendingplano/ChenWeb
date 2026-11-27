package searchengine

import (
	"context"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

// A store-scoped search whose stores hold few pieces compares the query with each of them
// instead of walking the meaning index (openspec knowledge-store-membership).
func TestVectorListComparesSmallStoreSelectionsExactly(t *testing.T) {
	t.Setenv("SEARCH_EXACT_VECTOR_MAX_ROWS", "1000")
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT count\(\*\) FROM \(.*kb\.search_artifacts sa WHERE sa\.embedding IS NOT NULL AND .*store_member\.knowledge_store_id = ANY\(\$1\).*LIMIT 1001`).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(500))
	mock.ExpectQuery(`WITH selected AS MATERIALIZED`).
		WillReturnRows(sqlmock.NewRows([]string{"artifact_type", "artifact_id", "distance"}).AddRow("metric", "m-1", 0.1))
	mock.ExpectRollback()

	hits, err := vectorList(context.Background(), db, "[0.1,0.2]", Filters{KnowledgeStoreIDs: []int64{3}}, nil, 200)
	if err != nil || len(hits) != 1 {
		t.Fatalf("hits = %v err = %v", hits, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestVectorListWalksTheIndexForLargeStoreSelections(t *testing.T) {
	t.Setenv("SEARCH_EXACT_VECTOR_MAX_ROWS", "1000")
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT count\(\*\) FROM`).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1001))
	mock.ExpectExec(`SET LOCAL hnsw\.iterative_scan = relaxed_order`).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectQuery(`ORDER BY sa\.embedding <=> \$1::vector LIMIT 200`).
		WillReturnRows(sqlmock.NewRows([]string{"artifact_type", "artifact_id", "distance"}).AddRow("metric", "m-1", 0.1))
	mock.ExpectRollback()

	if _, err := vectorList(context.Background(), db, "[0.1,0.2]", Filters{KnowledgeStoreIDs: []int64{3}}, nil, 200); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestExactVectorMaxRows(t *testing.T) {
	for raw, want := range map[string]int{"": 20000, "0": 0, "500": 500, "-1": 20000, "x": 20000} {
		t.Setenv("SEARCH_EXACT_VECTOR_MAX_ROWS", raw)
		if got := exactVectorMaxRows(); got != want {
			t.Errorf("SEARCH_EXACT_VECTOR_MAX_ROWS=%q: %d, want %d", raw, got, want)
		}
	}
}

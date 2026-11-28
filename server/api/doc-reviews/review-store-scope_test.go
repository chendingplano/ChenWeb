package docreviews

import (
	"context"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestReviewStoreScopeDefaultsToMembership(t *testing.T) {
	db, mock, _ := sqlmock.New()
	defer db.Close()
	mock.ExpectQuery(`(?s)FROM kb.knowledge_stores.*kb.knowledge_store_inputs`).WithArgs(int64(42)).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(3).AddRow(8))
	ids, err := reviewSearchStoreIDs(context.Background(), db, 42, nil)
	if err != nil || len(ids) != 2 || ids[0] != 3 || ids[1] != 8 {
		t.Fatalf("ids=%v err=%v", ids, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestReviewStoreScopeNeverFallsBackToAll(t *testing.T) {
	db, mock, _ := sqlmock.New()
	defer db.Close()
	mock.ExpectQuery(`FROM kb.knowledge_stores`).WillReturnRows(sqlmock.NewRows([]string{"id"}))
	if _, err := reviewSearchStoreIDs(context.Background(), db, 42, nil); err == nil {
		t.Fatal("storeless review must fail closed")
	}
}

func TestReviewStoreScopeRejectsUnknownConfiguredStore(t *testing.T) {
	db, mock, _ := sqlmock.New()
	defer db.Close()
	mock.ExpectQuery(`FROM kb.knowledge_stores`).WillReturnRows(sqlmock.NewRows([]string{"id", "name"}).AddRow(3, "A"))
	if _, err := reviewSearchStoreIDs(context.Background(), db, 42, []string{"A", "missing"}); err == nil {
		t.Fatal("partial config must fail")
	}
}

func TestReviewStoreScopeConfiguredNames(t *testing.T) {
	db, mock, _ := sqlmock.New()
	defer db.Close()
	mock.ExpectQuery(`(?s)ks.name = ANY`).WithArgs(`{"Research"}`).WillReturnRows(sqlmock.NewRows([]string{"id", "name"}).AddRow(8, "Research"))
	ids, err := reviewSearchStoreIDs(context.Background(), db, 42, []string{"Research"})
	if err != nil || len(ids) != 1 || ids[0] != 8 {
		t.Fatalf("ids=%v err=%v", ids, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
	cfg, err := parseDocReviewConfig([]byte("knowledge_stores = [\"Research\"]\n"))
	if err != nil || len(cfg.KnowledgeStores) != 1 || cfg.KnowledgeStores[0] != "Research" {
		t.Fatalf("cfg=%+v err=%v", cfg, err)
	}
}

func TestReviewStoreScopeRejectsAmbiguousNameEvenWhenRowCountMatches(t *testing.T) {
	db, mock, _ := sqlmock.New()
	defer db.Close()
	mock.ExpectQuery(`FROM kb.knowledge_stores`).WillReturnRows(sqlmock.NewRows([]string{"id", "name"}).AddRow(3, "A").AddRow(8, "A"))
	if _, err := reviewSearchStoreIDs(context.Background(), db, 42, []string{"A", "missing"}); err == nil {
		t.Fatal("duplicate A must not mask missing store")
	}
}

func TestReviewCrossRecordToolsRejectOtherStores(t *testing.T) {
	for _, name := range []string{"get_artifact_context", "get_document_metadata"} {
		t.Run(name, func(t *testing.T) {
			db, mock, _ := sqlmock.New()
			defer db.Close()
			mock.ExpectQuery(`FROM kb.knowledge_stores`).WithArgs(int64(19)).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(3))
			mock.ExpectQuery(`SELECT EXISTS`).WithArgs(int64(42), "{3}").WillReturnRows(sqlmock.NewRows([]string{"allowed"}).AddRow(false))
			_, err := buildToolRegistry(db)[name].Execute(context.Background(), 19, map[string]any{"record_id": float64(42), "artifact_id": "42_m_1"})
			if err == nil {
				t.Fatal("cross-store read must fail")
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

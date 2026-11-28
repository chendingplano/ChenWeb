package kbhandler

import (
	"context"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestBackfillStorelessInputs(t *testing.T) {
	db, mock, _ := sqlmock.New()
	defer db.Close()
	expectDefaultStoreIDLookup(mock, "Default", 3)
	expectDefaultStoreFetch(mock, 3, "Default")
	mock.ExpectExec(`(?s)UPDATE kb.inputs.*home_knowledge_store_id.*IS NULL`).WithArgs(int64(3)).WillReturnResult(sqlmock.NewResult(0, 16))
	n, err := BackfillStorelessInputs(context.Background(), db, "Default")
	if err != nil || n != 16 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

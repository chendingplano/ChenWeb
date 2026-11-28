package kbhandler

import (
	"context"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestObjectSearchFiltersBySourceMembershipBeforePagination(t *testing.T) {
	db, mock, _ := sqlmock.New()
	defer db.Close()
	mock.ExpectQuery(`(?s)FROM kb.object_nodes.*EXISTS.*kb.artifact_objects.*source_record_id.*ANY.*ORDER BY id LIMIT`).
		WithArgs(50, 0, "{3,8}").WillReturnRows(sqlmock.NewRows([]string{"id", "object_id", "canonical_name", "canonical_name_en", "object_type", "reconcile_status"}))
	_, err := searchObjectNodes(context.Background(), db, objectSearchRequest{StoreIDs: []int64{3, 8}}, 50, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

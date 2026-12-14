package docprocessing

import (
	"context"
	"database/sql"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

// Two chunks can propose the same new name at once. The insert must skip a
// conflict on any unique rule, then read back the proposed row (ChenWeb#152).
func TestCreateProposedSkipsAnyUniqueConflict(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectQuery(`INSERT INTO kb\.product_names .* ON CONFLICT DO NOTHING\s+RETURNING id`).
		WillReturnError(sql.ErrNoRows)
	mock.ExpectQuery(`SELECT id FROM kb\.product_names WHERE product_name = \$1 AND status = 'proposed'`).
		WithArgs("pulse generator").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(int64(105917)))

	id, err := ProductNameSQLStore{DB: db}.CreateProposed(context.Background(), "pulse generator", "", []byte(`{}`), nil)
	if err != nil || id != 105917 {
		t.Fatalf("CreateProposed = %d, %v; want the concurrently proposed row 105917", id, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

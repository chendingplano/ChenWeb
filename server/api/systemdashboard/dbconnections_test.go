package systemdashboard

import (
	"context"
	"database/sql"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestQueryDBConnections(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	mock.ExpectQuery(`max_connections`).
		WillReturnRows(sqlmock.NewRows([]string{"max", "reserved"}).AddRow(100, 3))
	mock.ExpectQuery(`FROM pg_stat_activity`).
		WillReturnRows(sqlmock.NewRows([]string{"db", "total", "active", "idle", "idle_txn"}).
			AddRow("miner", 16, 1, 14, 1).
			AddRow("kratos", 12, 0, 12, 0))

	srv, byDB, err := queryDBConnections(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	if srv.Max != 100 || srv.Reserved != 3 || srv.Used != 28 {
		t.Fatalf("unexpected server counts: %+v", srv)
	}
	if len(byDB) != 2 || byDB[0].Database != "miner" || byDB[0].IdleInTxn != 1 || byDB[0].OtherStates != 0 {
		t.Fatalf("unexpected per-database counts: %+v", byDB)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestCollectPoolStatsSkipsNilAndDuplicates(t *testing.T) {
	db, _, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(30)

	pools := collectPoolStats(map[string]*sql.DB{"project": db, "shared": db, "autotester": nil},
		[]string{"project", "shared", "autotester"})
	if len(pools) != 1 || pools[0].Name != "project" || pools[0].MaxOpen != 30 {
		t.Fatalf("unexpected pools: %+v", pools)
	}
}

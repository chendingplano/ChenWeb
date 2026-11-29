package processhealth

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/lib/pq"
)

func TestClassifyDatabaseError(t *testing.T) {
	full := sql.DBStats{MaxOpenConnections: 10, InUse: 10}
	idle := sql.DBStats{MaxOpenConnections: 10, InUse: 1}
	tests := []struct {
		name      string
		err       error
		stats     sql.DBStats
		cause     string
		temporary bool
	}{
		{"timeout while every connection is in use", context.DeadlineExceeded, full, DBCausePoolExhausted, true},
		{"timeout with free connections", context.DeadlineExceeded, idle, DBCauseUnreachable, true},
		{"server starting up", &pq.Error{Code: "57P03"}, idle, DBCauseStartingUp, true},
		{"server limit reached", &pq.Error{Code: "53300"}, idle, DBCauseTooManyConnections, true},
		{"connection class", &pq.Error{Code: "08006"}, idle, DBCauseUnreachable, true},
		{"wrong password", &pq.Error{Code: "28P01"}, idle, DBCauseCredentials, false},
		{"missing database", &pq.Error{Code: "3D000"}, idle, DBCauseCredentials, false},
		{"connection closed", io.EOF, idle, DBCauseUnreachable, true},
		{"unrecognised", errors.New("something else"), idle, DBCauseUnknown, false},
	}
	for _, tc := range tests {
		cause, temp := ClassifyDatabaseError(tc.err, tc.stats)
		if cause != tc.cause || temp != tc.temporary {
			t.Errorf("%s: got (%s, %v), want (%s, %v)", tc.name, cause, temp, tc.cause, tc.temporary)
		}
	}
}

// The 2026-11-28 incident: the monitor restarted the processor because a ping could not get
// a connection from a pool of 10. A busy pool must not ask for a restart.
func TestDBCheckBusyPoolDoesNotRestartThenRecovers(t *testing.T) {
	db, mock, err := sqlmock.New(sqlmock.MonitorPingsOption(true))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	held, err := db.Conn(context.Background()) // the whole pool is now in use
	if err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	var unavailable, recovered int
	var lasted time.Duration
	c := &DBCheck{DB: db, RestartAfter: 5 * time.Minute, Now: func() time.Time { return now },
		OnUnavailable: func(o DBOutage) {
			unavailable++
			if o.Cause != DBCausePoolExhausted || !o.Temporary || o.Pool.InUse != 1 {
				t.Errorf("outage = %+v", o)
			}
		},
		OnRecovered: func(_ DBOutage, d time.Duration) { recovered++; lasted = d },
	}
	check := func() *Issue {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
		defer cancel()
		return c.Check(ctx)
	}

	issue := check()
	if issue == nil || issue.Reason != "database_unavailable" || issue.Recovery != None {
		t.Fatalf("busy pool: issue = %+v, want database_unavailable with no restart", issue)
	}
	now = now.Add(2 * time.Minute)
	if issue = check(); issue == nil || issue.Recovery != None {
		t.Fatalf("still busy after 2 minutes: %+v", issue)
	}
	if unavailable != 1 {
		t.Fatalf("OnUnavailable ran %d times, want once per outage", unavailable)
	}

	now = now.Add(4 * time.Minute) // 6 minutes in: no longer a passing condition
	if issue = check(); issue == nil || issue.Recovery != Restart {
		t.Fatalf("after RestartAfter: %+v, want restart", issue)
	}

	_ = held.Close() // the pool frees up
	mock.ExpectPing()
	if issue = check(); issue != nil {
		t.Fatalf("recovered: issue = %+v, want none", issue)
	}
	if recovered != 1 || lasted != 6*time.Minute {
		t.Fatalf("OnRecovered ran %d times, lasted %v; want once, 6m", recovered, lasted)
	}
}

func TestDBCheckPermanentCausesAndNilHandle(t *testing.T) {
	db, mock, _ := sqlmock.New(sqlmock.MonitorPingsOption(true))
	defer db.Close()
	mock.ExpectPing().WillReturnError(&pq.Error{Code: "28P01"})
	if i := (&DBCheck{DB: db}).Check(context.Background()); i == nil || i.Recovery != OperatorAction {
		t.Fatalf("rejected credentials: %+v, want operator action (a restart cannot fix it)", i)
	}
	mock.ExpectPing().WillReturnError(errors.New("novel failure"))
	if i := (&DBCheck{DB: db}).Check(context.Background()); i == nil || i.Recovery != Restart {
		t.Fatalf("unrecognised failure: %+v, want the old restart behavior", i)
	}
	if i := (&DBCheck{}).Check(context.Background()); i == nil || i.Recovery != Restart {
		t.Fatalf("nil handle: %+v", i)
	}
}

func TestDBCheckServerStartingUpWaitsWithoutRestart(t *testing.T) {
	db, mock, _ := sqlmock.New(sqlmock.MonitorPingsOption(true))
	defer db.Close()
	mock.ExpectPing().WillReturnError(&pq.Error{Code: "57P03"})
	if i := (&DBCheck{DB: db}).Check(context.Background()); i == nil || i.Recovery != None {
		t.Fatalf("server starting: %+v, want no restart", i)
	}
}

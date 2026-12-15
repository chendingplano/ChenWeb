package backuphealth

import (
	"context"
	"database/sql"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/chendingplano/shared/go/api/pgbackup"
)

var now = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

func failedReport(since time.Time) pgbackup.HealthReport {
	return pgbackup.HealthReport{Health: pgbackup.Health{Level: pgbackup.HealthFailed, Problems: []pgbackup.Problem{
		{Code: "wal_remote_failing", Level: pgbackup.HealthFailed, Since: since, Message: "Change files have not reached the remote backup server."},
		{Code: "local_disk_low", Level: pgbackup.HealthWarning, Since: now, Message: "Disk is low."},
	}}}
}

func resetLogState() {
	lastLoggedF, lastLoggedW = time.Time{}, time.Time{}
}

func TestDeliverFailedWritesOneAlarmPerEpisode(t *testing.T) {
	resetLogState()
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	since := now.Add(-40 * time.Minute)
	scope := "db-backup/" + since.Format(time.RFC3339)

	mock.ExpectExec(regexp.QuoteMeta("UPDATE alarms_errors")).WithArgs(now, scope).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO alarms_errors")).
		WithArgs(sqlmock.AnyArg(), scope, since, now).WillReturnResult(sqlmock.NewResult(1, 1))

	if err := Deliver(context.Background(), db, nil, failedReport(since), now); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestAlarmMessageListsOnlyFailures(t *testing.T) {
	msg := alarmMessage(failedReport(now).Health)
	if !strings.Contains(msg, "remote backup server") || strings.Contains(msg, "Disk is low") {
		t.Fatalf("message should list failed problems only: %s", msg)
	}
}

func TestDeliverRecoveryClosesAlarms(t *testing.T) {
	resetLogState()
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectExec(regexp.QuoteMeta("UPDATE alarms_errors")).WithArgs(now).WillReturnResult(sqlmock.NewResult(0, 1))

	ok := pgbackup.HealthReport{Health: pgbackup.Health{Level: pgbackup.HealthOK}}
	if err := Deliver(context.Background(), db, nil, ok, now); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestCurrentCaches(t *testing.T) {
	calls := 0
	checkHealth = func(context.Context, *sql.DB, time.Time) pgbackup.HealthReport {
		calls++
		return pgbackup.HealthReport{Health: pgbackup.Health{Level: pgbackup.HealthOK}}
	}
	t.Cleanup(func() { checkHealth = pgbackup.CheckHealth; nowFn = time.Now; cached = nil })
	at := now
	nowFn = func() time.Time { return at }
	cached = nil

	Current(context.Background(), nil)
	Current(context.Background(), nil)
	at = at.Add(cacheFor + time.Second)
	Current(context.Background(), nil)
	if calls != 2 {
		t.Fatalf("want 2 evaluations (one cached), got %d", calls)
	}
}

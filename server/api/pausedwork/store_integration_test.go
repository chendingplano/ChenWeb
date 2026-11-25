package pausedwork

import (
	"context"
	"database/sql"
	"errors"
	_ "github.com/lib/pq"
	"os"
	"strings"
	"testing"
	"time"
)

func TestQueueOnPostgres(t *testing.T) {
	if os.Getenv("PAUSED_WORK_TEST_DB") != "1" {
		t.Skip("set PAUSED_WORK_TEST_DB=1 against a disposable database")
	}
	db, err := sql.Open("postgres", "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	lock, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if _, err = lock.ExecContext(ctx, `SELECT pg_advisory_lock(2026112504)`); err != nil {
		t.Fatal(err)
	}
	defer lock.ExecContext(ctx, `SELECT pg_advisory_unlock(2026112504)`)
	migration, err := os.ReadFile("../../../project_migrations/20261125000001_create_paused_work_queue.sql")
	if err != nil {
		t.Fatal(err)
	}
	up := strings.Split(string(migration), "-- +goose Down")[0]
	if _, err = db.ExecContext(ctx, "CREATE SCHEMA IF NOT EXISTS kb; "+up); err != nil {
		t.Fatal(err)
	}
	if err = SetPaused(ctx, db, "doc-processor", true); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		saved, err := SaveIfPaused(ctx, db, "doc-processor", "stream", 7, "topic", []byte("payload"))
		if err != nil || !saved {
			t.Fatalf("save %v %v", saved, err)
		}
	}
	var n int
	if err = db.QueryRowContext(ctx, "SELECT count(*) FROM kb.paused_work_requests").Scan(&n); err != nil || n != 1 {
		t.Fatalf("dedup count %d: %v", n, err)
	}
	if got, err := ReplayOne(ctx, db, "doc-processor", func(string, []byte) error { t.Fatal("published while paused"); return nil }); err != nil || got {
		t.Fatalf("paused replay %v %v", got, err)
	}
	if err = SetPaused(ctx, db, "doc-processor", false); err != nil {
		t.Fatal(err)
	}
	if _, err = ReplayOne(ctx, db, "doc-processor", func(string, []byte) error { return errors.New("broker down") }); err == nil {
		t.Fatal("missing publish error")
	}
	started := make(chan struct{})
	release := make(chan struct{})
	finished := make(chan error, 1)
	go func() {
		_, err := ReplayOne(ctx, db, "doc-processor", func(subject string, payload []byte) error { close(started); <-release; return nil })
		finished <- err
	}()
	<-started
	changed := make(chan error, 1)
	go func() { changed <- SetPaused(ctx, db, "doc-processor", true) }()
	select {
	case <-changed:
		t.Fatal("pause bypassed replay lock")
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	if err = <-finished; err != nil {
		t.Fatal(err)
	}
	if err = <-changed; err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRowContext(ctx, "SELECT count(*) FROM kb.paused_work_requests").Scan(&n); err != nil || n != 0 {
		t.Fatalf("remaining %d: %v", n, err)
	}
}

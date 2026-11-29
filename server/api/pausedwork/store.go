// Package pausedwork stores deliveries while a worker is paused.
package pausedwork

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// ReplayTimeout is the time one replay attempt gets to wait for a database
// connection, take the lock, publish and delete. The 5 seconds it had before ran out
// when the connection pool was busy after a restart (ChenWeb#13).
const ReplayTimeout = 60 * time.Second

// SaveIfPaused serializes with state changes so a delivery cannot be missed by resume.
func SaveIfPaused(ctx context.Context, db *sql.DB, service, stream string, sequence uint64, subject string, payload []byte) (bool, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var paused bool
	if err = tx.QueryRowContext(ctx, `SELECT paused FROM kb.paused_work_services WHERE service=$1 FOR UPDATE`, service).Scan(&paused); err != nil {
		return false, err
	}
	if paused {
		_, err = tx.ExecContext(ctx, `INSERT INTO kb.paused_work_requests (service,stream,stream_sequence,subject,payload) VALUES ($1,$2,$3,$4,$5) ON CONFLICT (service,stream,stream_sequence) DO NOTHING`, service, stream, sequence, subject, payload)
		if err != nil {
			return false, err
		}
	}
	if err = tx.Commit(); err != nil {
		return false, err
	}
	return paused, nil
}

// SetPaused also serializes against delivery saves and replay.
func SetPaused(ctx context.Context, db *sql.DB, service string, paused bool) error {
	result, err := db.ExecContext(ctx, `UPDATE kb.paused_work_services SET paused=$2 WHERE service=$1`, service, paused)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return fmt.Errorf("unknown service %q", service)
	}
	return nil
}

// ReplayOne holds the service lock until the broker confirms the publication and
// the saved request is deleted. Publication may be repeated after a crash.
func ReplayOne(ctx context.Context, db *sql.DB, service string, publish func(string, []byte) error) (bool, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("waiting for a database connection to start the replay: %w", err)
	}
	defer tx.Rollback()
	var paused bool
	if err = tx.QueryRowContext(ctx, `SELECT paused FROM kb.paused_work_services WHERE service=$1 FOR UPDATE`, service).Scan(&paused); err != nil {
		return false, fmt.Errorf("locking the %q service row: %w", service, err)
	}
	if paused {
		return false, tx.Commit()
	}
	var id int64
	var subject string
	var payload []byte
	err = tx.QueryRowContext(ctx, `SELECT id, subject, payload FROM kb.paused_work_requests WHERE service=$1 ORDER BY id LIMIT 1 FOR UPDATE`, service).Scan(&id, &subject, &payload)
	if err == sql.ErrNoRows {
		return false, tx.Commit()
	}
	if err != nil {
		return false, fmt.Errorf("reading the oldest saved request: %w", err)
	}
	if err = publish(subject, payload); err != nil {
		return false, fmt.Errorf("publishing saved request %d to NATS: %w", id, err)
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM kb.paused_work_requests WHERE id=$1`, id); err != nil {
		return false, fmt.Errorf("deleting replayed request %d: %w", id, err)
	}
	if err = tx.Commit(); err != nil {
		return false, fmt.Errorf("committing replay of request %d: %w", id, err)
	}
	return true, nil
}

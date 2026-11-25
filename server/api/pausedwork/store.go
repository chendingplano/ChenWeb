// Package pausedwork stores deliveries while a worker is paused.
package pausedwork

import (
	"context"
	"database/sql"
	"fmt"
)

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
		return false, err
	}
	defer tx.Rollback()
	var paused bool
	if err = tx.QueryRowContext(ctx, `SELECT paused FROM kb.paused_work_services WHERE service=$1 FOR UPDATE`, service).Scan(&paused); err != nil {
		return false, err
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
		return false, err
	}
	if err = publish(subject, payload); err != nil {
		return false, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM kb.paused_work_requests WHERE id=$1`, id); err != nil {
		return false, err
	}
	if err = tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

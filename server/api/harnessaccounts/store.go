package harnessaccounts

import (
	"context"
	"database/sql"
	"errors"
)

// PGStore keeps modes and credentials in kb.assistant_account_modes and kb.assistant_credentials.
type PGStore struct{ DB func() *sql.DB }

func (s *PGStore) db() (*sql.DB, error) {
	if db := s.DB(); db != nil {
		return db, nil
	}
	return nil, errors.New("database unavailable (MID-20261201-16)")
}

func (s *PGStore) Mode(ctx context.Context, user, assistant string) (string, error) {
	db, err := s.db()
	if err != nil {
		return "", err
	}
	var mode string
	err = db.QueryRowContext(ctx, `SELECT mode FROM kb.assistant_account_modes WHERE user_id=$1 AND assistant=$2`, user, assistant).Scan(&mode)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return mode, err
}

func (s *PGStore) SetMode(ctx context.Context, user, assistant, mode string) error {
	db, err := s.db()
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `INSERT INTO kb.assistant_account_modes (user_id, assistant, mode) VALUES ($1,$2,$3)
 ON CONFLICT (user_id, assistant) DO UPDATE SET mode=EXCLUDED.mode, updated_at=NOW()`, user, assistant, mode)
	return err
}

func (s *PGStore) Credentials(ctx context.Context, user, assistant string) ([]Credential, error) {
	db, err := s.db()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT credential_kind, last_four, encrypted_value, updated_at FROM kb.assistant_credentials WHERE user_id=$1 AND assistant=$2`, user, assistant)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Credential
	for rows.Next() {
		var c Credential
		if err := rows.Scan(&c.Kind, &c.LastFour, &c.Encrypted, &c.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *PGStore) SetCredential(ctx context.Context, user, assistant string, c Credential) error {
	db, err := s.db()
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `INSERT INTO kb.assistant_credentials (user_id, assistant, credential_kind, encrypted_value, last_four) VALUES ($1,$2,$3,$4,$5)
 ON CONFLICT (user_id, assistant, credential_kind) DO UPDATE SET encrypted_value=EXCLUDED.encrypted_value, last_four=EXCLUDED.last_four, updated_at=NOW()`,
		user, assistant, c.Kind, c.Encrypted, c.LastFour)
	return err
}

func (s *PGStore) DeleteCredential(ctx context.Context, user, assistant, kind string) (bool, error) {
	db, err := s.db()
	if err != nil {
		return false, err
	}
	res, err := db.ExecContext(ctx, `DELETE FROM kb.assistant_credentials WHERE user_id=$1 AND assistant=$2 AND credential_kind=$3`, user, assistant, kind)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

package harnessspending

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Scopes of a limit: the shared key's limit for a user (set by an administrator) and a user's own.
const (
	ScopeShared = "shared"
	ScopeOwn    = "own"
)

// Modes and credential kinds of an account, as the account service names them.
const (
	ModeSystem       = "system"
	ModeOwn          = "own"
	KindSubscription = "subscription"
	KindAPIKey       = "api_key"
)

// Turn is one finished assistant turn.
type Turn struct {
	User, Assistant, Model, SessionID, Status string
	AccountMode, CredentialKind               string
	Usage                                     Usage
	CostUSD                                   float64
	CostSource                                string
	EndedAt                                   time.Time
}

// SpendRow is the cost of one turn at the time it ended.
type SpendRow struct {
	At       time.Time
	CostUSD  float64
	Unpriced bool
}

// Limit is a pair of dollar limits; nil means no value for that window.
type Limit struct {
	FiveHourUSD *float64 `json:"five_hour_usd"`
	WeeklyUSD   *float64 `json:"weekly_usd"`
}

// UserTotal is one user's spending in the two windows for one account mode.
type UserTotal struct {
	User         string
	Mode         string
	FiveHourUSD  float64
	WeeklyUSD    float64
	UnpricedWeek int
}

// UserLimit is a stored limit with who set it.
type UserLimit struct {
	User      string
	Scope     string
	Assistant string
	Limit
	UpdatedBy string
	UpdatedAt time.Time
}

// Store keeps turns and limits.
type Store interface {
	RecordTurn(ctx context.Context, t Turn) error
	// Rows lists a user's turns on an account mode (and optional assistant) that ended at or after since, oldest first.
	Rows(ctx context.Context, user, mode, assistant string, since time.Time) ([]SpendRow, error)
	// Limit is a user's stored limit for a scope (and assistant when scope is own), or nil.
	Limit(ctx context.Context, user, scope, assistant string) (*Limit, error)
	SetLimit(ctx context.Context, user, scope, assistant string, l Limit, by string) error
	// DeleteLimit removes a user's stored limit for a scope (and assistant when scope is own).
	DeleteLimit(ctx context.Context, user, scope, assistant string) error
	// Default is the shared key's default limit, or nil.
	Default(ctx context.Context) (*Limit, error)
	SetDefault(ctx context.Context, l Limit, by string) error
	// Totals sums every user's spending since the later of the two times, by account mode.
	Totals(ctx context.Context, fiveHourSince, weeklySince time.Time) ([]UserTotal, error)
	// Limits lists every stored user limit.
	Limits(ctx context.Context) ([]UserLimit, error)
}

// PGStore keeps them in kb.assistant_turns, kb.assistant_limits and kb.assistant_limit_defaults.
type PGStore struct{ DB func() *sql.DB }

func (s *PGStore) db() (*sql.DB, error) {
	if db := s.DB(); db != nil {
		return db, nil
	}
	return nil, errors.New("database unavailable (MID-20261201-89)")
}

func (s *PGStore) RecordTurn(ctx context.Context, t Turn) error {
	db, err := s.db()
	if err != nil {
		return err
	}
	var kind any
	if t.CredentialKind != "" {
		kind = t.CredentialKind
	}
	_, err = db.ExecContext(ctx, `INSERT INTO kb.assistant_turns
 (user_id, assistant, model, account_mode, credential_kind, session_id, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, cost_usd, cost_source, status, ended_at)
 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`,
		t.User, t.Assistant, t.Model, t.AccountMode, kind, t.SessionID, t.Usage.Input, t.Usage.Output, t.Usage.CacheRead, t.Usage.CacheWrite, t.CostUSD, t.CostSource, t.Status, t.EndedAt)
	return err
}

func (s *PGStore) Rows(ctx context.Context, user, mode, assistant string, since time.Time) ([]SpendRow, error) {
	db, err := s.db()
	if err != nil {
		return nil, err
	}
	query := `SELECT ended_at, cost_usd::float8, cost_source = 'unpriced' FROM kb.assistant_turns
 WHERE user_id=$1 AND account_mode=$2 AND ended_at >= $3`
	args := []any{user, mode, since}
	if mode == ModeOwn {
		query += ` AND credential_kind IS DISTINCT FROM 'subscription'`
	}
	if assistant != "" {
		query += ` AND assistant=$4`
		args = append(args, assistant)
	}
	query += ` ORDER BY ended_at`
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SpendRow
	for rows.Next() {
		var r SpendRow
		if err := rows.Scan(&r.At, &r.CostUSD, &r.Unpriced); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func scanLimit(row *sql.Row) (*Limit, error) {
	var five, week sql.NullFloat64
	if err := row.Scan(&five, &week); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	l := &Limit{}
	if five.Valid {
		l.FiveHourUSD = &five.Float64
	}
	if week.Valid {
		l.WeeklyUSD = &week.Float64
	}
	return l, nil
}

func (s *PGStore) Limit(ctx context.Context, user, scope, assistant string) (*Limit, error) {
	db, err := s.db()
	if err != nil {
		return nil, err
	}
	return scanLimit(db.QueryRowContext(ctx, `SELECT five_hour_usd::float8, weekly_usd::float8 FROM kb.assistant_limits WHERE user_id=$1 AND scope=$2 AND assistant=$3`, user, scope, assistant))
}

func (s *PGStore) SetLimit(ctx context.Context, user, scope, assistant string, l Limit, by string) error {
	db, err := s.db()
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `INSERT INTO kb.assistant_limits (user_id, scope, assistant, five_hour_usd, weekly_usd, updated_by) VALUES ($1,$2,$3,$4,$5,$6)
 ON CONFLICT (user_id, scope, assistant) DO UPDATE SET five_hour_usd=EXCLUDED.five_hour_usd, weekly_usd=EXCLUDED.weekly_usd, updated_by=EXCLUDED.updated_by, updated_at=NOW()`,
		user, scope, assistant, l.FiveHourUSD, l.WeeklyUSD, by)
	return err
}

func (s *PGStore) DeleteLimit(ctx context.Context, user, scope, assistant string) error {
	db, err := s.db()
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `DELETE FROM kb.assistant_limits WHERE user_id=$1 AND scope=$2 AND assistant=$3`, user, scope, assistant)
	return err
}

func (s *PGStore) Default(ctx context.Context) (*Limit, error) {
	db, err := s.db()
	if err != nil {
		return nil, err
	}
	return scanLimit(db.QueryRowContext(ctx, `SELECT five_hour_usd::float8, weekly_usd::float8 FROM kb.assistant_limit_defaults WHERE scope='shared'`))
}

func (s *PGStore) SetDefault(ctx context.Context, l Limit, by string) error {
	db, err := s.db()
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `INSERT INTO kb.assistant_limit_defaults (scope, five_hour_usd, weekly_usd, updated_by) VALUES ('shared',$1,$2,$3)
 ON CONFLICT (scope) DO UPDATE SET five_hour_usd=EXCLUDED.five_hour_usd, weekly_usd=EXCLUDED.weekly_usd, updated_by=EXCLUDED.updated_by, updated_at=NOW()`,
		l.FiveHourUSD, l.WeeklyUSD, by)
	return err
}

func (s *PGStore) Totals(ctx context.Context, fiveHourSince, weeklySince time.Time) ([]UserTotal, error) {
	db, err := s.db()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT user_id, account_mode,
  COALESCE(SUM(cost_usd) FILTER (WHERE ended_at >= $1), 0)::float8,
  COALESCE(SUM(cost_usd), 0)::float8,
  COUNT(*) FILTER (WHERE cost_source = 'unpriced')
 FROM kb.assistant_turns
 WHERE ended_at >= $2 AND (account_mode != 'own' OR credential_kind IS DISTINCT FROM 'subscription')
 GROUP BY user_id, account_mode`, fiveHourSince, weeklySince)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UserTotal
	for rows.Next() {
		var t UserTotal
		if err := rows.Scan(&t.User, &t.Mode, &t.FiveHourUSD, &t.WeeklyUSD, &t.UnpricedWeek); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *PGStore) Limits(ctx context.Context) ([]UserLimit, error) {
	db, err := s.db()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT user_id, scope, assistant, five_hour_usd::float8, weekly_usd::float8, updated_by, updated_at FROM kb.assistant_limits`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UserLimit
	for rows.Next() {
		var l UserLimit
		var five, week sql.NullFloat64
		if err := rows.Scan(&l.User, &l.Scope, &l.Assistant, &five, &week, &l.UpdatedBy, &l.UpdatedAt); err != nil {
			return nil, err
		}
		if five.Valid {
			l.FiveHourUSD = &five.Float64
		}
		if week.Valid {
			l.WeeklyUSD = &week.Float64
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

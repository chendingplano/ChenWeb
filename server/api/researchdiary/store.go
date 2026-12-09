// Package researchdiary provides storage and HTTP handlers for research diaries
// backed by the research.research_diaries PostgreSQL table.
package researchdiary

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// ErrNotFound is returned when a diary entry does not exist.
var ErrNotFound = errors.New("research diary not found")

// ResearchDiary represents a row in research.research_diaries.
type ResearchDiary struct {
	ID        int64     `json:"id"`
	UserID    string    `json:"user_id"`
	UserName  string    `json:"user_name"`
	Title     string    `json:"title"`
	Summary   string    `json:"summary"`
	Keywords  []string  `json:"keywords"`
	Content   string    `json:"content"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// DiaryInput holds validated fields for creating or updating a diary.
type DiaryInput struct {
	Title    string   `json:"title"`
	Summary  string   `json:"summary"`
	Keywords []string `json:"keywords"`
	Content  string   `json:"content"`
}

func normalizeKeywords(keywords []string) []string {
	if len(keywords) == 0 {
		return []string{}
	}
	seen := make(map[string]struct{}, len(keywords))
	out := make([]string, 0, len(keywords))
	for _, kw := range keywords {
		trimmed := strings.TrimSpace(kw)
		if trimmed == "" {
			continue
		}
		key := strings.ToLower(trimmed)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, trimmed)
	}
	return out
}

func scanDiary(scanner interface{ Scan(dest ...any) error }) (*ResearchDiary, error) {
	var d ResearchDiary
	var kwRaw []byte
	if err := scanner.Scan(
		&d.ID,
		&d.UserID,
		&d.Title,
		&d.Summary,
		&kwRaw,
		&d.Content,
		&d.CreatedAt,
		&d.UpdatedAt,
	); err != nil {
		return nil, err
	}
	if len(kwRaw) > 0 {
		if err := json.Unmarshal(kwRaw, &d.Keywords); err != nil {
			return nil, err
		}
	}
	if d.Keywords == nil {
		d.Keywords = []string{}
	}
	return &d, nil
}

// List returns research diaries ordered by updated_at DESC, filtered by query if non-empty.
func List(ctx context.Context, db *sql.DB, query string) ([]ResearchDiary, error) {
	q := strings.TrimSpace(query)
	var rows *sql.Rows
	var err error

	if q == "" {
		rows, err = db.QueryContext(ctx, `
			SELECT id, user_id, title, summary, keywords, content, created_at, updated_at
			FROM research.research_diaries
			ORDER BY updated_at DESC, id DESC
		`)
	} else {
		pattern := "%" + q + "%"
		rows, err = db.QueryContext(ctx, `
			SELECT id, user_id, title, summary, keywords, content, created_at, updated_at
			FROM research.research_diaries
			WHERE title ILIKE $1
			   OR summary ILIKE $1
			   OR content ILIKE $1
			   OR user_id ILIKE $1
			   OR keywords::text ILIKE $1
			ORDER BY updated_at DESC, id DESC
		`, pattern)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	diaries := []ResearchDiary{}
	for rows.Next() {
		d, err := scanDiary(rows)
		if err != nil {
			return nil, err
		}
		diaries = append(diaries, *d)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return diaries, nil
}

// Get fetches a single research diary by ID.
func Get(ctx context.Context, db *sql.DB, id int64) (*ResearchDiary, error) {
	row := db.QueryRowContext(ctx, `
		SELECT id, user_id, title, summary, keywords, content, created_at, updated_at
		FROM research.research_diaries
		WHERE id = $1
	`, id)
	d, err := scanDiary(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return d, err
}

// Create inserts a new research diary and returns the stored row.
func Create(ctx context.Context, db *sql.DB, userID string, input DiaryInput) (*ResearchDiary, error) {
	kwBytes, err := json.Marshal(normalizeKeywords(input.Keywords))
	if err != nil {
		return nil, err
	}
	row := db.QueryRowContext(ctx, `
		INSERT INTO research.research_diaries (user_id, title, summary, keywords, content)
		VALUES ($1, $2, $3, $4::jsonb, $5)
		RETURNING id, user_id, title, summary, keywords, content, created_at, updated_at
	`, userID, strings.TrimSpace(input.Title), strings.TrimSpace(input.Summary), string(kwBytes), input.Content)
	return scanDiary(row)
}

// Update modifies an existing research diary and returns the updated row.
func Update(ctx context.Context, db *sql.DB, id int64, input DiaryInput) (*ResearchDiary, error) {
	kwBytes, err := json.Marshal(normalizeKeywords(input.Keywords))
	if err != nil {
		return nil, err
	}
	row := db.QueryRowContext(ctx, `
		UPDATE research.research_diaries
		SET title = $2,
		    summary = $3,
		    keywords = $4::jsonb,
		    content = $5,
		    updated_at = NOW()
		WHERE id = $1
		RETURNING id, user_id, title, summary, keywords, content, created_at, updated_at
	`, id, strings.TrimSpace(input.Title), strings.TrimSpace(input.Summary), string(kwBytes), input.Content)
	d, err := scanDiary(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return d, err
}

// Delete removes a research diary by ID.
func Delete(ctx context.Context, db *sql.DB, id int64) error {
	res, err := db.ExecContext(ctx, `
		DELETE FROM research.research_diaries
		WHERE id = $1
	`, id)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

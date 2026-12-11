// Package researchdiary provides storage and HTTP handlers for research diaries
// backed by the research.research_diaries PostgreSQL table.
package researchdiary

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ErrNotFound is returned when a diary entry does not exist.
var ErrNotFound = errors.New("research diary not found")

// ErrDuplicateDocumentID is returned when a document_id already exists.
var ErrDuplicateDocumentID = errors.New("document_id already exists")

// ErrDuplicateOption is returned when a type or action code already exists.
var ErrDuplicateOption = errors.New("option code already exists")

var (
	validCodePattern  = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	validDatePattern  = regexp.MustCompile(`^[0-9]{8}$`)
	validDocIDPattern = regexp.MustCompile(`^[0-9]{8}-[0-9]{2,}-[a-z0-9][a-z0-9_-]{0,63}$`)
)

// ResearchDiary represents a row in research.research_diaries.
type ResearchDiary struct {
	ID          int64     `json:"id"`
	UserID      string    `json:"user_id"`
	UserName    string    `json:"user_name"`
	Title       string    `json:"title"`
	Summary     string    `json:"summary"`
	Keywords    []string  `json:"keywords"`
	Content     string    `json:"content"`
	DiaryType   string    `json:"diary_type"`
	Action      string    `json:"action"`
	DocumentID  string    `json:"document_id"`
	HasAutosave bool      `json:"has_autosave"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// DiaryInput holds validated fields for creating or updating a diary.
type DiaryInput struct {
	Title      string   `json:"title"`
	Summary    string   `json:"summary"`
	Keywords   []string `json:"keywords"`
	Content    string   `json:"content"`
	DiaryType  string   `json:"diary_type"`
	Action     string   `json:"action"`
	DocumentID string   `json:"document_id"`
}

// DiaryOption represents a row in research.diary_types or research.diary_actions.
type DiaryOption struct {
	Code      string `json:"code"`
	Label     string `json:"label"`
	SortOrder int    `json:"sort_order"`
}

// NextDocumentIDResult holds the components and assembled value for the next unused document ID.
type NextDocumentIDResult struct {
	Date       string `json:"date"`
	Seq        string `json:"seq"`
	TypeCode   string `json:"type_code"`
	DocumentID string `json:"document_id"`
}

// NormalizeCode converts a user-entered code or label into a clean slug.
func NormalizeCode(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	prevDash := false
	for _, r := range s {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_':
			b.WriteRune(r)
			prevDash = false
		case r == '-' || r == ' ' || r == '/':
			if !prevDash && b.Len() > 0 {
				b.WriteByte('-')
				prevDash = true
			}
		}
	}
	return strings.Trim(b.String(), "-")
}

func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "duplicate key") || strings.Contains(msg, "unique constraint") || strings.Contains(msg, "23505")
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

func normalizeDiaryType(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "diary"
	}
	return s
}

func normalizeAction(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "none"
	}
	return s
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
		&d.DiaryType,
		&d.Action,
		&d.DocumentID,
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
			SELECT id, user_id, title, summary, keywords, content, diary_type, action, document_id, created_at, updated_at
			FROM research.research_diaries
			ORDER BY updated_at DESC, id DESC
		`)
	} else {
		pattern := "%" + q + "%"
		rows, err = db.QueryContext(ctx, `
			SELECT id, user_id, title, summary, keywords, content, diary_type, action, document_id, created_at, updated_at
			FROM research.research_diaries
			WHERE title ILIKE $1
			   OR summary ILIKE $1
			   OR content ILIKE $1
			   OR user_id ILIKE $1
			   OR keywords::text ILIKE $1
			   OR diary_type ILIKE $1
			   OR action ILIKE $1
			   OR document_id ILIKE $1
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
		SELECT id, user_id, title, summary, keywords, content, diary_type, action, document_id, created_at, updated_at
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
	diaryType := normalizeDiaryType(input.DiaryType)
	action := normalizeAction(input.Action)
	docID := strings.TrimSpace(input.DocumentID)

	row := db.QueryRowContext(ctx, `
		INSERT INTO research.research_diaries (user_id, title, summary, keywords, content, diary_type, action, document_id)
		VALUES ($1, $2, $3, $4::jsonb, $5, $6, $7, $8)
		RETURNING id, user_id, title, summary, keywords, content, diary_type, action, document_id, created_at, updated_at
	`, userID, strings.TrimSpace(input.Title), strings.TrimSpace(input.Summary), string(kwBytes), input.Content, diaryType, action, docID)
	d, err := scanDiary(row)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, ErrDuplicateDocumentID
		}
		return nil, err
	}
	return d, nil
}

// Update modifies an existing research diary and returns the updated row.
func Update(ctx context.Context, db *sql.DB, id int64, input DiaryInput) (*ResearchDiary, error) {
	kwBytes, err := json.Marshal(normalizeKeywords(input.Keywords))
	if err != nil {
		return nil, err
	}
	diaryType := normalizeDiaryType(input.DiaryType)
	action := normalizeAction(input.Action)
	docID := strings.TrimSpace(input.DocumentID)

	row := db.QueryRowContext(ctx, `
		UPDATE research.research_diaries
		SET title = $2,
		    summary = $3,
		    keywords = $4::jsonb,
		    content = $5,
		    diary_type = $6,
		    action = $7,
		    document_id = $8,
		    updated_at = NOW()
		WHERE id = $1
		RETURNING id, user_id, title, summary, keywords, content, diary_type, action, document_id, created_at, updated_at
	`, id, strings.TrimSpace(input.Title), strings.TrimSpace(input.Summary), string(kwBytes), input.Content, diaryType, action, docID)
	d, err := scanDiary(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		if isUniqueViolation(err) {
			return nil, ErrDuplicateDocumentID
		}
		return nil, err
	}
	return d, nil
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

// ListTypes returns all diary type options ordered by sort_order, then label.
func ListTypes(ctx context.Context, db *sql.DB) ([]DiaryOption, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT code, label, sort_order
		FROM research.diary_types
		ORDER BY sort_order ASC, label ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []DiaryOption{}
	for rows.Next() {
		var opt DiaryOption
		if err := rows.Scan(&opt.Code, &opt.Label, &opt.SortOrder); err != nil {
			return nil, err
		}
		out = append(out, opt)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// CreateType inserts a new diary type option.
func CreateType(ctx context.Context, db *sql.DB, code, label string) (*DiaryOption, error) {
	row := db.QueryRowContext(ctx, `
		INSERT INTO research.diary_types (code, label, sort_order)
		VALUES ($1, $2, 100)
		RETURNING code, label, sort_order
	`, code, label)
	var opt DiaryOption
	if err := row.Scan(&opt.Code, &opt.Label, &opt.SortOrder); err != nil {
		if isUniqueViolation(err) {
			return nil, ErrDuplicateOption
		}
		return nil, err
	}
	return &opt, nil
}

// ListActions returns all diary action options ordered by sort_order, then label.
func ListActions(ctx context.Context, db *sql.DB) ([]DiaryOption, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT code, label, sort_order
		FROM research.diary_actions
		ORDER BY sort_order ASC, label ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []DiaryOption{}
	for rows.Next() {
		var opt DiaryOption
		if err := rows.Scan(&opt.Code, &opt.Label, &opt.SortOrder); err != nil {
			return nil, err
		}
		out = append(out, opt)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// CreateAction inserts a new diary action option.
func CreateAction(ctx context.Context, db *sql.DB, code, label string) (*DiaryOption, error) {
	row := db.QueryRowContext(ctx, `
		INSERT INTO research.diary_actions (code, label, sort_order)
		VALUES ($1, $2, 100)
		RETURNING code, label, sort_order
	`, code, label)
	var opt DiaryOption
	if err := row.Scan(&opt.Code, &opt.Label, &opt.SortOrder); err != nil {
		if isUniqueViolation(err) {
			return nil, ErrDuplicateOption
		}
		return nil, err
	}
	return &opt, nil
}

// NextDocumentID computes the next unused two-digit sequence number for <date>-<dd>-<typeCode>.
func NextDocumentID(ctx context.Context, db *sql.DB, dateStr, typeCode string, excludeID int64) (*NextDocumentIDResult, error) {
	prefix := dateStr + "-"
	suffix := "-" + typeCode
	likePattern := prefix + "%" + suffix

	rows, err := db.QueryContext(ctx, `
		SELECT document_id
		FROM research.research_diaries
		WHERE document_id LIKE $1
		  AND ($2 = 0 OR id <> $2)
	`, likePattern, excludeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	used := make(map[int]struct{})
	for rows.Next() {
		var docID string
		if err := rows.Scan(&docID); err != nil {
			return nil, err
		}
		if !strings.HasPrefix(docID, prefix) || !strings.HasSuffix(docID, suffix) {
			continue
		}
		mid := docID[len(prefix) : len(docID)-len(suffix)]
		if n, err := strconv.Atoi(mid); err == nil && n > 0 {
			used[n] = struct{}{}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	seq := 1
	for {
		if _, exists := used[seq]; !exists {
			break
		}
		seq++
	}
	seqStr := fmt.Sprintf("%02d", seq)
	return &NextDocumentIDResult{
		Date:       dateStr,
		Seq:        seqStr,
		TypeCode:   typeCode,
		DocumentID: fmt.Sprintf("%s-%s-%s", dateStr, seqStr, typeCode),
	}, nil
}

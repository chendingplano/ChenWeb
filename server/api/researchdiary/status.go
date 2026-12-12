package researchdiary

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

// ErrUnknownStatus is returned when an agent doc refers to a status code that is not in research.agent_doc_statuses.
var ErrUnknownStatus = errors.New("unknown agent doc status")

// statusLocales lists the locales every status must be labelled and described in.
var statusLocales = []string{"en", "zh-cn"}

// DiaryStatus represents a row in research.agent_doc_statuses. Labels and descriptions are keyed by locale.
type DiaryStatus struct {
	Code         string            `json:"code"`
	Labels       map[string]string `json:"labels"`
	Descriptions map[string]string `json:"descriptions"`
	SortOrder    int               `json:"sort_order"`
}

// normalizeStatus trims a status code. An empty value means the document has no status.
func normalizeStatus(raw string) string {
	return strings.TrimSpace(raw)
}

func isForeignKeyViolation(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "foreign key") || strings.Contains(msg, "23503")
}

func scanStatus(scanner interface{ Scan(dest ...any) error }) (*DiaryStatus, error) {
	var s DiaryStatus
	var labelsRaw, descRaw string
	if err := scanner.Scan(&s.Code, &labelsRaw, &descRaw, &s.SortOrder); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(labelsRaw), &s.Labels); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(descRaw), &s.Descriptions); err != nil {
		return nil, err
	}
	if s.Labels == nil {
		s.Labels = map[string]string{}
	}
	if s.Descriptions == nil {
		s.Descriptions = map[string]string{}
	}
	return &s, nil
}

// ListStatuses returns all status options ordered by sort_order, then code.
func ListStatuses(ctx context.Context, db *sql.DB) ([]DiaryStatus, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT code, labels::text, descriptions::text, sort_order
		FROM research.agent_doc_statuses
		ORDER BY sort_order ASC, code ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []DiaryStatus{}
	for rows.Next() {
		s, err := scanStatus(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *s)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// CreateStatus appends a new status option after the existing ones.
func CreateStatus(ctx context.Context, db *sql.DB, code string, labels, descriptions map[string]string) (*DiaryStatus, error) {
	labelsJSON, err := json.Marshal(labels)
	if err != nil {
		return nil, err
	}
	descJSON, err := json.Marshal(descriptions)
	if err != nil {
		return nil, err
	}
	row := db.QueryRowContext(ctx, `
		INSERT INTO research.agent_doc_statuses (code, labels, descriptions, sort_order)
		VALUES ($1, $2::jsonb, $3::jsonb, (SELECT COALESCE(MAX(sort_order), 0) + 1 FROM research.agent_doc_statuses))
		RETURNING code, labels::text, descriptions::text, sort_order
	`, code, string(labelsJSON), string(descJSON))
	s, err := scanStatus(row)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, ErrDuplicateOption
		}
		return nil, err
	}
	return s, nil
}

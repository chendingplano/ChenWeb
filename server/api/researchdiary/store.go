// Package researchdiary provides storage and HTTP handlers for research diaries
// backed by the research.agent_docs PostgreSQL table.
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

	ontologytopics "github.com/chendingplano/deepdoc/server/api/ontology/topics"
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

// DiaryTopic represents a canonical topic linked to an agent doc.
type DiaryTopic struct {
	TermID string `json:"term_id"`
	Label  string `json:"label"`
	Status string `json:"status,omitempty"`
}

// ResearchDiary represents a row in research.agent_docs.
type ResearchDiary struct {
	ID          int64        `json:"id"`
	UserID      string       `json:"user_id"`
	UserName    string       `json:"user_name"`
	Title       string       `json:"title"`
	Summary     string       `json:"summary"`
	Keywords    []string     `json:"keywords"`
	Topics      []DiaryTopic `json:"topics"`
	Content     string       `json:"content"`
	DiaryType   string       `json:"diary_type"`
	Action      string       `json:"action"`
	Status      string       `json:"status"`
	DocumentID  string       `json:"document_id"`
	HasAutosave bool         `json:"has_autosave"`
	CreatedAt   time.Time    `json:"created_at"`
	UpdatedAt   time.Time    `json:"updated_at"`
}

// DiaryInput holds validated fields for creating or updating a diary.
type DiaryInput struct {
	Title      string       `json:"title"`
	Summary    string       `json:"summary"`
	Keywords   []string     `json:"keywords"`
	Topics     []DiaryTopic `json:"topics"`
	Content    string       `json:"content"`
	DiaryType  string       `json:"diary_type"`
	Action     string       `json:"action"`
	Status     string       `json:"status"`
	DocumentID string       `json:"document_id"`
}

// DiaryOption represents a row in research.agent_doc_types or research.agent_doc_actions.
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

func normalizeTopics(topics []DiaryTopic) []DiaryTopic {
	if len(topics) == 0 {
		return []DiaryTopic{}
	}
	seenIDs := make(map[string]struct{}, len(topics))
	seenLabels := make(map[string]struct{}, len(topics))
	out := make([]DiaryTopic, 0, len(topics))
	for _, t := range topics {
		termID := strings.TrimSpace(t.TermID)
		label := strings.TrimSpace(t.Label)
		status := strings.TrimSpace(t.Status)
		if termID == "" && label == "" {
			continue
		}
		if termID != "" {
			if _, ok := seenIDs[termID]; ok {
				continue
			}
			seenIDs[termID] = struct{}{}
		}
		if label != "" {
			labelKey := strings.ToLower(label)
			if termID == "" {
				if _, ok := seenLabels[labelKey]; ok {
					continue
				}
			}
			seenLabels[labelKey] = struct{}{}
		}
		out = append(out, DiaryTopic{
			TermID: termID,
			Label:  label,
			Status: status,
		})
	}
	return out
}

func parseTopicsJSON(raw []byte) ([]DiaryTopic, error) {
	if len(raw) == 0 {
		return []DiaryTopic{}, nil
	}
	var topics []DiaryTopic
	if err := json.Unmarshal(raw, &topics); err == nil {
		return normalizeTopics(topics), nil
	}
	var labels []string
	if err := json.Unmarshal(raw, &labels); err != nil {
		return nil, err
	}
	converted := make([]DiaryTopic, 0, len(labels))
	for _, l := range labels {
		if trimmed := strings.TrimSpace(l); trimmed != "" {
			converted = append(converted, DiaryTopic{Label: trimmed})
		}
	}
	return normalizeTopics(converted), nil
}

func scanDiary(scanner interface{ Scan(dest ...any) error }) (*ResearchDiary, error) {
	var d ResearchDiary
	var kwRaw []byte
	var topicsRaw []byte
	if err := scanner.Scan(
		&d.ID,
		&d.UserID,
		&d.Title,
		&d.Summary,
		&kwRaw,
		&topicsRaw,
		&d.Content,
		&d.DiaryType,
		&d.Action,
		&d.Status,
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
	topics, err := parseTopicsJSON(topicsRaw)
	if err != nil {
		return nil, err
	}
	d.Topics = topics
	return &d, nil
}

// List returns research diaries ordered by updated_at DESC, filtered by query if non-empty.
func List(ctx context.Context, db *sql.DB, query string) ([]ResearchDiary, error) {
	q := strings.TrimSpace(query)
	words := strings.Fields(q)
	var rows *sql.Rows
	var err error

	if len(words) == 0 {
		rows, err = db.QueryContext(ctx, `
			SELECT id, user_id, title, summary, keywords, topics, content, diary_type, action, COALESCE(status, ''), document_id, created_at, updated_at
			FROM research.agent_docs
			ORDER BY updated_at DESC, id DESC
		`)
	} else {
		cols := []string{"title", "summary", "content", "user_id", "keywords::text", "topics::text", "diary_type", "action", "document_id"}
		args := make([]any, len(words))
		for i, w := range words {
			args[i] = "%" + w + "%"
		}
		colClauses := make([]string, len(cols))
		for i, col := range cols {
			wordClauses := make([]string, len(words))
			for j := range words {
				wordClauses[j] = fmt.Sprintf("%s ILIKE $%d", col, j+1)
			}
			colClauses[i] = "(" + strings.Join(wordClauses, " AND ") + ")"
		}
		sqlQuery := `
			SELECT id, user_id, title, summary, keywords, topics, content, diary_type, action, COALESCE(status, ''), document_id, created_at, updated_at
			FROM research.agent_docs
			WHERE ` + strings.Join(colClauses, "\n\t\t\t   OR ") + `
			ORDER BY updated_at DESC, id DESC
		`
		rows, err = db.QueryContext(ctx, sqlQuery, args...)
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
		SELECT id, user_id, title, summary, keywords, topics, content, diary_type, action, COALESCE(status, ''), document_id, created_at, updated_at
		FROM research.agent_docs
		WHERE id = $1
	`, id)
	d, err := scanDiary(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return d, err
}

// GetByDocumentID fetches a single research diary by its document ID
// (YYYYMMDD-NN-<type>). The caller checks the ID's format first.
func GetByDocumentID(ctx context.Context, db *sql.DB, documentID string) (*ResearchDiary, error) {
	row := db.QueryRowContext(ctx, `
		SELECT id, user_id, title, summary, keywords, topics, content, diary_type, action, COALESCE(status, ''), document_id, created_at, updated_at
		FROM research.agent_docs
		WHERE document_id = $1
		ORDER BY id
		LIMIT 1
	`, documentID)
	d, err := scanDiary(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return d, err
}

// IsDocumentID reports whether s has the document ID format YYYYMMDD-NN-<type>.
func IsDocumentID(s string) bool {
	return validDocIDPattern.MatchString(s)
}

// Create inserts a new research diary and returns the stored row.
func Create(ctx context.Context, db *sql.DB, userID string, input DiaryInput) (*ResearchDiary, error) {
	kwBytes, err := json.Marshal(normalizeKeywords(input.Keywords))
	if err != nil {
		return nil, err
	}
	topicsBytes, err := json.Marshal(normalizeTopics(input.Topics))
	if err != nil {
		return nil, err
	}
	diaryType := normalizeDiaryType(input.DiaryType)
	action := normalizeAction(input.Action)
	docID := strings.TrimSpace(input.DocumentID)

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	row := tx.QueryRowContext(ctx, `
		INSERT INTO research.agent_docs (user_id, title, summary, keywords, topics, content, diary_type, action, document_id, status)
		VALUES ($1, $2, $3, $4::jsonb, $5::jsonb, $6, $7, $8, $9, NULLIF($10, ''))
		RETURNING id, user_id, title, summary, keywords, topics, content, diary_type, action, COALESCE(status, ''), document_id, created_at, updated_at
	`, userID, strings.TrimSpace(input.Title), strings.TrimSpace(input.Summary), string(kwBytes), string(topicsBytes), input.Content, diaryType, action, docID, normalizeStatus(input.Status))
	d, err := scanDiary(row)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, ErrDuplicateDocumentID
		}
		if isForeignKeyViolation(err) {
			return nil, ErrUnknownStatus
		}
		return nil, err
	}
	if err := syncTopicLinksTx(ctx, tx, d, userID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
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
	topicsBytes, err := json.Marshal(normalizeTopics(input.Topics))
	if err != nil {
		return nil, err
	}
	diaryType := normalizeDiaryType(input.DiaryType)
	action := normalizeAction(input.Action)
	docID := strings.TrimSpace(input.DocumentID)

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	row := tx.QueryRowContext(ctx, `
		UPDATE research.agent_docs
		SET title = $2,
		    summary = $3,
		    keywords = $4::jsonb,
		    topics = $5::jsonb,
		    content = $6,
		    diary_type = $7,
		    action = $8,
		    document_id = $9,
		    status = NULLIF($10, ''),
		    updated_at = NOW()
		WHERE id = $1
		RETURNING id, user_id, title, summary, keywords, topics, content, diary_type, action, COALESCE(status, ''), document_id, created_at, updated_at
	`, id, strings.TrimSpace(input.Title), strings.TrimSpace(input.Summary), string(kwBytes), string(topicsBytes), input.Content, diaryType, action, docID, normalizeStatus(input.Status))
	d, err := scanDiary(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		if isUniqueViolation(err) {
			return nil, ErrDuplicateDocumentID
		}
		if isForeignKeyViolation(err) {
			return nil, ErrUnknownStatus
		}
		return nil, err
	}
	if err := syncTopicLinksTx(ctx, tx, d, d.UserID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d, nil
}

// Delete removes a research diary by ID.
func Delete(ctx context.Context, db *sql.DB, id int64) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	res, err := tx.ExecContext(ctx, `
		DELETE FROM research.agent_docs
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
	if err := ontologytopics.SyncArtifactTopicsTx(ctx, tx, ontologytopics.ArtifactTypeAgentDoc, strconv.FormatInt(id, 10), "", nil); err != nil {
		return err
	}
	return tx.Commit()
}

// syncTopicLinksTx records the doc's topics as agent_doc topic links, so the
// Canonical Topics page counts and lists the doc as a use of each topic.
func syncTopicLinksTx(ctx context.Context, tx *sql.Tx, d *ResearchDiary, actor string) error {
	ids := make([]string, 0, len(d.Topics))
	for _, t := range d.Topics {
		if t.TermID != "" {
			ids = append(ids, t.TermID)
		}
	}
	return ontologytopics.SyncArtifactTopicsTx(ctx, tx, ontologytopics.ArtifactTypeAgentDoc, strconv.FormatInt(d.ID, 10), actor, ids)
}

// ListTypes returns all diary type options ordered by sort_order, then label.
func ListTypes(ctx context.Context, db *sql.DB) ([]DiaryOption, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT code, label, sort_order
		FROM research.agent_doc_types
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
		INSERT INTO research.agent_doc_types (code, label, sort_order)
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
		FROM research.agent_doc_actions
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
		INSERT INTO research.agent_doc_actions (code, label, sort_order)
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
		FROM research.agent_docs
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

package researchdiary

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// ErrVersionNotFound is returned when a diary version does not exist.
var ErrVersionNotFound = errors.New("research diary version not found")

const (
	maxVersionsPerDiary = 100
	versionRetentionDay = 30
)

// DiaryAutosave represents a user's unsaved auto-saved draft in research.agent_doc_autosaves.
type DiaryAutosave struct {
	DiaryID    int64        `json:"diary_id"`
	UserID     string       `json:"user_id"`
	Title      string       `json:"title"`
	Summary    string       `json:"summary"`
	Keywords   []string     `json:"keywords"`
	Topics     []DiaryTopic `json:"topics"`
	Content    string       `json:"content"`
	DiaryType  string       `json:"diary_type"`
	Action     string       `json:"action"`
	Status     string       `json:"status"`
	DocumentID string       `json:"document_id"`
	UpdatedAt  time.Time    `json:"updated_at"`
}

// DiaryVersion represents a historical snapshot in research.agent_doc_versions.
type DiaryVersion struct {
	ID         int64        `json:"id"`
	DiaryID    int64        `json:"diary_id"`
	VersionNum int          `json:"version_num"`
	Title      string       `json:"title"`
	Summary    string       `json:"summary"`
	Keywords   []string     `json:"keywords"`
	Topics     []DiaryTopic `json:"topics"`
	Content    string       `json:"content"`
	DiaryType  string       `json:"diary_type"`
	Action     string       `json:"action"`
	Status     string       `json:"status"`
	DocumentID string       `json:"document_id"`
	Source     string       `json:"source"`
	UserID     string       `json:"user_id"`
	UserName   string       `json:"user_name"`
	Kept       bool         `json:"kept"`
	Newest     bool         `json:"newest"`
	Size       int64        `json:"size"`
	CreatedAt  time.Time    `json:"created_at"`
}

func scanAutosave(scanner interface{ Scan(dest ...any) error }) (*DiaryAutosave, error) {
	var a DiaryAutosave
	var kwRaw []byte
	var topicsRaw []byte
	if err := scanner.Scan(
		&a.DiaryID,
		&a.UserID,
		&a.Title,
		&a.Summary,
		&kwRaw,
		&topicsRaw,
		&a.Content,
		&a.DiaryType,
		&a.Action,
		&a.Status,
		&a.DocumentID,
		&a.UpdatedAt,
	); err != nil {
		return nil, err
	}
	if len(kwRaw) > 0 {
		if err := json.Unmarshal(kwRaw, &a.Keywords); err != nil {
			return nil, err
		}
	}
	if a.Keywords == nil {
		a.Keywords = []string{}
	}
	topics, err := parseTopicsJSON(topicsRaw)
	if err != nil {
		return nil, err
	}
	a.Topics = topics
	return &a, nil
}

func scanVersion(scanner interface{ Scan(dest ...any) error }) (*DiaryVersion, error) {
	var v DiaryVersion
	var kwRaw []byte
	var topicsRaw []byte
	if err := scanner.Scan(
		&v.ID,
		&v.DiaryID,
		&v.VersionNum,
		&v.Title,
		&v.Summary,
		&kwRaw,
		&topicsRaw,
		&v.Content,
		&v.DiaryType,
		&v.Action,
		&v.Status,
		&v.DocumentID,
		&v.Source,
		&v.UserID,
		&v.Kept,
		&v.CreatedAt,
	); err != nil {
		return nil, err
	}
	if len(kwRaw) > 0 {
		if err := json.Unmarshal(kwRaw, &v.Keywords); err != nil {
			return nil, err
		}
	}
	if v.Keywords == nil {
		v.Keywords = []string{}
	}
	topics, err := parseTopicsJSON(topicsRaw)
	if err != nil {
		return nil, err
	}
	v.Topics = topics
	v.Size = int64(len(v.Title) + len(v.Summary) + len(v.Content))
	return &v, nil
}

// GetAutosave returns the user's auto-saved draft for a diary, or (nil, nil) if none exists.
func GetAutosave(ctx context.Context, db *sql.DB, diaryID int64, userID string) (*DiaryAutosave, error) {
	row := db.QueryRowContext(ctx, `
		SELECT diary_id, user_id, title, summary, keywords, topics, content, diary_type, action, COALESCE(status, ''), document_id, updated_at
		FROM research.agent_doc_autosaves
		WHERE diary_id = $1 AND user_id = $2
	`, diaryID, userID)
	a, err := scanAutosave(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return a, err
}

// UpsertAutosave creates or updates the user's auto-saved draft in research.agent_doc_autosaves.
func UpsertAutosave(ctx context.Context, db *sql.DB, diaryID int64, userID string, input DiaryInput) (*DiaryAutosave, error) {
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

	row := db.QueryRowContext(ctx, `
		INSERT INTO research.agent_doc_autosaves (diary_id, user_id, title, summary, keywords, topics, content, diary_type, action, document_id, status, updated_at)
		VALUES ($1, $2, $3, $4, $5::jsonb, $6::jsonb, $7, $8, $9, $10, NULLIF($11, ''), NOW())
		ON CONFLICT (diary_id, user_id) DO UPDATE SET
			title = EXCLUDED.title,
			summary = EXCLUDED.summary,
			keywords = EXCLUDED.keywords,
			topics = EXCLUDED.topics,
			content = EXCLUDED.content,
			diary_type = EXCLUDED.diary_type,
			action = EXCLUDED.action,
			document_id = EXCLUDED.document_id,
			status = EXCLUDED.status,
			updated_at = NOW()
		RETURNING diary_id, user_id, title, summary, keywords, topics, content, diary_type, action, COALESCE(status, ''), document_id, updated_at
	`, diaryID, userID, input.Title, input.Summary, string(kwBytes), string(topicsBytes), input.Content, diaryType, action, docID, normalizeStatus(input.Status))
	return scanAutosave(row)
}

// DeleteAutosave removes the user's auto-saved draft for a diary.
func DeleteAutosave(ctx context.Context, db *sql.DB, diaryID int64, userID string) error {
	_, err := db.ExecContext(ctx, `
		DELETE FROM research.agent_doc_autosaves
		WHERE diary_id = $1 AND user_id = $2
	`, diaryID, userID)
	return err
}

// AutosavedDiaryIDs returns the set of diary IDs that currently have an auto-saved draft for userID.
func AutosavedDiaryIDs(ctx context.Context, db *sql.DB, userID string) (map[int64]bool, error) {
	out := make(map[int64]bool)
	if strings.TrimSpace(userID) == "" {
		return out, nil
	}
	rows, err := db.QueryContext(ctx, `
		SELECT diary_id
		FROM research.agent_doc_autosaves
		WHERE user_id = $1
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// RecordVersion inserts a new version snapshot for a diary and prunes old unkept versions.
func RecordVersion(ctx context.Context, db *sql.DB, d *ResearchDiary, source, userID string) (*DiaryVersion, error) {
	if source == "" {
		source = "page"
	}
	kwBytes, err := json.Marshal(normalizeKeywords(d.Keywords))
	if err != nil {
		return nil, err
	}
	topicsBytes, err := json.Marshal(normalizeTopics(d.Topics))
	if err != nil {
		return nil, err
	}

	var latestNum int
	err = db.QueryRowContext(ctx, `
		SELECT version_num
		FROM research.agent_doc_versions
		WHERE diary_id = $1
		ORDER BY version_num DESC, id DESC
		LIMIT 1
	`, d.ID).Scan(&latestNum)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	nextNum := latestNum + 1

	row := db.QueryRowContext(ctx, `
		INSERT INTO research.agent_doc_versions (diary_id, version_num, title, summary, keywords, topics, content, diary_type, action, document_id, status, source, user_id)
		VALUES ($1, $2, $3, $4, $5::jsonb, $6::jsonb, $7, $8, $9, $10, NULLIF($11, ''), $12, $13)
		RETURNING id, diary_id, version_num, title, summary, keywords, topics, content, diary_type, action, COALESCE(status, ''), document_id, source, user_id, kept, created_at
	`, d.ID, nextNum, d.Title, d.Summary, string(kwBytes), string(topicsBytes), d.Content, d.DiaryType, d.Action, d.DocumentID, d.Status, source, userID)
	v, err := scanVersion(row)
	if err != nil {
		return nil, err
	}
	v.Newest = true
	_ = PruneVersions(ctx, db, d.ID)
	return v, nil
}

// PruneVersions removes unkept non-newest versions older than 30 days or beyond 100 versions.
func PruneVersions(ctx context.Context, db *sql.DB, diaryID int64) error {
	cutoff := time.Now().AddDate(0, 0, -versionRetentionDay)
	_, err := db.ExecContext(ctx, `
		WITH ranked AS (
			SELECT id, kept, created_at,
			       ROW_NUMBER() OVER (ORDER BY created_at DESC, id DESC) AS rn
			FROM research.agent_doc_versions
			WHERE diary_id = $1
		)
		DELETE FROM research.agent_doc_versions
		WHERE id IN (
			SELECT id FROM ranked
			WHERE rn > 1
			  AND kept = FALSE
			  AND (rn > $2 OR created_at < $3)
		)
	`, diaryID, maxVersionsPerDiary, cutoff)
	return err
}

// ListVersions returns all versions of a diary, newest first.
func ListVersions(ctx context.Context, db *sql.DB, diaryID int64) ([]DiaryVersion, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT id, diary_id, version_num, title, summary, keywords, topics, content, diary_type, action, COALESCE(status, ''), document_id, source, user_id, kept, created_at
		FROM research.agent_doc_versions
		WHERE diary_id = $1
		ORDER BY created_at DESC, id DESC
	`, diaryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []DiaryVersion{}
	for rows.Next() {
		v, err := scanVersion(rows)
		if err != nil {
			return nil, err
		}
		if len(out) == 0 {
			v.Newest = true
		}
		out = append(out, *v)
	}
	return out, rows.Err()
}

// GetVersion fetches a single diary version by ID.
func GetVersion(ctx context.Context, db *sql.DB, versionID int64) (*DiaryVersion, error) {
	row := db.QueryRowContext(ctx, `
		SELECT id, diary_id, version_num, title, summary, keywords, topics, content, diary_type, action, COALESCE(status, ''), document_id, source, user_id, kept, created_at
		FROM research.agent_doc_versions
		WHERE id = $1
	`, versionID)
	v, err := scanVersion(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrVersionNotFound
	}
	return v, err
}

// KeepVersion sets or clears the kept flag on a diary version.
func KeepVersion(ctx context.Context, db *sql.DB, versionID int64, kept bool) (*DiaryVersion, error) {
	row := db.QueryRowContext(ctx, `
		UPDATE research.agent_doc_versions
		SET kept = $2
		WHERE id = $1
		RETURNING id, diary_id, version_num, title, summary, keywords, topics, content, diary_type, action, COALESCE(status, ''), document_id, source, user_id, kept, created_at
	`, versionID, kept)
	v, err := scanVersion(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrVersionNotFound
	}
	return v, err
}

// RestoreVersion restores a diary to the state captured in versionID, removes the caller's
// auto-save draft, and records a new version with source "restore".
func RestoreVersion(ctx context.Context, db *sql.DB, versionID int64, userID string) (*ResearchDiary, *DiaryVersion, error) {
	v, err := GetVersion(ctx, db, versionID)
	if err != nil {
		return nil, nil, err
	}
	updated, err := Update(ctx, db, v.DiaryID, DiaryInput{
		Title:      v.Title,
		Summary:    v.Summary,
		Keywords:   v.Keywords,
		Topics:     v.Topics,
		Content:    v.Content,
		DiaryType:  v.DiaryType,
		Action:     v.Action,
		Status:     v.Status,
		DocumentID: v.DocumentID,
	})
	if err != nil {
		return nil, nil, err
	}
	if userID != "" {
		_ = DeleteAutosave(ctx, db, v.DiaryID, userID)
	}
	newVer, err := RecordVersion(ctx, db, updated, "restore", userID)
	if err != nil {
		return updated, nil, err
	}
	return updated, newVer, nil
}

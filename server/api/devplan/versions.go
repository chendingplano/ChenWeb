package devplan

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// ErrVersionNotFound is returned when a development plan version does not exist.
var ErrVersionNotFound = errors.New("development plan version not found")

const (
	maxVersionsPerPlan  = 100
	versionRetentionDay = 30
)

// DevPlanAutosave represents a user's unsaved auto-saved draft in research.dev_plan_autosaves.
type DevPlanAutosave struct {
	DevPlanID   int64     `json:"dev_plan_id"`
	UserID      string    `json:"user_id"`
	Name        string    `json:"name"`
	Title       string    `json:"title"`
	Subtitle    string    `json:"subtitle"`
	PlanType    string    `json:"plan_type"`
	Category    string    `json:"category"`
	Description string    `json:"description"`
	Priority    string    `json:"priority"`
	Source      string    `json:"source"`
	Status      string    `json:"status"`
	SemosURL    string    `json:"semos_url"`
	Creator     string    `json:"creator"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// DevPlanVersion represents a historical snapshot in research.dev_plan_versions.
type DevPlanVersion struct {
	ID           int64     `json:"id"`
	DevPlanID    int64     `json:"dev_plan_id"`
	VersionNum   int       `json:"version_num"`
	Name         string    `json:"name"`
	Title        string    `json:"title"`
	Subtitle     string    `json:"subtitle"`
	PlanType     string    `json:"plan_type"`
	Category     string    `json:"category"`
	Description  string    `json:"description"`
	Priority     string    `json:"priority"`
	Source       string    `json:"source"`
	Status       string    `json:"status"`
	SemosURL     string    `json:"semos_url"`
	Creator      string    `json:"creator"`
	ChangeSource string    `json:"change_source"`
	UserID       string    `json:"user_id"`
	UserName     string    `json:"user_name"`
	Kept         bool      `json:"kept"`
	Newest       bool      `json:"newest"`
	Size         int64     `json:"size"`
	CreatedAt    time.Time `json:"created_at"`
}

func scanAutosave(scanner interface{ Scan(dest ...any) error }) (*DevPlanAutosave, error) {
	var a DevPlanAutosave
	if err := scanner.Scan(
		&a.DevPlanID,
		&a.UserID,
		&a.Name,
		&a.Title,
		&a.Subtitle,
		&a.PlanType,
		&a.Category,
		&a.Description,
		&a.Priority,
		&a.Source,
		&a.Status,
		&a.SemosURL,
		&a.Creator,
		&a.UpdatedAt,
	); err != nil {
		return nil, err
	}
	return &a, nil
}

func scanVersion(scanner interface{ Scan(dest ...any) error }) (*DevPlanVersion, error) {
	var v DevPlanVersion
	if err := scanner.Scan(
		&v.ID,
		&v.DevPlanID,
		&v.VersionNum,
		&v.Name,
		&v.Title,
		&v.Subtitle,
		&v.PlanType,
		&v.Category,
		&v.Description,
		&v.Priority,
		&v.Source,
		&v.Status,
		&v.SemosURL,
		&v.Creator,
		&v.ChangeSource,
		&v.UserID,
		&v.Kept,
		&v.CreatedAt,
	); err != nil {
		return nil, err
	}
	v.Size = int64(len(v.Name) + len(v.Title) + len(v.Subtitle) + len(v.Description))
	return &v, nil
}

// GetAutosave returns the user's auto-saved draft for a development plan, or (nil, nil) if none exists.
func GetAutosave(ctx context.Context, db *sql.DB, planID int64, userID string) (*DevPlanAutosave, error) {
	row := db.QueryRowContext(ctx, `
		SELECT dev_plan_id, user_id, name, title, subtitle, plan_type, category, description, priority, source, status, semos_url, creator, updated_at
		FROM research.dev_plan_autosaves
		WHERE dev_plan_id = $1 AND user_id = $2
	`, planID, userID)
	a, err := scanAutosave(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return a, err
}

// UpsertAutosave creates or updates the user's auto-saved draft in research.dev_plan_autosaves.
func UpsertAutosave(ctx context.Context, db *sql.DB, planID int64, userID string, input DevPlanInput) (*DevPlanAutosave, error) {
	norm := normalizeInput(input, userID)
	row := db.QueryRowContext(ctx, `
		INSERT INTO research.dev_plan_autosaves (dev_plan_id, user_id, name, title, subtitle, plan_type, category, description, priority, source, status, semos_url, creator, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, NOW())
		ON CONFLICT (dev_plan_id, user_id) DO UPDATE SET
			name = EXCLUDED.name,
			title = EXCLUDED.title,
			subtitle = EXCLUDED.subtitle,
			plan_type = EXCLUDED.plan_type,
			category = EXCLUDED.category,
			description = EXCLUDED.description,
			priority = EXCLUDED.priority,
			source = EXCLUDED.source,
			status = EXCLUDED.status,
			semos_url = EXCLUDED.semos_url,
			creator = EXCLUDED.creator,
			updated_at = NOW()
		RETURNING dev_plan_id, user_id, name, title, subtitle, plan_type, category, description, priority, source, status, semos_url, creator, updated_at
	`, planID, userID, norm.Name, norm.Title, norm.Subtitle, norm.PlanType, norm.Category, norm.Description, norm.Priority, norm.Source, norm.Status, norm.SemosURL, norm.Creator)
	return scanAutosave(row)
}

// DeleteAutosave removes the user's auto-saved draft for a development plan.
func DeleteAutosave(ctx context.Context, db *sql.DB, planID int64, userID string) error {
	_, err := db.ExecContext(ctx, `
		DELETE FROM research.dev_plan_autosaves
		WHERE dev_plan_id = $1 AND user_id = $2
	`, planID, userID)
	return err
}

// AutosavedPlanIDs returns the set of plan IDs that currently have an auto-saved draft for userID.
func AutosavedPlanIDs(ctx context.Context, db *sql.DB, userID string) (map[int64]bool, error) {
	out := make(map[int64]bool)
	if strings.TrimSpace(userID) == "" {
		return out, nil
	}
	rows, err := db.QueryContext(ctx, `
		SELECT dev_plan_id
		FROM research.dev_plan_autosaves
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

// RecordVersion inserts a new version snapshot for a development plan and prunes old unkept versions.
func RecordVersion(ctx context.Context, db *sql.DB, p *DevPlan, changeSource, userID string) (*DevPlanVersion, error) {
	if changeSource == "" {
		changeSource = "page"
	}
	var latestNum int
	err := db.QueryRowContext(ctx, `
		SELECT version_num
		FROM research.dev_plan_versions
		WHERE dev_plan_id = $1
		ORDER BY version_num DESC, id DESC
		LIMIT 1
	`, p.ID).Scan(&latestNum)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	nextNum := latestNum + 1

	row := db.QueryRowContext(ctx, `
		INSERT INTO research.dev_plan_versions (dev_plan_id, version_num, name, title, subtitle, plan_type, category, description, priority, source, status, semos_url, creator, change_source, user_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
		RETURNING id, dev_plan_id, version_num, name, title, subtitle, plan_type, category, description, priority, source, status, semos_url, creator, change_source, user_id, kept, created_at
	`, p.ID, nextNum, p.Name, p.Title, p.Subtitle, p.PlanType, p.Category, p.Description, p.Priority, p.Source, p.Status, p.SemosURL, p.Creator, changeSource, userID)
	v, err := scanVersion(row)
	if err != nil {
		return nil, err
	}
	v.Newest = true
	_ = PruneVersions(ctx, db, p.ID)
	return v, nil
}

// PruneVersions removes unkept non-newest versions older than 30 days or beyond 100 versions.
func PruneVersions(ctx context.Context, db *sql.DB, planID int64) error {
	cutoff := time.Now().AddDate(0, 0, -versionRetentionDay)
	_, err := db.ExecContext(ctx, `
		WITH ranked AS (
			SELECT id, kept, created_at,
			       ROW_NUMBER() OVER (ORDER BY created_at DESC, id DESC) AS rn
			FROM research.dev_plan_versions
			WHERE dev_plan_id = $1
		)
		DELETE FROM research.dev_plan_versions
		WHERE id IN (
			SELECT id FROM ranked
			WHERE rn > 1
			  AND kept = FALSE
			  AND (rn > $2 OR created_at < $3)
		)
	`, planID, maxVersionsPerPlan, cutoff)
	return err
}

// ListVersions returns all versions of a development plan, newest first.
func ListVersions(ctx context.Context, db *sql.DB, planID int64) ([]DevPlanVersion, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT id, dev_plan_id, version_num, name, title, subtitle, plan_type, category, description, priority, source, status, semos_url, creator, change_source, user_id, kept, created_at
		FROM research.dev_plan_versions
		WHERE dev_plan_id = $1
		ORDER BY created_at DESC, id DESC
	`, planID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []DevPlanVersion{}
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

// GetVersion fetches a single development plan version by ID.
func GetVersion(ctx context.Context, db *sql.DB, versionID int64) (*DevPlanVersion, error) {
	row := db.QueryRowContext(ctx, `
		SELECT id, dev_plan_id, version_num, name, title, subtitle, plan_type, category, description, priority, source, status, semos_url, creator, change_source, user_id, kept, created_at
		FROM research.dev_plan_versions
		WHERE id = $1
	`, versionID)
	v, err := scanVersion(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrVersionNotFound
	}
	return v, err
}

// KeepVersion sets or clears the kept flag on a development plan version.
func KeepVersion(ctx context.Context, db *sql.DB, versionID int64, kept bool) (*DevPlanVersion, error) {
	row := db.QueryRowContext(ctx, `
		UPDATE research.dev_plan_versions
		SET kept = $2
		WHERE id = $1
		RETURNING id, dev_plan_id, version_num, name, title, subtitle, plan_type, category, description, priority, source, status, semos_url, creator, change_source, user_id, kept, created_at
	`, versionID, kept)
	v, err := scanVersion(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrVersionNotFound
	}
	return v, err
}

// RestoreVersion restores a development plan to the state captured in versionID, removes
// the caller's auto-save draft, and records a new version with change_source "restore".
func RestoreVersion(ctx context.Context, db *sql.DB, versionID int64, userID string) (*DevPlan, *DevPlanVersion, error) {
	v, err := GetVersion(ctx, db, versionID)
	if err != nil {
		return nil, nil, err
	}
	updated, err := Update(ctx, db, v.DevPlanID, userID, DevPlanInput{
		Name:        v.Name,
		Title:       v.Title,
		Subtitle:    v.Subtitle,
		PlanType:    v.PlanType,
		Category:    v.Category,
		Description: v.Description,
		Priority:    v.Priority,
		Source:      v.Source,
		Status:      v.Status,
		SemosURL:    v.SemosURL,
		Creator:     v.Creator,
	})
	if err != nil {
		return nil, nil, err
	}
	if userID != "" {
		_ = DeleteAutosave(ctx, db, v.DevPlanID, userID)
	}
	newVer, err := RecordVersion(ctx, db, updated, "restore", userID)
	if err != nil {
		return updated, nil, err
	}
	return updated, newVer, nil
}

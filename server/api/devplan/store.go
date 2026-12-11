// Package devplan provides storage and HTTP handlers for research development plans
// backed by the research.dev_plans and research.dev_plan_activities PostgreSQL tables.
package devplan

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ErrNotFound is returned when a development plan or activity does not exist.
var ErrNotFound = errors.New("development plan not found")

// DevPlan represents a row in research.dev_plans.
type DevPlan struct {
	ID          int64     `json:"id"`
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
	CreatorName string    `json:"creator_name"`
	HasAutosave bool      `json:"has_autosave"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// DevPlanInput holds fields for creating or updating a development plan.
type DevPlanInput struct {
	Name        string `json:"name"`
	Title       string `json:"title"`
	Subtitle    string `json:"subtitle"`
	PlanType    string `json:"plan_type"`
	Category    string `json:"category"`
	Description string `json:"description"`
	Priority    string `json:"priority"`
	Source      string `json:"source"`
	Status      string `json:"status"`
	SemosURL    string `json:"semos_url"`
	Creator     string `json:"creator"`
}

// FieldChange records the old and new values of a changed field.
type FieldChange struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// DevPlanActivity represents a row in research.dev_plan_activities.
type DevPlanActivity struct {
	ID           int64                  `json:"id"`
	DevPlanID    int64                  `json:"dev_plan_id"`
	ActivityType string                 `json:"activity_type"`
	Actor        string                 `json:"actor"`
	ActorName    string                 `json:"actor_name"`
	Content      string                 `json:"content"`
	Changes      map[string]FieldChange `json:"changes"`
	CreatedAt    time.Time              `json:"created_at"`
}

// CommentInput holds the payload for adding a comment activity to a development plan.
type CommentInput struct {
	Content string `json:"content"`
}

const planColumns = `id, name, title, subtitle, plan_type, category, description, priority, source, status, semos_url, creator, created_at, updated_at`

func scanPlan(scanner interface{ Scan(dest ...any) error }) (*DevPlan, error) {
	var p DevPlan
	if err := scanner.Scan(
		&p.ID,
		&p.Name,
		&p.Title,
		&p.Subtitle,
		&p.PlanType,
		&p.Category,
		&p.Description,
		&p.Priority,
		&p.Source,
		&p.Status,
		&p.SemosURL,
		&p.Creator,
		&p.CreatedAt,
		&p.UpdatedAt,
	); err != nil {
		return nil, err
	}
	return &p, nil
}

func scanActivity(scanner interface{ Scan(dest ...any) error }) (*DevPlanActivity, error) {
	var a DevPlanActivity
	var changesRaw []byte
	if err := scanner.Scan(
		&a.ID,
		&a.DevPlanID,
		&a.ActivityType,
		&a.Actor,
		&a.Content,
		&changesRaw,
		&a.CreatedAt,
	); err != nil {
		return nil, err
	}
	if len(changesRaw) > 0 {
		if err := json.Unmarshal(changesRaw, &a.Changes); err != nil {
			return nil, err
		}
	}
	if a.Changes == nil {
		a.Changes = map[string]FieldChange{}
	}
	return &a, nil
}

func normalizeInput(in DevPlanInput, fallbackCreator string) DevPlanInput {
	planType := strings.TrimSpace(in.PlanType)
	if planType == "" {
		planType = "feature"
	}
	priority := strings.TrimSpace(in.Priority)
	if priority == "" {
		priority = "medium"
	}
	status := strings.TrimSpace(in.Status)
	if status == "" {
		status = "thoughts"
	}
	creator := strings.TrimSpace(in.Creator)
	if creator == "" {
		creator = strings.TrimSpace(fallbackCreator)
	}
	return DevPlanInput{
		Name:        strings.TrimSpace(in.Name),
		Title:       strings.TrimSpace(in.Title),
		Subtitle:    strings.TrimSpace(in.Subtitle),
		PlanType:    planType,
		Category:    strings.TrimSpace(in.Category),
		Description: in.Description,
		Priority:    priority,
		Source:      strings.TrimSpace(in.Source),
		Status:      status,
		SemosURL:    strings.TrimSpace(in.SemosURL),
		Creator:     creator,
	}
}

func computeChanges(oldPlan *DevPlan, next DevPlanInput) map[string]FieldChange {
	changes := map[string]FieldChange{}
	addIfChanged := func(field, from, to string) {
		if from != to {
			changes[field] = FieldChange{From: from, To: to}
		}
	}
	addIfChanged("name", oldPlan.Name, next.Name)
	addIfChanged("title", oldPlan.Title, next.Title)
	addIfChanged("subtitle", oldPlan.Subtitle, next.Subtitle)
	addIfChanged("plan_type", oldPlan.PlanType, next.PlanType)
	addIfChanged("category", oldPlan.Category, next.Category)
	addIfChanged("description", oldPlan.Description, next.Description)
	addIfChanged("priority", oldPlan.Priority, next.Priority)
	addIfChanged("source", oldPlan.Source, next.Source)
	addIfChanged("status", oldPlan.Status, next.Status)
	addIfChanged("semos_url", oldPlan.SemosURL, next.SemosURL)
	addIfChanged("creator", oldPlan.Creator, next.Creator)
	return changes
}

// List returns development plans ordered by updated_at DESC, filtered by query, plan_type, and status if non-empty.
func List(ctx context.Context, db *sql.DB, query, planType, status string) ([]DevPlan, error) {
	q := strings.TrimSpace(query)
	pt := strings.TrimSpace(planType)
	st := strings.TrimSpace(status)

	where := make([]string, 0, 3)
	args := make([]any, 0, 3)
	addArg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}

	if q != "" {
		p := addArg("%" + q + "%")
		where = append(where, fmt.Sprintf(
			"(name ILIKE %s OR title ILIKE %s OR subtitle ILIKE %s OR category ILIKE %s OR description ILIKE %s OR source ILIKE %s OR creator ILIKE %s)",
			p, p, p, p, p, p, p,
		))
	}
	if pt != "" {
		where = append(where, fmt.Sprintf("plan_type = %s", addArg(pt)))
	}
	if st != "" {
		where = append(where, fmt.Sprintf("status = %s", addArg(st)))
	}

	sqlQuery := "SELECT " + planColumns + " FROM research.dev_plans"
	if len(where) > 0 {
		sqlQuery += " WHERE " + strings.Join(where, " AND ")
	}
	sqlQuery += " ORDER BY updated_at DESC, id DESC"

	rows, err := db.QueryContext(ctx, sqlQuery, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	plans := []DevPlan{}
	for rows.Next() {
		p, err := scanPlan(rows)
		if err != nil {
			return nil, err
		}
		plans = append(plans, *p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return plans, nil
}

// Get fetches a single development plan by ID.
func Get(ctx context.Context, db *sql.DB, id int64) (*DevPlan, error) {
	row := db.QueryRowContext(ctx, `
		SELECT `+planColumns+`
		FROM research.dev_plans
		WHERE id = $1
	`, id)
	p, err := scanPlan(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return p, err
}

// Create inserts a new development plan and records a 'created' activity in the same transaction.
func Create(ctx context.Context, db *sql.DB, actor string, input DevPlanInput) (*DevPlan, error) {
	norm := normalizeInput(input, actor)

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	row := tx.QueryRowContext(ctx, `
		INSERT INTO research.dev_plans (name, title, subtitle, plan_type, category, description, priority, source, status, semos_url, creator)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		RETURNING `+planColumns,
		norm.Name, norm.Title, norm.Subtitle, norm.PlanType, norm.Category,
		norm.Description, norm.Priority, norm.Source, norm.Status, norm.SemosURL, norm.Creator,
	)
	plan, err := scanPlan(row)
	if err != nil {
		return nil, err
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO research.dev_plan_activities (dev_plan_id, activity_type, actor, content, changes)
		VALUES ($1, 'created', $2, $3, '{}'::jsonb)
	`, plan.ID, actor, plan.Title); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return plan, nil
}

// Update modifies an existing development plan and records an activity entry for any changed fields.
func Update(ctx context.Context, db *sql.DB, id int64, actor string, input DevPlanInput) (*DevPlan, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	existingRow := tx.QueryRowContext(ctx, `
		SELECT `+planColumns+`
		FROM research.dev_plans
		WHERE id = $1
	`, id)
	existing, err := scanPlan(existingRow)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	norm := normalizeInput(input, existing.Creator)
	changes := computeChanges(existing, norm)

	updatedRow := tx.QueryRowContext(ctx, `
		UPDATE research.dev_plans
		SET name = $2,
		    title = $3,
		    subtitle = $4,
		    plan_type = $5,
		    category = $6,
		    description = $7,
		    priority = $8,
		    source = $9,
		    status = $10,
		    semos_url = $11,
		    creator = $12,
		    updated_at = NOW()
		WHERE id = $1
		RETURNING `+planColumns,
		id, norm.Name, norm.Title, norm.Subtitle, norm.PlanType, norm.Category,
		norm.Description, norm.Priority, norm.Source, norm.Status, norm.SemosURL, norm.Creator,
	)
	updated, err := scanPlan(updatedRow)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	if len(changes) > 0 {
		actType := "updated"
		if len(changes) == 1 {
			if _, onlyStatus := changes["status"]; onlyStatus {
				actType = "status_changed"
			}
		}
		changesJSON, err := json.Marshal(changes)
		if err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO research.dev_plan_activities (dev_plan_id, activity_type, actor, content, changes)
			VALUES ($1, $2, $3, '', $4::jsonb)
		`, id, actType, actor, string(changesJSON)); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return updated, nil
}

// Delete removes a development plan (and cascades its activities) by ID.
func Delete(ctx context.Context, db *sql.DB, id int64) error {
	res, err := db.ExecContext(ctx, `
		DELETE FROM research.dev_plans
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

// ListActivities returns activities (including comments) for a development plan, newest first.
func ListActivities(ctx context.Context, db *sql.DB, planID int64) ([]DevPlanActivity, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT id, dev_plan_id, activity_type, actor, content, changes, created_at
		FROM research.dev_plan_activities
		WHERE dev_plan_id = $1
		ORDER BY created_at DESC, id DESC
	`, planID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	activities := []DevPlanActivity{}
	for rows.Next() {
		a, err := scanActivity(rows)
		if err != nil {
			return nil, err
		}
		activities = append(activities, *a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return activities, nil
}

// AddComment inserts a comment activity for a development plan and bumps the plan's updated_at.
func AddComment(ctx context.Context, db *sql.DB, planID int64, actor, content string) (*DevPlanActivity, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	res, err := tx.ExecContext(ctx, `
		UPDATE research.dev_plans
		SET updated_at = NOW()
		WHERE id = $1
	`, planID)
	if err != nil {
		return nil, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return nil, err
	}
	if affected == 0 {
		return nil, ErrNotFound
	}

	row := tx.QueryRowContext(ctx, `
		INSERT INTO research.dev_plan_activities (dev_plan_id, activity_type, actor, content, changes)
		VALUES ($1, 'comment', $2, $3, '{}'::jsonb)
		RETURNING id, dev_plan_id, activity_type, actor, content, changes, created_at
	`, planID, actor, strings.TrimSpace(content))
	act, err := scanActivity(row)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return act, nil
}

// DeleteComment removes a comment activity from a development plan.
func DeleteComment(ctx context.Context, db *sql.DB, planID, activityID int64) error {
	res, err := db.ExecContext(ctx, `
		DELETE FROM research.dev_plan_activities
		WHERE id = $1 AND dev_plan_id = $2 AND activity_type = 'comment'
	`, activityID, planID)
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

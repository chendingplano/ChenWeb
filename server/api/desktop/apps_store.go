package desktop

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ErrAppNotFound is returned when a desktop app row does not exist.
var ErrAppNotFound = errors.New("desktop app not found")

// DesktopAppCategory mirrors a row in kb.desktop_app_categories.
type DesktopAppCategory struct {
	ID        int64     `json:"id"`
	Slug      string    `json:"slug"`
	Name      string    `json:"name"`
	NameZh    string    `json:"name_zh"`
	SortOrder int       `json:"sort_order"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// DesktopApp mirrors a row in kb.desktop_apps with its category slug/names joined.
type DesktopApp struct {
	ID                   int64           `json:"id"`
	AppKey               string          `json:"app_key"`
	Name                 string          `json:"name"`
	NameZh               string          `json:"name_zh"`
	Description          string          `json:"description"`
	DescriptionZh        string          `json:"description_zh"`
	DesktopAppCategoryID *int64          `json:"desktop_app_category_id"`
	CategorySlug         string          `json:"category_slug"`
	CategoryName         string          `json:"category_name"`
	CategoryNameZh       string          `json:"category_name_zh"`
	AppType              string          `json:"app_type"`
	Href                 string          `json:"href"`
	WidgetType           string          `json:"widget_type"`
	Icon                 string          `json:"icon"`
	ColorGradient        string          `json:"color_gradient"`
	IsFeatured           bool            `json:"is_featured"`
	SortOrder            int             `json:"sort_order"`
	Enabled              bool            `json:"enabled"`
	Config               json.RawMessage `json:"config"`
	CreatedAt            time.Time       `json:"created_at"`
	UpdatedAt            time.Time       `json:"updated_at"`
}

// CreateAppInput holds fields for inserting a desktop app.
type CreateAppInput struct {
	AppKey               string          `json:"app_key"`
	Name                 string          `json:"name"`
	NameZh               string          `json:"name_zh"`
	Description          string          `json:"description"`
	DescriptionZh        string          `json:"description_zh"`
	DesktopAppCategoryID *int64          `json:"desktop_app_category_id"`
	AppType              string          `json:"app_type"`
	Href                 string          `json:"href"`
	WidgetType           string          `json:"widget_type"`
	Icon                 string          `json:"icon"`
	ColorGradient        string          `json:"color_gradient"`
	IsFeatured           *bool           `json:"is_featured"`
	SortOrder            *int            `json:"sort_order"`
	Enabled              *bool           `json:"enabled"`
	Config               json.RawMessage `json:"config"`
}

// UpdateAppInput holds optional fields for updating an existing desktop app.
type UpdateAppInput struct {
	Name                 *string         `json:"name"`
	NameZh               *string         `json:"name_zh"`
	Description          *string         `json:"description"`
	DescriptionZh        *string         `json:"description_zh"`
	DesktopAppCategoryID *int64          `json:"desktop_app_category_id"`
	AppType              *string         `json:"app_type"`
	Href                 *string         `json:"href"`
	WidgetType           *string         `json:"widget_type"`
	Icon                 *string         `json:"icon"`
	ColorGradient        *string         `json:"color_gradient"`
	IsFeatured           *bool           `json:"is_featured"`
	SortOrder            *int            `json:"sort_order"`
	Enabled              *bool           `json:"enabled"`
	Config               json.RawMessage `json:"config"`
}

// ListAppCategories returns all desktop app categories ordered by sort_order, id.
func (s *Store) ListAppCategories(ctx context.Context) ([]DesktopAppCategory, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, slug, name, name_zh, sort_order, created_at, updated_at
		FROM kb.desktop_app_categories
		ORDER BY sort_order ASC, id ASC`)
	if err != nil {
		return nil, fmt.Errorf("list desktop app categories: %w", err)
	}
	defer rows.Close()

	categories := make([]DesktopAppCategory, 0)
	for rows.Next() {
		var cat DesktopAppCategory
		if err := rows.Scan(
			&cat.ID, &cat.Slug, &cat.Name, &cat.NameZh, &cat.SortOrder,
			&cat.CreatedAt, &cat.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan desktop app category: %w", err)
		}
		categories = append(categories, cat)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate desktop app categories: %w", err)
	}
	return categories, nil
}

// ListApps returns desktop apps from kb.desktop_apps (only enabled rows unless includeDisabled is true).
func (s *Store) ListApps(ctx context.Context, includeDisabled bool) ([]DesktopApp, error) {
	query := `
		SELECT a.id, a.app_key, a.name, a.name_zh, a.description, a.description_zh,
		       a.desktop_app_category_id,
		       COALESCE(c.slug, ''), COALESCE(c.name, ''), COALESCE(c.name_zh, ''),
		       a.app_type, a.href, a.widget_type, a.icon, a.color_gradient,
		       a.is_featured, a.sort_order, a.enabled, a.config,
		       a.created_at, a.updated_at
		FROM kb.desktop_apps a
		LEFT JOIN kb.desktop_app_categories c ON c.id = a.desktop_app_category_id`
	if !includeDisabled {
		query += ` WHERE a.enabled = TRUE`
	}
	query += ` ORDER BY a.sort_order ASC, a.name ASC, a.id ASC`

	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("list desktop apps: %w", err)
	}
	defer rows.Close()

	apps := make([]DesktopApp, 0)
	for rows.Next() {
		var app DesktopApp
		var catID sql.NullInt64
		var rawCfg []byte
		if err := rows.Scan(
			&app.ID, &app.AppKey, &app.Name, &app.NameZh, &app.Description, &app.DescriptionZh,
			&catID, &app.CategorySlug, &app.CategoryName, &app.CategoryNameZh,
			&app.AppType, &app.Href, &app.WidgetType, &app.Icon, &app.ColorGradient,
			&app.IsFeatured, &app.SortOrder, &app.Enabled, &rawCfg,
			&app.CreatedAt, &app.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan desktop app: %w", err)
		}
		if catID.Valid {
			v := catID.Int64
			app.DesktopAppCategoryID = &v
		}
		app.Config = normalizeConfig(rawCfg)
		apps = append(apps, app)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate desktop apps: %w", err)
	}
	return apps, nil
}

// CreateApp inserts a new row into kb.desktop_apps.
func (s *Store) CreateApp(ctx context.Context, in CreateAppInput) (DesktopApp, error) {
	appType := strings.ToLower(strings.TrimSpace(in.AppType))
	if appType == "" {
		appType = "link"
	}
	icon := strings.TrimSpace(in.Icon)
	if icon == "" {
		icon = "layers"
	}
	gradient := strings.TrimSpace(in.ColorGradient)
	if gradient == "" {
		gradient = "from-sky-400 to-blue-600"
	}
	isFeatured := false
	if in.IsFeatured != nil {
		isFeatured = *in.IsFeatured
	}
	sortOrder := 100
	if in.SortOrder != nil {
		sortOrder = *in.SortOrder
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	cfg := normalizeConfig(in.Config)

	var id int64
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO kb.desktop_apps
			(app_key, name, name_zh, description, description_zh, desktop_app_category_id,
			 app_type, href, widget_type, icon, color_gradient, is_featured, sort_order, enabled, config)
		VALUES
			($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15::jsonb)
		RETURNING id`,
		strings.TrimSpace(in.AppKey),
		strings.TrimSpace(in.Name),
		strings.TrimSpace(in.NameZh),
		strings.TrimSpace(in.Description),
		strings.TrimSpace(in.DescriptionZh),
		in.DesktopAppCategoryID,
		appType,
		strings.TrimSpace(in.Href),
		strings.ToLower(strings.TrimSpace(in.WidgetType)),
		icon,
		gradient,
		isFeatured,
		sortOrder,
		enabled,
		string(cfg),
	).Scan(&id)
	if err != nil {
		return DesktopApp{}, fmt.Errorf("insert desktop app: %w", err)
	}
	return s.GetApp(ctx, id)
}

// GetApp returns a single desktop app by id.
func (s *Store) GetApp(ctx context.Context, id int64) (DesktopApp, error) {
	var app DesktopApp
	var catID sql.NullInt64
	var rawCfg []byte
	err := s.db.QueryRowContext(ctx, `
		SELECT a.id, a.app_key, a.name, a.name_zh, a.description, a.description_zh,
		       a.desktop_app_category_id,
		       COALESCE(c.slug, ''), COALESCE(c.name, ''), COALESCE(c.name_zh, ''),
		       a.app_type, a.href, a.widget_type, a.icon, a.color_gradient,
		       a.is_featured, a.sort_order, a.enabled, a.config,
		       a.created_at, a.updated_at
		FROM kb.desktop_apps a
		LEFT JOIN kb.desktop_app_categories c ON c.id = a.desktop_app_category_id
		WHERE a.id = $1`, id).Scan(
		&app.ID, &app.AppKey, &app.Name, &app.NameZh, &app.Description, &app.DescriptionZh,
		&catID, &app.CategorySlug, &app.CategoryName, &app.CategoryNameZh,
		&app.AppType, &app.Href, &app.WidgetType, &app.Icon, &app.ColorGradient,
		&app.IsFeatured, &app.SortOrder, &app.Enabled, &rawCfg,
		&app.CreatedAt, &app.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return DesktopApp{}, ErrAppNotFound
	}
	if err != nil {
		return DesktopApp{}, fmt.Errorf("get desktop app: %w", err)
	}
	if catID.Valid {
		v := catID.Int64
		app.DesktopAppCategoryID = &v
	}
	app.Config = normalizeConfig(rawCfg)
	return app, nil
}

// UpdateApp modifies fields on an existing desktop app.
func (s *Store) UpdateApp(ctx context.Context, id int64, in UpdateAppInput) (DesktopApp, error) {
	current, err := s.GetApp(ctx, id)
	if err != nil {
		return DesktopApp{}, err
	}

	if in.Name != nil {
		current.Name = strings.TrimSpace(*in.Name)
	}
	if in.NameZh != nil {
		current.NameZh = strings.TrimSpace(*in.NameZh)
	}
	if in.Description != nil {
		current.Description = strings.TrimSpace(*in.Description)
	}
	if in.DescriptionZh != nil {
		current.DescriptionZh = strings.TrimSpace(*in.DescriptionZh)
	}
	if in.DesktopAppCategoryID != nil {
		current.DesktopAppCategoryID = in.DesktopAppCategoryID
	}
	if in.AppType != nil {
		current.AppType = strings.ToLower(strings.TrimSpace(*in.AppType))
	}
	if in.Href != nil {
		current.Href = strings.TrimSpace(*in.Href)
	}
	if in.WidgetType != nil {
		current.WidgetType = strings.ToLower(strings.TrimSpace(*in.WidgetType))
	}
	if in.Icon != nil {
		current.Icon = strings.TrimSpace(*in.Icon)
	}
	if in.ColorGradient != nil {
		current.ColorGradient = strings.TrimSpace(*in.ColorGradient)
	}
	if in.IsFeatured != nil {
		current.IsFeatured = *in.IsFeatured
	}
	if in.SortOrder != nil {
		current.SortOrder = *in.SortOrder
	}
	if in.Enabled != nil {
		current.Enabled = *in.Enabled
	}
	if len(in.Config) > 0 && strings.TrimSpace(string(in.Config)) != "null" {
		current.Config = normalizeConfig(in.Config)
	}

	_, err = s.db.ExecContext(ctx, `
		UPDATE kb.desktop_apps
		SET name = $2,
		    name_zh = $3,
		    description = $4,
		    description_zh = $5,
		    desktop_app_category_id = $6,
		    app_type = $7,
		    href = $8,
		    widget_type = $9,
		    icon = $10,
		    color_gradient = $11,
		    is_featured = $12,
		    sort_order = $13,
		    enabled = $14,
		    config = $15::jsonb,
		    updated_at = NOW()
		WHERE id = $1`,
		id, current.Name, current.NameZh, current.Description, current.DescriptionZh,
		current.DesktopAppCategoryID, current.AppType, current.Href, current.WidgetType,
		current.Icon, current.ColorGradient, current.IsFeatured, current.SortOrder,
		current.Enabled, string(current.Config),
	)
	if err != nil {
		return DesktopApp{}, fmt.Errorf("update desktop app: %w", err)
	}
	return s.GetApp(ctx, id)
}

// DeleteApp removes a desktop app by id.
func (s *Store) DeleteApp(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM kb.desktop_apps WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("delete desktop app: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("check deleted desktop app rows: %w", err)
	}
	if affected == 0 {
		return ErrAppNotFound
	}
	return nil
}

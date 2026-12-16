// Package desktop implements persistence and HTTP handlers for SemOS Desktop
// items stored in kb.desktop_items.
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

// ErrNotFound is returned when a desktop item does not exist or is not owned by the caller.
var ErrNotFound = errors.New("desktop item not found")

// DesktopItem mirrors a row in kb.desktop_items.
type DesktopItem struct {
	ID           int64           `json:"id"`
	OwnerID      string          `json:"owner_id"`
	DesktopStyle string          `json:"desktop_style"`
	ItemType     string          `json:"item_type"`
	Title        string          `json:"title"`
	PosX         int             `json:"pos_x"`
	PosY         int             `json:"pos_y"`
	Width        int             `json:"width"`
	Height       int             `json:"height"`
	ZIndex       int             `json:"z_index"`
	Pinned       bool            `json:"pinned"`
	Config       json.RawMessage `json:"config"`
	CreatedAt    time.Time       `json:"created_at"`
	UpdatedAt    time.Time       `json:"updated_at"`
}

// CreateItemInput holds validated fields for inserting a desktop item.
type CreateItemInput struct {
	DesktopStyle string          `json:"desktop_style"`
	ItemType     string          `json:"item_type"`
	Title        string          `json:"title"`
	PosX         *int            `json:"pos_x"`
	PosY         *int            `json:"pos_y"`
	Width        *int            `json:"width"`
	Height       *int            `json:"height"`
	ZIndex       *int            `json:"z_index"`
	Pinned       *bool           `json:"pinned"`
	Config       json.RawMessage `json:"config"`
}

// UpdateItemInput holds optional fields for updating an existing desktop item.
type UpdateItemInput struct {
	Title  *string         `json:"title"`
	PosX   *int            `json:"pos_x"`
	PosY   *int            `json:"pos_y"`
	Width  *int            `json:"width"`
	Height *int            `json:"height"`
	ZIndex *int            `json:"z_index"`
	Pinned *bool           `json:"pinned"`
	Config json.RawMessage `json:"config"`
}

// Store provides PostgreSQL CRUD operations on kb.desktop_items.
type Store struct {
	db *sql.DB
}

// NewStore creates a desktop item store backed by db.
func NewStore(db *sql.DB) *Store {
	return &Store{db: db}
}

func normalizeStyle(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return "mac"
	}
	return s
}

func normalizeConfig(raw json.RawMessage) json.RawMessage {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return json.RawMessage(`{}`)
	}
	return json.RawMessage(trimmed)
}

func defaultDimensions(itemType string) (int, int) {
	switch itemType {
	case "calendar":
		return 196, 196
	case "weather":
		return 196, 196
	case "shortcut":
		return 96, 108
	default:
		return 200, 200
	}
}

func defaultTitle(itemType string) string {
	switch itemType {
	case "calendar":
		return "Calendar"
	case "weather":
		return "Weather"
	case "shortcut":
		return "Shortcut"
	default:
		return "Desktop Item"
	}
}

// List returns all desktop items for ownerID and desktopStyle ordered by z_index, id.
func (s *Store) List(ctx context.Context, ownerID, desktopStyle string) ([]DesktopItem, error) {
	style := normalizeStyle(desktopStyle)
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, owner_id, desktop_style, item_type, title,
		       pos_x, pos_y, width, height, z_index, pinned,
		       config, created_at, updated_at
		FROM kb.desktop_items
		WHERE owner_id = $1 AND desktop_style = $2
		ORDER BY z_index ASC, id ASC`, ownerID, style)
	if err != nil {
		return nil, fmt.Errorf("list desktop items: %w", err)
	}
	defer rows.Close()

	items := make([]DesktopItem, 0)
	for rows.Next() {
		var item DesktopItem
		var cfg []byte
		if err := rows.Scan(
			&item.ID, &item.OwnerID, &item.DesktopStyle, &item.ItemType, &item.Title,
			&item.PosX, &item.PosY, &item.Width, &item.Height, &item.ZIndex, &item.Pinned,
			&cfg, &item.CreatedAt, &item.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan desktop item: %w", err)
		}
		item.Config = normalizeConfig(cfg)
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate desktop items: %w", err)
	}
	return items, nil
}

// Create inserts a new desktop item for ownerID and returns the persisted row.
func (s *Store) Create(ctx context.Context, ownerID string, in CreateItemInput) (DesktopItem, error) {
	style := normalizeStyle(in.DesktopStyle)
	itemType := strings.ToLower(strings.TrimSpace(in.ItemType))
	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = defaultTitle(itemType)
	}

	defW, defH := defaultDimensions(itemType)
	posX := 24
	if in.PosX != nil {
		posX = *in.PosX
	}
	posY := 52
	if in.PosY != nil {
		posY = *in.PosY
	}
	width := defW
	if in.Width != nil && *in.Width > 0 {
		width = *in.Width
	}
	height := defH
	if in.Height != nil && *in.Height > 0 {
		height = *in.Height
	}
	zIndex := 1
	if in.ZIndex != nil {
		zIndex = *in.ZIndex
	}
	pinned := false
	if in.Pinned != nil {
		pinned = *in.Pinned
	}
	cfg := normalizeConfig(in.Config)

	var item DesktopItem
	var rawCfg []byte
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO kb.desktop_items
			(owner_id, desktop_style, item_type, title, pos_x, pos_y, width, height, z_index, pinned, config)
		VALUES
			($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11::jsonb)
		RETURNING id, owner_id, desktop_style, item_type, title,
		          pos_x, pos_y, width, height, z_index, pinned,
		          config, created_at, updated_at`,
		ownerID, style, itemType, title, posX, posY, width, height, zIndex, pinned, string(cfg),
	).Scan(
		&item.ID, &item.OwnerID, &item.DesktopStyle, &item.ItemType, &item.Title,
		&item.PosX, &item.PosY, &item.Width, &item.Height, &item.ZIndex, &item.Pinned,
		&rawCfg, &item.CreatedAt, &item.UpdatedAt,
	)
	if err != nil {
		return DesktopItem{}, fmt.Errorf("insert desktop item: %w", err)
	}
	item.Config = normalizeConfig(rawCfg)
	return item, nil
}

// Update modifies fields on an existing desktop item owned by ownerID.
func (s *Store) Update(ctx context.Context, ownerID string, id int64, in UpdateItemInput) (DesktopItem, error) {
	var current DesktopItem
	var rawCfg []byte
	err := s.db.QueryRowContext(ctx, `
		SELECT id, owner_id, desktop_style, item_type, title,
		       pos_x, pos_y, width, height, z_index, pinned,
		       config, created_at, updated_at
		FROM kb.desktop_items
		WHERE id = $1 AND owner_id = $2`, id, ownerID).Scan(
		&current.ID, &current.OwnerID, &current.DesktopStyle, &current.ItemType, &current.Title,
		&current.PosX, &current.PosY, &current.Width, &current.Height, &current.ZIndex, &current.Pinned,
		&rawCfg, &current.CreatedAt, &current.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return DesktopItem{}, ErrNotFound
	}
	if err != nil {
		return DesktopItem{}, fmt.Errorf("load desktop item for update: %w", err)
	}
	current.Config = normalizeConfig(rawCfg)

	if in.Title != nil {
		current.Title = strings.TrimSpace(*in.Title)
	}
	if in.PosX != nil {
		current.PosX = *in.PosX
	}
	if in.PosY != nil {
		current.PosY = *in.PosY
	}
	if in.Width != nil && *in.Width > 0 {
		current.Width = *in.Width
	}
	if in.Height != nil && *in.Height > 0 {
		current.Height = *in.Height
	}
	if in.ZIndex != nil {
		current.ZIndex = *in.ZIndex
	}
	if in.Pinned != nil {
		current.Pinned = *in.Pinned
	}
	if len(in.Config) > 0 && strings.TrimSpace(string(in.Config)) != "null" {
		current.Config = normalizeConfig(in.Config)
	}

	var updated DesktopItem
	var updatedCfg []byte
	err = s.db.QueryRowContext(ctx, `
		UPDATE kb.desktop_items
		SET title = $3,
		    pos_x = $4,
		    pos_y = $5,
		    width = $6,
		    height = $7,
		    z_index = $8,
		    pinned = $9,
		    config = $10::jsonb,
		    updated_at = NOW()
		WHERE id = $1 AND owner_id = $2
		RETURNING id, owner_id, desktop_style, item_type, title,
		          pos_x, pos_y, width, height, z_index, pinned,
		          config, created_at, updated_at`,
		id, ownerID, current.Title, current.PosX, current.PosY,
		current.Width, current.Height, current.ZIndex, current.Pinned, string(current.Config),
	).Scan(
		&updated.ID, &updated.OwnerID, &updated.DesktopStyle, &updated.ItemType, &updated.Title,
		&updated.PosX, &updated.PosY, &updated.Width, &updated.Height, &updated.ZIndex, &updated.Pinned,
		&updatedCfg, &updated.CreatedAt, &updated.UpdatedAt,
	)
	if err != nil {
		return DesktopItem{}, fmt.Errorf("update desktop item: %w", err)
	}
	updated.Config = normalizeConfig(updatedCfg)
	return updated, nil
}

// Delete removes a desktop item owned by ownerID.
func (s *Store) Delete(ctx context.Context, ownerID string, id int64) error {
	res, err := s.db.ExecContext(ctx, `
		DELETE FROM kb.desktop_items
		WHERE id = $1 AND owner_id = $2`, id, ownerID)
	if err != nil {
		return fmt.Errorf("delete desktop item: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("check deleted rows: %w", err)
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

// SeedDefaults creates the two default common widgets (Calendar and Weather) for
// ownerID and desktopStyle, returning the created items.
func (s *Store) SeedDefaults(ctx context.Context, ownerID, desktopStyle string) ([]DesktopItem, error) {
	style := normalizeStyle(desktopStyle)
	intPtr := func(v int) *int { return &v }

	defaults := []CreateItemInput{
		{
			DesktopStyle: style,
			ItemType:     "calendar",
			Title:        "Calendar",
			PosX:         intPtr(24),
			PosY:         intPtr(52),
			Width:        intPtr(196),
			Height:       intPtr(196),
			ZIndex:       intPtr(1),
			Config:       json.RawMessage(`{}`),
		},
		{
			DesktopStyle: style,
			ItemType:     "weather",
			Title:        "Weather",
			PosX:         intPtr(236),
			PosY:         intPtr(52),
			Width:        intPtr(196),
			Height:       intPtr(196),
			ZIndex:       intPtr(2),
			Config:       json.RawMessage(`{"city":"Chicago","unit":"F"}`),
		},
	}

	created := make([]DesktopItem, 0, len(defaults))
	for _, d := range defaults {
		item, err := s.Create(ctx, ownerID, d)
		if err != nil {
			return nil, err
		}
		created = append(created, item)
	}
	return created, nil
}

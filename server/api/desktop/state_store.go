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

// DesktopState mirrors a row in kb.desktop_states.
type DesktopState struct {
	OwnerID      string          `json:"owner_id"`
	DesktopStyle string          `json:"desktop_style"`
	State        json.RawMessage `json:"state"`
	CreatedAt    *time.Time      `json:"created_at,omitempty"`
	UpdatedAt    *time.Time      `json:"updated_at,omitempty"`
}

func normalizeStateJSON(raw json.RawMessage) (json.RawMessage, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return json.RawMessage(`{}`), nil
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(trimmed), &obj); err != nil {
		return nil, fmt.Errorf("desktop state must be a JSON object: %w", err)
	}
	if obj == nil {
		return json.RawMessage(`{}`), nil
	}
	normalized, err := json.Marshal(obj)
	if err != nil {
		return nil, fmt.Errorf("marshal desktop state: %w", err)
	}
	return json.RawMessage(normalized), nil
}

// GetState returns the persisted desktop state for ownerID and desktopStyle.
// When no row exists yet, it returns an empty JSON object state without error.
func (s *Store) GetState(ctx context.Context, ownerID, desktopStyle string) (DesktopState, error) {
	style := normalizeStyle(desktopStyle)
	var out DesktopState
	var rawState []byte
	var createdAt, updatedAt time.Time
	err := s.db.QueryRowContext(ctx, `
		SELECT owner_id, desktop_style, state, created_at, updated_at
		FROM kb.desktop_states
		WHERE owner_id = $1 AND desktop_style = $2`,
		ownerID, style,
	).Scan(&out.OwnerID, &out.DesktopStyle, &rawState, &createdAt, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return DesktopState{
			OwnerID:      ownerID,
			DesktopStyle: style,
			State:        json.RawMessage(`{}`),
		}, nil
	}
	if err != nil {
		return DesktopState{}, fmt.Errorf("load desktop state: %w", err)
	}
	norm, err := normalizeStateJSON(rawState)
	if err != nil {
		norm = json.RawMessage(`{}`)
	}
	out.State = norm
	out.CreatedAt = &createdAt
	out.UpdatedAt = &updatedAt
	return out, nil
}

// PatchState atomically merges patch into kb.desktop_states.state for ownerID and desktopStyle.
func (s *Store) PatchState(ctx context.Context, ownerID, desktopStyle string, patch json.RawMessage) (DesktopState, error) {
	style := normalizeStyle(desktopStyle)
	normPatch, err := normalizeStateJSON(patch)
	if err != nil {
		return DesktopState{}, err
	}

	var out DesktopState
	var rawState []byte
	var createdAt, updatedAt time.Time
	err = s.db.QueryRowContext(ctx, `
		INSERT INTO kb.desktop_states (owner_id, desktop_style, state)
		VALUES ($1, $2, $3::jsonb)
		ON CONFLICT (owner_id, desktop_style) DO UPDATE
		SET state = COALESCE(kb.desktop_states.state, '{}'::jsonb) || EXCLUDED.state,
		    updated_at = NOW()
		RETURNING owner_id, desktop_style, state, created_at, updated_at`,
		ownerID, style, string(normPatch),
	).Scan(&out.OwnerID, &out.DesktopStyle, &rawState, &createdAt, &updatedAt)
	if err != nil {
		return DesktopState{}, fmt.Errorf("upsert desktop state: %w", err)
	}
	normOut, err := normalizeStateJSON(rawState)
	if err != nil {
		normOut = json.RawMessage(`{}`)
	}
	out.State = normOut
	out.CreatedAt = &createdAt
	out.UpdatedAt = &updatedAt
	return out, nil
}

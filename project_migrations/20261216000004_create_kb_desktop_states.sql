-- +goose Up
CREATE TABLE IF NOT EXISTS kb.desktop_states (
    id            BIGSERIAL    PRIMARY KEY,
    owner_id      TEXT         NOT NULL,
    desktop_style TEXT         NOT NULL DEFAULT 'mac',
    state         JSONB        NOT NULL DEFAULT '{}'::jsonb,
    created_at    TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    UNIQUE (owner_id, desktop_style)
);

CREATE INDEX IF NOT EXISTS idx_desktop_states_owner_style
    ON kb.desktop_states (owner_id, desktop_style);

-- +goose Down
DROP INDEX IF EXISTS kb.idx_desktop_states_owner_style;
DROP TABLE IF EXISTS kb.desktop_states;

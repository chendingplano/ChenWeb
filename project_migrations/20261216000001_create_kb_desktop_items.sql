-- +goose Up
CREATE TABLE IF NOT EXISTS kb.desktop_items (
    id            BIGSERIAL    PRIMARY KEY,
    owner_id      TEXT         NOT NULL,
    desktop_style TEXT         NOT NULL DEFAULT 'mac',
    item_type     TEXT         NOT NULL,
    title         TEXT         NOT NULL DEFAULT '',
    pos_x         INTEGER      NOT NULL DEFAULT 24,
    pos_y         INTEGER      NOT NULL DEFAULT 52,
    width         INTEGER      NOT NULL DEFAULT 200,
    height        INTEGER      NOT NULL DEFAULT 200,
    z_index       INTEGER      NOT NULL DEFAULT 1,
    pinned        BOOLEAN      NOT NULL DEFAULT FALSE,
    config        JSONB        NOT NULL DEFAULT '{}'::jsonb,
    created_at    TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_desktop_items_owner_style
    ON kb.desktop_items (owner_id, desktop_style, z_index, id);

-- +goose Down
DROP INDEX IF EXISTS kb.idx_desktop_items_owner_style;
DROP TABLE IF EXISTS kb.desktop_items;

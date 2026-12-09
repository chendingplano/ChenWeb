-- +goose Up
-- Sites blocked in China (go straight to the fallback crawler) and sites that
-- cannot be collected (users are asked before submitting). Exchanged with the
-- data-sync hub; entries are switched off, never deleted, so changes travel.
CREATE TABLE IF NOT EXISTS kb.crawl_site_restrictions (
    id           BIGSERIAL   PRIMARY KEY,
    host         TEXT        NOT NULL CHECK (host <> ''),
    restriction  TEXT        NOT NULL CHECK (restriction IN ('blocked_in_china', 'not_collectable')),
    reason       TEXT        NOT NULL CHECK (reason IN ('unreachable', 'refused', 'legal', 'robots', 'admin')),
    note         TEXT        NOT NULL DEFAULT '',
    origin       TEXT        NOT NULL CHECK (origin IN ('learned', 'admin')),
    learned_by   TEXT        NOT NULL DEFAULT '',
    is_active    BOOLEAN     NOT NULL DEFAULT TRUE,
    -- When the content last changed, set by whoever changed it; newer wins.
    update_time  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    -- When this database last stored a change; the hub serves changes by it.
    sync_time    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    -- Changed here and not yet sent to the hub. Never sent itself.
    pending_push BOOLEAN     NOT NULL DEFAULT FALSE,
    UNIQUE (host, restriction)
);
CREATE INDEX IF NOT EXISTS idx_crawl_site_restrictions_sync_time ON kb.crawl_site_restrictions (sync_time);
CREATE INDEX IF NOT EXISTS idx_crawl_site_restrictions_pending ON kb.crawl_site_restrictions (id) WHERE pending_push;

-- Mainland China address blocks from APNIC's delegation file (country CN).
CREATE TABLE IF NOT EXISTS kb.crawl_china_networks (
    network   CIDR        PRIMARY KEY,
    loaded_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_crawl_china_networks_network ON kb.crawl_china_networks USING gist (network inet_ops);

-- +goose Down
DROP INDEX IF EXISTS kb.idx_crawl_china_networks_network;
DROP TABLE IF EXISTS kb.crawl_china_networks;
DROP INDEX IF EXISTS kb.idx_crawl_site_restrictions_pending;
DROP INDEX IF EXISTS kb.idx_crawl_site_restrictions_sync_time;
DROP TABLE IF EXISTS kb.crawl_site_restrictions;

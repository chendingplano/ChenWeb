-- +goose Up
-- System events: one row per system-level happening, so an operator can reconstruct what
-- the machine did around an incident. Process starts and stops, restarts requested by the
-- process monitor, deployments, database outages and recoveries. It is separate from
-- jimo_alert_log (alerts to triage) and kb.deployments (deployment history and steps).
CREATE TABLE IF NOT EXISTS kb.system_events (
    id           BIGSERIAL   PRIMARY KEY,
    occurred_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    category     TEXT        NOT NULL CHECK (category IN ('process', 'deployment', 'database', 'error')),
    event_type   TEXT        NOT NULL,
    severity     TEXT        NOT NULL DEFAULT 'info' CHECK (severity IN ('info', 'warning', 'error')),
    service      TEXT        NOT NULL DEFAULT '',
    host         TEXT        NOT NULL DEFAULT '',
    pid          INTEGER     NOT NULL DEFAULT 0,
    build_number TEXT        NOT NULL DEFAULT '',
    message      TEXT        NOT NULL DEFAULT '',
    details      JSONB       NOT NULL DEFAULT '{}'::jsonb,
    -- Set by events imported from a file, so importing the same line twice adds one row.
    dedupe_key   TEXT        UNIQUE
);

CREATE INDEX IF NOT EXISTS idx_system_events_occurred_at ON kb.system_events (occurred_at DESC);
CREATE INDEX IF NOT EXISTS idx_system_events_type ON kb.system_events (category, event_type, occurred_at DESC);

-- +goose Down
DROP INDEX IF EXISTS kb.idx_system_events_type;
DROP INDEX IF EXISTS kb.idx_system_events_occurred_at;
DROP TABLE IF EXISTS kb.system_events;

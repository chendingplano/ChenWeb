-- +goose Up
-- openspec assistant-spending-limits: what each finished Chat assistant turn cost, and the limits.

-- One row per finished turn. Spending is summed over a rolling window, so nothing here is a counter.
CREATE TABLE IF NOT EXISTS kb.assistant_turns (
    id               BIGSERIAL PRIMARY KEY,
    user_id          TEXT          NOT NULL,
    assistant        TEXT          NOT NULL,
    model            TEXT          NOT NULL DEFAULT '',
    account_mode     TEXT          NOT NULL CHECK (account_mode IN ('system', 'own')),
    credential_kind  TEXT          CHECK (credential_kind IN ('subscription', 'api_key')),
    session_id       TEXT          NOT NULL DEFAULT '',
    input_tokens     BIGINT        NOT NULL DEFAULT 0,
    output_tokens    BIGINT        NOT NULL DEFAULT 0,
    cache_read_tokens  BIGINT      NOT NULL DEFAULT 0,
    cache_write_tokens BIGINT      NOT NULL DEFAULT 0,
    cost_usd         NUMERIC(14,6) NOT NULL DEFAULT 0,
    cost_source      TEXT          NOT NULL CHECK (cost_source IN ('reported', 'priced', 'unpriced')),
    status           TEXT          NOT NULL DEFAULT '',
    ended_at         TIMESTAMPTZ   NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS assistant_turns_window_idx ON kb.assistant_turns (user_id, account_mode, ended_at);

-- A user's limits. scope 'shared' is the shared key's limit for this user (an administrator's
-- override of the default); scope 'own' is the user's own-account limit. NULL: no value for
-- that window (own: unlimited; shared: use the default).
CREATE TABLE IF NOT EXISTS kb.assistant_limits (
    user_id       TEXT          NOT NULL,
    scope         TEXT          NOT NULL CHECK (scope IN ('shared', 'own')),
    five_hour_usd NUMERIC(12,2) CHECK (five_hour_usd IS NULL OR five_hour_usd >= 0),
    weekly_usd    NUMERIC(12,2) CHECK (weekly_usd IS NULL OR weekly_usd >= 0),
    updated_by    TEXT          NOT NULL DEFAULT '',
    updated_at    TIMESTAMPTZ   NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, scope)
);

-- The shared key's default limits, for every user without an override.
CREATE TABLE IF NOT EXISTS kb.assistant_limit_defaults (
    scope         TEXT          PRIMARY KEY CHECK (scope IN ('shared')),
    five_hour_usd NUMERIC(12,2) CHECK (five_hour_usd IS NULL OR five_hour_usd >= 0),
    weekly_usd    NUMERIC(12,2) CHECK (weekly_usd IS NULL OR weekly_usd >= 0),
    updated_by    TEXT          NOT NULL DEFAULT '',
    updated_at    TIMESTAMPTZ   NOT NULL DEFAULT NOW()
);

-- +goose Down
DROP TABLE IF EXISTS kb.assistant_limit_defaults;
DROP TABLE IF EXISTS kb.assistant_limits;
DROP TABLE IF EXISTS kb.assistant_turns;

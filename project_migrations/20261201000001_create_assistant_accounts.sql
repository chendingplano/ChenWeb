-- +goose Up
-- openspec assistant-accounts: whose account a user's sessions use, for each assistant.
-- No row in assistant_account_modes means the system account.
CREATE TABLE IF NOT EXISTS kb.assistant_account_modes (
    user_id    TEXT        NOT NULL,
    assistant  TEXT        NOT NULL,
    mode       TEXT        NOT NULL CHECK (mode IN ('system', 'own')),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, assistant)
);

-- A user's own subscription or API key for an assistant. The value is encrypted (AES-GCM);
-- last_four is all the screens ever show.
CREATE TABLE IF NOT EXISTS kb.assistant_credentials (
    user_id         TEXT        NOT NULL,
    assistant       TEXT        NOT NULL,
    credential_kind TEXT        NOT NULL CHECK (credential_kind IN ('subscription', 'api_key')),
    encrypted_value TEXT        NOT NULL,
    last_four       TEXT        NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, assistant, credential_kind)
);

-- +goose Down
DROP TABLE IF EXISTS kb.assistant_credentials;
DROP TABLE IF EXISTS kb.assistant_account_modes;

-- +goose Up
-- Own-account subscriptions use the provider's own 5-hour/weekly limits and never incur USD spend;
-- own-account USD limits are per-assistant (for own API keys).

UPDATE kb.assistant_turns
SET cost_usd = 0, cost_source = 'subscription'
WHERE account_mode = 'own' AND credential_kind = 'subscription';

ALTER TABLE kb.assistant_limits
    ADD COLUMN IF NOT EXISTS assistant TEXT NOT NULL DEFAULT '';

DELETE FROM kb.assistant_limits WHERE scope = 'own' AND assistant = '';

ALTER TABLE kb.assistant_limits DROP CONSTRAINT IF EXISTS assistant_limits_pkey;
ALTER TABLE kb.assistant_limits ADD PRIMARY KEY (user_id, scope, assistant);

CREATE INDEX IF NOT EXISTS assistant_turns_own_assistant_idx
    ON kb.assistant_turns (user_id, account_mode, assistant, ended_at);

-- +goose Down
DROP INDEX IF EXISTS kb.assistant_turns_own_assistant_idx;
DELETE FROM kb.assistant_limits WHERE scope = 'own' AND assistant <> '';
ALTER TABLE kb.assistant_limits DROP CONSTRAINT IF EXISTS assistant_limits_pkey;
ALTER TABLE kb.assistant_limits DROP COLUMN IF EXISTS assistant;
ALTER TABLE kb.assistant_limits ADD PRIMARY KEY (user_id, scope);

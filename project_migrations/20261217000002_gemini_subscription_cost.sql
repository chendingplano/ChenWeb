-- +goose Up
ALTER TABLE kb.assistant_turns DROP CONSTRAINT assistant_turns_cost_source_check;
ALTER TABLE kb.assistant_turns ADD CONSTRAINT assistant_turns_cost_source_check
    CHECK (cost_source IN ('reported', 'priced', 'unpriced', 'subscription'));
UPDATE kb.assistant_turns SET cost_source = 'subscription'
    WHERE assistant = 'gemini' AND account_mode = 'own' AND credential_kind = 'subscription'
      AND cost_source = 'unpriced';

-- +goose Down
UPDATE kb.assistant_turns SET cost_source = 'unpriced' WHERE cost_source = 'subscription';
ALTER TABLE kb.assistant_turns DROP CONSTRAINT assistant_turns_cost_source_check;
ALTER TABLE kb.assistant_turns ADD CONSTRAINT assistant_turns_cost_source_check
    CHECK (cost_source IN ('reported', 'priced', 'unpriced'));

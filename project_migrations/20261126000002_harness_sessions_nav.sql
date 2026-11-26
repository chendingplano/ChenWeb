-- +goose Up
-- The Pi Sessions page is replaced by Harness Sessions (openspec change
-- harness-sessions-index). Keep the page_config rows (so admin edits survive)
-- under the new key, and make the page admin-only: it shows conversation text.
-- The label is a Paraglide message; entry_desc is only a note for System Admin.
UPDATE kb.page_config
   SET entry_key   = 'sysadmin-llm-harness-sessions',
       entry_desc  = '/development => System Admin => LLM => Harness Sessions',
       access_role = '["admin"]'::jsonb,
       updated_by  = 'migration-20261126000002',
       updated_at  = NOW()
 WHERE page_key = 'development' AND entry_key = 'sysadmin-llm-pi-sessions'
   AND NOT EXISTS (SELECT 1 FROM kb.page_config n
                    WHERE n.page_key = 'development' AND n.entry_key = 'sysadmin-llm-harness-sessions'
                      AND n.language = kb.page_config.language);

-- +goose Down
UPDATE kb.page_config
   SET entry_key   = 'sysadmin-llm-pi-sessions',
       entry_desc  = '/development => System Admin => LLM => Pi Sessions',
       access_role = '["admin", "root", "guest", "dev", "k_engineer", "trial"]'::jsonb,
       updated_by  = 'migration-20261126000002',
       updated_at  = NOW()
 WHERE page_key = 'development' AND entry_key = 'sysadmin-llm-harness-sessions'
   AND updated_by = 'migration-20261126000002';

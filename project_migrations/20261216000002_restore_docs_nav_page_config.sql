-- +goose Up
-- Restores the Resources > Documents entries that 20261110000003 removed when document groups
-- replaced them. The groups are gone (20261216000001), so the hard-coded entries return. Labels
-- come from Paraglide (nav_docs_users_manual, nav_docs_development), so the rows carry no overrides.
INSERT INTO kb.page_config (page_key, entry_key, language, content) VALUES
    ('resources', 'docs-users-manual', 'en', '{}'::jsonb),
    ('resources', 'docs-development', 'en', '{}'::jsonb),
    ('resources', 'docs-users-manual', 'zh-cn', '{}'::jsonb),
    ('resources', 'docs-development', 'zh-cn', '{}'::jsonb)
ON CONFLICT (page_key, entry_key, language) DO NOTHING;

-- +goose Down
DELETE FROM kb.page_config
WHERE page_key = 'resources' AND entry_key IN ('docs-users-manual', 'docs-development');

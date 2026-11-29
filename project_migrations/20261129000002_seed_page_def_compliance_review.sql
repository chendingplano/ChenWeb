-- +goose Up
-- Register the six Compliance Review pages in kb.page_def (ChenWeb#76).
-- Each page asks GET /api/v1/page-config/<page_key> when it opens (content-panel.svelte
-- passes pageConfigKey = nav id without the "apps-" prefix). Without a page_def row the
-- server logs "unknown page_key requested" and returns an empty configuration.
-- No kb.page_config entries are seeded: the pages keep their built-in text until an
-- admin overrides an entry. Idempotent.
INSERT INTO kb.page_def (page_key, route, title, description) VALUES
    ('standard-compliance-review',             '/development', 'Standard Compliance Review',
        'Configurable static UI text for the Standard Compliance Review page.'),
    ('product-compliance-review',              '/development', 'Product Compliance Review',
        'Configurable static UI text for the Product Compliance Review page.'),
    ('technical-document-compliance-review',   '/development', 'Technical Document Compliance Review',
        'Configurable static UI text for the Technical Document Compliance Review page.'),
    ('company-policy-compliance-review',       '/development', 'Company Policy Compliance Review',
        'Configurable static UI text for the Company Policy Compliance Review page.'),
    ('user-manual-compliance-review',          '/development', 'User Manual Compliance Review',
        'Configurable static UI text for the User Manual Compliance Review page.'),
    ('installation-manual-compliance-review',  '/development', 'Installation Manual Compliance Review',
        'Configurable static UI text for the Installation Manual Compliance Review page.')
ON CONFLICT (page_key) DO NOTHING;

-- +goose Down
DELETE FROM kb.page_def WHERE page_key IN (
    'standard-compliance-review', 'product-compliance-review',
    'technical-document-compliance-review', 'company-policy-compliance-review',
    'user-manual-compliance-review', 'installation-manual-compliance-review');

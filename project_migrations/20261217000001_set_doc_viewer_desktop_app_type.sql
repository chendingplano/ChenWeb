-- +goose Up
UPDATE kb.desktop_apps
SET app_type = 'desktop_app',
    updated_at = NOW()
WHERE app_key = 'doc_viewer';

-- +goose Down
UPDATE kb.desktop_apps
SET app_type = 'link',
    updated_at = NOW()
WHERE app_key = 'doc_viewer';

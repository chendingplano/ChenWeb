-- +goose Up
-- Removes the document groups feature (openspec change document-groups, archived 2026-12-16).
-- Dropped in dependency order. The doc_registry_id sequence stays in the shared ID manager.
DROP TABLE IF EXISTS kb.doc_pdf_exports;
DROP TABLE IF EXISTS kb.doc_group_categories;
DROP TABLE IF EXISTS kb.doc_group_exclusions;
DROP TABLE IF EXISTS kb.doc_group_members;
DROP TABLE IF EXISTS kb.doc_groups;
DROP TABLE IF EXISTS kb.doc_files;
DROP TABLE IF EXISTS kb.doc_documents;

-- +goose Down
-- The tables and their data are not recreated. To rebuild them, migrate back to
-- 20261110000001 and re-apply the later doc_group migrations from version control.
SELECT 1;

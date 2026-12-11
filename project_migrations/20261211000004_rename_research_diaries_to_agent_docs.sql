-- +goose Up
-- +goose StatementBegin
DO $$
BEGIN
    IF to_regclass('research.research_diaries') IS NOT NULL AND to_regclass('research.agent_docs') IS NULL THEN
        ALTER TABLE research.research_diaries RENAME TO agent_docs;
    END IF;
    IF to_regclass('research.diary_actions') IS NOT NULL AND to_regclass('research.agent_doc_actions') IS NULL THEN
        ALTER TABLE research.diary_actions RENAME TO agent_doc_actions;
    END IF;
    IF to_regclass('research.diary_autosaves') IS NOT NULL AND to_regclass('research.agent_doc_autosaves') IS NULL THEN
        ALTER TABLE research.diary_autosaves RENAME TO agent_doc_autosaves;
    END IF;
    IF to_regclass('research.diary_types') IS NOT NULL AND to_regclass('research.agent_doc_types') IS NULL THEN
        ALTER TABLE research.diary_types RENAME TO agent_doc_types;
    END IF;
    IF to_regclass('research.diary_versions') IS NOT NULL AND to_regclass('research.agent_doc_versions') IS NULL THEN
        ALTER TABLE research.diary_versions RENAME TO agent_doc_versions;
    END IF;
END $$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DO $$
BEGIN
    IF to_regclass('research.agent_doc_versions') IS NOT NULL AND to_regclass('research.diary_versions') IS NULL THEN
        ALTER TABLE research.agent_doc_versions RENAME TO diary_versions;
    END IF;
    IF to_regclass('research.agent_doc_types') IS NOT NULL AND to_regclass('research.diary_types') IS NULL THEN
        ALTER TABLE research.agent_doc_types RENAME TO diary_types;
    END IF;
    IF to_regclass('research.agent_doc_autosaves') IS NOT NULL AND to_regclass('research.diary_autosaves') IS NULL THEN
        ALTER TABLE research.agent_doc_autosaves RENAME TO diary_autosaves;
    END IF;
    IF to_regclass('research.agent_doc_actions') IS NOT NULL AND to_regclass('research.diary_actions') IS NULL THEN
        ALTER TABLE research.agent_doc_actions RENAME TO diary_actions;
    END IF;
    IF to_regclass('research.agent_docs') IS NOT NULL AND to_regclass('research.research_diaries') IS NULL THEN
        ALTER TABLE research.agent_docs RENAME TO research_diaries;
    END IF;
END $$;
-- +goose StatementEnd

-- +goose Up
-- Status of an agent doc (drafting, human reviewing, ...). Labels and descriptions are keyed by
-- locale, so the pulldown reads the same in every language. A document with no status has NULL.
CREATE TABLE IF NOT EXISTS research.agent_doc_statuses (
    code         TEXT        PRIMARY KEY,
    labels       JSONB       NOT NULL DEFAULT '{}'::jsonb,
    descriptions JSONB       NOT NULL DEFAULT '{}'::jsonb,
    sort_order   INT         NOT NULL DEFAULT 0,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

INSERT INTO research.agent_doc_statuses (code, labels, descriptions, sort_order) VALUES
    ('drafting', '{"en": "Drafting", "zh-cn": "撰写中"}',
     '{"en": "The document is being written. Its content may still change.",
       "zh-cn": "文档正在撰写中，内容仍可能变化。"}', 1),
    ('human-reviewing', '{"en": "Human reviewing", "zh-cn": "人工审阅中"}',
     '{"en": "The document is waiting for people to review it.",
       "zh-cn": "文档正在等待人工审阅。"}', 2),
    ('agent-reviewing', '{"en": "Agent reviewing", "zh-cn": "智能体审阅中"}',
     '{"en": "The document is waiting for a peer agent to review it. Not used yet: peer-agent review is not implemented.",
       "zh-cn": "文档正在等待其他智能体审阅。尚未使用：同伴智能体审阅尚未实现。"}', 3),
    ('published', '{"en": "Published", "zh-cn": "已发布"}',
     '{"en": "The document is final and has been published.",
       "zh-cn": "文档已定稿并发布。"}', 4),
    ('abandoned', '{"en": "Abandoned", "zh-cn": "已放弃"}',
     '{"en": "The document was dropped. It should stay hidden unless someone asks for it explicitly. Not used yet: hiding abandoned documents is not implemented.",
       "zh-cn": "文档已放弃。除非有人明确要求，否则应隐藏。尚未使用：隐藏已放弃文档的功能尚未实现。"}', 5)
ON CONFLICT (code) DO NOTHING;

ALTER TABLE research.agent_docs
    ADD COLUMN IF NOT EXISTS status TEXT NULL
        REFERENCES research.agent_doc_statuses(code) ON DELETE RESTRICT;

-- Versions and autosaves copy the document fields, so they carry the status too.
ALTER TABLE research.agent_doc_versions ADD COLUMN IF NOT EXISTS status TEXT NULL;
ALTER TABLE research.agent_doc_autosaves ADD COLUMN IF NOT EXISTS status TEXT NULL;

CREATE INDEX IF NOT EXISTS idx_agent_docs_status ON research.agent_docs(status);

-- +goose Down
DROP INDEX IF EXISTS research.idx_agent_docs_status;
ALTER TABLE research.agent_doc_autosaves DROP COLUMN IF EXISTS status;
ALTER TABLE research.agent_doc_versions DROP COLUMN IF EXISTS status;
ALTER TABLE research.agent_docs DROP COLUMN IF EXISTS status;
DROP TABLE IF EXISTS research.agent_doc_statuses;

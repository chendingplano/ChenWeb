-- +goose Up
CREATE TABLE IF NOT EXISTS kb.desktop_app_categories (
    id         BIGSERIAL    PRIMARY KEY,
    slug       TEXT         NOT NULL UNIQUE,
    name       TEXT         NOT NULL,
    name_zh    TEXT         NOT NULL DEFAULT '',
    sort_order INTEGER      NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS kb.desktop_apps (
    id                      BIGSERIAL    PRIMARY KEY,
    app_key                 TEXT         NOT NULL UNIQUE,
    name                    TEXT         NOT NULL,
    name_zh                 TEXT         NOT NULL DEFAULT '',
    description             TEXT         NOT NULL DEFAULT '',
    description_zh          TEXT         NOT NULL DEFAULT '',
    desktop_app_category_id BIGINT       REFERENCES kb.desktop_app_categories(id) ON DELETE SET NULL,
    app_type                TEXT         NOT NULL DEFAULT 'link',
    href                    TEXT         NOT NULL DEFAULT '',
    widget_type             TEXT         NOT NULL DEFAULT '',
    icon                    TEXT         NOT NULL DEFAULT 'layers',
    color_gradient          TEXT         NOT NULL DEFAULT 'from-sky-400 to-blue-600',
    is_featured             BOOLEAN      NOT NULL DEFAULT FALSE,
    sort_order              INTEGER      NOT NULL DEFAULT 0,
    enabled                 BOOLEAN      NOT NULL DEFAULT TRUE,
    config                  JSONB        NOT NULL DEFAULT '{}'::jsonb,
    created_at              TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at              TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_desktop_apps_category_sort
    ON kb.desktop_apps (desktop_app_category_id, sort_order, id);

CREATE INDEX IF NOT EXISTS idx_desktop_apps_enabled_sort
    ON kb.desktop_apps (enabled, sort_order, id);

INSERT INTO kb.desktop_app_categories (slug, name, name_zh, sort_order) VALUES
    ('developer_tools', 'Developer Tools', '开发工具', 10),
    ('knowledge',       'Knowledge',       '知识库',   20),
    ('productivity',    'Productivity',    '效率工具', 30),
    ('utilities',       'Utilities',       '实用工具', 40)
ON CONFLICT (slug) DO NOTHING;

INSERT INTO kb.desktop_apps
    (app_key, name, name_zh, description, description_zh, desktop_app_category_id, app_type, href, widget_type, icon, color_gradient, is_featured, sort_order)
VALUES
    (
        'agent_docs',
        'Agent Docs',
        '智能体文档',
        'Browse and manage research diaries, devdocs, and bug reports.',
        '浏览和管理研究日志、开发文档和缺陷报告。',
        (SELECT id FROM kb.desktop_app_categories WHERE slug = 'developer_tools'),
        'link',
        '/development?view=research&child=research-diary',
        '',
        'notebook-text',
        'from-amber-400 to-orange-600',
        TRUE,
        10
    ),
    (
        'weather',
        'Weather',
        '天气',
        'Add a live weather widget to your desktop.',
        '在桌面添加实时天气小组件。',
        (SELECT id FROM kb.desktop_app_categories WHERE slug = 'utilities'),
        'widget',
        '',
        'weather',
        'cloud-sun',
        'from-sky-400 to-blue-600',
        TRUE,
        20
    ),
    (
        'calendar',
        'Calendar',
        '日历',
        'Add a monthly calendar widget to your desktop.',
        '在桌面添加月历小组件。',
        (SELECT id FROM kb.desktop_app_categories WHERE slug = 'productivity'),
        'widget',
        '',
        'calendar',
        'calendar-days',
        'from-rose-400 to-red-600',
        TRUE,
        30
    ),
    (
        'knowledge_base',
        'Knowledge Base',
        '知识库',
        'Browse and manage documents and artifacts.',
        '浏览和管理文档与产出物。',
        (SELECT id FROM kb.desktop_app_categories WHERE slug = 'knowledge'),
        'link',
        '/home3/knowledge',
        '',
        'book-open',
        'from-blue-400 to-indigo-600',
        TRUE,
        40
    ),
    (
        'development',
        'Development',
        '开发平台',
        'Grounded Q&A, research, and development tools.',
        '基于文档的问答、研究与开发工具。',
        (SELECT id FROM kb.desktop_app_categories WHERE slug = 'developer_tools'),
        'link',
        '/home3',
        '',
        'code-2',
        'from-indigo-400 to-violet-600',
        TRUE,
        50
    ),
    (
        'search_kb',
        'Search Knowledge Base',
        '搜索知识库',
        'Hybrid keyword and semantic search across documents.',
        '跨文档的关键词与语义混合搜索。',
        (SELECT id FROM kb.desktop_app_categories WHERE slug = 'knowledge'),
        'link',
        '/home3/knowledge?section=kb-llm-wiki&menu=knowledge-system',
        '',
        'search',
        'from-emerald-400 to-teal-600',
        TRUE,
        60
    ),
    (
        'doc_reviews',
        'Document Reviews',
        '文档审核',
        'Run and read document reviews with cited findings.',
        '运行并查看带引用的文档审核报告。',
        (SELECT id FROM kb.desktop_app_categories WHERE slug = 'productivity'),
        'link',
        '/home3/inputs',
        '',
        'file-check-2',
        'from-rose-400 to-pink-600',
        FALSE,
        70
    ),
    (
        'reference_graph',
        'Reference Graph',
        '引用图谱',
        'Explore document references as a knowledge graph.',
        '以知识图谱方式探索文档引用关系。',
        (SELECT id FROM kb.desktop_app_categories WHERE slug = 'knowledge'),
        'link',
        '/home3/reference-graph',
        '',
        'network',
        'from-cyan-400 to-sky-600',
        FALSE,
        80
    ),
    (
        'workflows',
        'Workflows',
        '工作流',
        'Automate multi-step document processing.',
        '自动化多步骤文档处理流程。',
        (SELECT id FROM kb.desktop_app_categories WHERE slug = 'productivity'),
        'link',
        '/home3',
        '',
        'workflow',
        'from-teal-400 to-emerald-600',
        FALSE,
        90
    ),
    (
        'agents',
        'Agents & Harness',
        '智能体与框架',
        'Build and run AI agents over your knowledge.',
        '在知识库之上构建和运行 AI 智能体。',
        (SELECT id FROM kb.desktop_app_categories WHERE slug = 'developer_tools'),
        'link',
        '/home3',
        '',
        'bot',
        'from-violet-400 to-purple-600',
        FALSE,
        100
    ),
    (
        'cdm_editor',
        'CDM Editor',
        'CDM 编辑器',
        'Author documents as meaning, rendered by Typst templates.',
        '按语义撰写文档，由 Typst 模板渲染。',
        (SELECT id FROM kb.desktop_app_categories WHERE slug = 'productivity'),
        'link',
        '/home3/cdm',
        '',
        'pen-line',
        'from-orange-400 to-amber-600',
        FALSE,
        110
    ),
    (
        'doc_viewer',
        'Document Viewer',
        '文档查看器',
        'Explore a document and its artifacts.',
        '浏览文档及其结构化产出物。',
        (SELECT id FROM kb.desktop_app_categories WHERE slug = 'knowledge'),
        'link',
        '/semos/doc-viewer',
        '',
        'file-search',
        'from-sky-400 to-cyan-600',
        FALSE,
        120
    )
ON CONFLICT (app_key) DO NOTHING;

-- +goose Down
DROP INDEX IF EXISTS kb.idx_desktop_apps_enabled_sort;
DROP INDEX IF EXISTS kb.idx_desktop_apps_category_sort;
DROP TABLE IF EXISTS kb.desktop_apps;
DROP TABLE IF EXISTS kb.desktop_app_categories;

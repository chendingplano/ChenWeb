-- +goose Up
CREATE SCHEMA IF NOT EXISTS research;

CREATE TABLE IF NOT EXISTS research.dev_plans (
    id          BIGSERIAL    PRIMARY KEY,
    name        TEXT         NOT NULL,
    title       TEXT         NOT NULL,
    subtitle    TEXT         NOT NULL DEFAULT '',
    plan_type   TEXT         NOT NULL DEFAULT 'feature',
    category    TEXT         NOT NULL DEFAULT '',
    description TEXT         NOT NULL DEFAULT '',
    priority    TEXT         NOT NULL DEFAULT 'medium',
    source      TEXT         NOT NULL DEFAULT '',
    status      TEXT         NOT NULL DEFAULT 'thoughts',
    semos_url   TEXT         NOT NULL DEFAULT '',
    creator     TEXT         NOT NULL,
    created_at  TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_dev_plans_status ON research.dev_plans(status);
CREATE INDEX IF NOT EXISTS idx_dev_plans_plan_type ON research.dev_plans(plan_type);
CREATE INDEX IF NOT EXISTS idx_dev_plans_updated_at ON research.dev_plans(updated_at DESC);

CREATE TABLE IF NOT EXISTS research.dev_plan_activities (
    id            BIGSERIAL    PRIMARY KEY,
    dev_plan_id   BIGINT       NOT NULL REFERENCES research.dev_plans(id) ON DELETE CASCADE,
    activity_type TEXT         NOT NULL,
    actor         TEXT         NOT NULL,
    content       TEXT         NOT NULL DEFAULT '',
    changes       JSONB        NOT NULL DEFAULT '{}'::jsonb,
    created_at    TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_dev_plan_activities_plan_id ON research.dev_plan_activities(dev_plan_id, created_at DESC);

-- +goose Down
DROP INDEX  IF EXISTS research.idx_dev_plan_activities_plan_id;
DROP TABLE  IF EXISTS research.dev_plan_activities;
DROP INDEX  IF EXISTS research.idx_dev_plans_updated_at;
DROP INDEX  IF EXISTS research.idx_dev_plans_plan_type;
DROP INDEX  IF EXISTS research.idx_dev_plans_status;
DROP TABLE  IF EXISTS research.dev_plans;

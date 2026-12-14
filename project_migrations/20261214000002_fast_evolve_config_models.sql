-- +goose Up
-- Add EvoTrias 3-role model configuration and search/plateau tuning columns.
ALTER TABLE fast_evolve_config
    ADD COLUMN IF NOT EXISTS init_explorer_model    TEXT             NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS task_executor_model    TEXT             NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS meta_guidance_model    TEXT             NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS p_exploit              DOUBLE PRECISION NOT NULL DEFAULT 0.7,
    ADD COLUMN IF NOT EXISTS inspiration_sample_num INT              NOT NULL DEFAULT 3,
    ADD COLUMN IF NOT EXISTS plateau_window         INT              NOT NULL DEFAULT 5,
    ADD COLUMN IF NOT EXISTS plateau_patience       INT              NOT NULL DEFAULT 4;

-- +goose Down
ALTER TABLE fast_evolve_config
    DROP COLUMN IF EXISTS plateau_patience,
    DROP COLUMN IF EXISTS plateau_window,
    DROP COLUMN IF EXISTS inspiration_sample_num,
    DROP COLUMN IF EXISTS p_exploit,
    DROP COLUMN IF EXISTS meta_guidance_model,
    DROP COLUMN IF EXISTS task_executor_model,
    DROP COLUMN IF EXISTS init_explorer_model;

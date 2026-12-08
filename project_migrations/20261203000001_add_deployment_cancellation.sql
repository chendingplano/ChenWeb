-- +goose Up
ALTER TABLE kb.deployments
    DROP CONSTRAINT IF EXISTS deployments_status_check,
    ADD CONSTRAINT deployments_status_check
        CHECK (status IN ('queued', 'running', 'succeeded', 'failed', 'cancelled'));

ALTER TABLE kb.deployment_steps
    DROP CONSTRAINT IF EXISTS deployment_steps_status_check,
    ADD CONSTRAINT deployment_steps_status_check
        CHECK (status IN ('pending', 'running', 'succeeded', 'failed', 'cancelled', 'skipped'));

-- +goose Down
UPDATE kb.deployment_steps SET status = 'failed' WHERE status = 'cancelled';
UPDATE kb.deployments SET status = 'failed' WHERE status = 'cancelled';

ALTER TABLE kb.deployment_steps
    DROP CONSTRAINT IF EXISTS deployment_steps_status_check,
    ADD CONSTRAINT deployment_steps_status_check
        CHECK (status IN ('pending', 'running', 'succeeded', 'failed', 'skipped'));

ALTER TABLE kb.deployments
    DROP CONSTRAINT IF EXISTS deployments_status_check,
    ADD CONSTRAINT deployments_status_check
        CHECK (status IN ('queued', 'running', 'succeeded', 'failed'));

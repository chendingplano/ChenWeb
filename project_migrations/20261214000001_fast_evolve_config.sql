-- +goose Up
-- Configuration for the FAST-Evolve / EvoTrias service documented in Agent Doc 20261214-01-service.
CREATE TABLE IF NOT EXISTS fast_evolve_config (
    scope                    TEXT PRIMARY KEY,
    host                     TEXT NOT NULL DEFAULT 'linux-96',
    ssh_host                 TEXT NOT NULL DEFAULT 'plano96',
    ssh_port                 INT  NOT NULL DEFAULT 8822,
    ssh_user                 TEXT NOT NULL DEFAULT 'cding',
    checkout_path            TEXT NOT NULL DEFAULT '/home/cding/ThirdParty/FAST-Evolve',
    venv_path                TEXT NOT NULL DEFAULT '/home/cding/ThirdParty/FAST-Evolve/.venv',
    workspace_root           TEXT NOT NULL DEFAULT '',
    coding_agent             TEXT NOT NULL DEFAULT 'claude',
    dashboard_host           TEXT NOT NULL DEFAULT '127.0.0.1',
    dashboard_port           INT  NOT NULL DEFAULT 4000,
    max_total_tasks          INT  NOT NULL DEFAULT 100,
    max_time_seconds         DOUBLE PRECISION NULL,
    lineage_root_number      INT  NOT NULL DEFAULT 4,
    max_concurrent_tasks     INT  NOT NULL DEFAULT 4,
    meta_evolve_enabled      BOOLEAN NOT NULL DEFAULT TRUE,
    guidance_num_to_generate INT  NOT NULL DEFAULT 3,
    guidance_max_uses        INT  NOT NULL DEFAULT 2,
    notes_enabled            BOOLEAN NOT NULL DEFAULT TRUE,
    warmup_tasks             INT  NOT NULL DEFAULT 10,
    created_at               TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at               TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- +goose Down
DROP TABLE IF EXISTS fast_evolve_config;

-- +goose Up
CREATE TABLE IF NOT EXISTS kb.paused_work_services (
    service TEXT PRIMARY KEY,
    paused BOOLEAN NOT NULL DEFAULT FALSE,
    CHECK (service IN ('doc-processor', 'pdf-parser'))
);
INSERT INTO kb.paused_work_services (service) VALUES ('doc-processor'), ('pdf-parser')
ON CONFLICT (service) DO NOTHING;

CREATE TABLE IF NOT EXISTS kb.paused_work_requests (
    id BIGSERIAL PRIMARY KEY,
    service TEXT NOT NULL REFERENCES kb.paused_work_services(service),
    stream TEXT NOT NULL,
    stream_sequence BIGINT NOT NULL,
    subject TEXT NOT NULL,
    payload BYTEA NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (service, stream, stream_sequence)
);
CREATE INDEX IF NOT EXISTS paused_work_requests_service_id_idx ON kb.paused_work_requests (service, id);

-- +goose Down
DROP TABLE IF EXISTS kb.paused_work_requests;
DROP TABLE IF EXISTS kb.paused_work_services;

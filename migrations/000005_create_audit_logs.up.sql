CREATE TYPE audit_action AS ENUM ('created', 'status_changed', 'deleted');

CREATE TABLE audit_logs (
    id         UUID         PRIMARY KEY DEFAULT uuidv7(),
    entity_id  UUID         NOT NULL,
    action     audit_action NOT NULL,
    actor      VARCHAR(50)  NOT NULL,
    actor_id   UUID         NULL,
    before     JSONB        NULL,
    after      JSONB        NULL,
    created_at TIMESTAMPTZ  NOT NULL DEFAULT now()
);

CREATE INDEX idx_audit_logs_entity
    ON audit_logs (entity_id, created_at DESC);

CREATE INDEX idx_audit_logs_action_created_at
    ON audit_logs (action, created_at DESC);

CREATE INDEX idx_audit_logs_created_at
    ON audit_logs (created_at DESC);

CREATE TABLE idempotency_keys (
    idempotency_key UUID         PRIMARY KEY,
    request_hash    VARCHAR(64)  NOT NULL,
    response_status SMALLINT     NULL,
    response_body   JSON         NULL,
    created_at      TIMESTAMPTZ  NOT NULL DEFAULT now(),
    expires_at      TIMESTAMPTZ  NOT NULL
);

CREATE INDEX idx_idempotency_keys_expires_at
    ON idempotency_keys (expires_at);

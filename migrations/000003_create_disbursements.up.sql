CREATE EXTENSION IF NOT EXISTS pg_trgm;

CREATE TYPE disbursement_status AS ENUM ('PENDING', 'APPROVED', 'REJECTED');

CREATE TABLE disbursements (
    id             UUID         PRIMARY KEY DEFAULT uuidv7(),
    recipient_name VARCHAR(150) NOT NULL,
    account_number VARCHAR(34)  NOT NULL,
    bank_code      VARCHAR(20)  NOT NULL,
    amount         BIGINT       NOT NULL,
    admin_fee      BIGINT       NOT NULL,
    note           TEXT         NULL,
    admin_note     TEXT         NULL,
    status         disbursement_status NOT NULL DEFAULT 'PENDING',
    created_by     UUID         NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    approved_by    UUID         NULL     REFERENCES users(id) ON DELETE RESTRICT,
    created_at     TIMESTAMPTZ  NOT NULL DEFAULT now(),
    updated_at     TIMESTAMPTZ  NOT NULL DEFAULT now(),
    deleted_at     TIMESTAMPTZ  NULL,

    CONSTRAINT disbursements_amount_min CHECK (amount >= 10000),
    CONSTRAINT disbursements_admin_fee_non_negative CHECK (admin_fee >= 0),
    CONSTRAINT disbursements_only_pending_deletable CHECK (
        deleted_at IS NULL OR status = 'PENDING'
    )
);

CREATE INDEX idx_disbursements_created_at
    ON disbursements (created_at DESC, id DESC)
    WHERE deleted_at IS NULL;

CREATE INDEX idx_disbursements_amount
    ON disbursements (amount DESC, id DESC)
    WHERE deleted_at IS NULL;

CREATE INDEX idx_disbursements_status_created_at
    ON disbursements (status, created_at DESC, id DESC)
    WHERE deleted_at IS NULL;

CREATE INDEX idx_disbursements_recipient_name_trgm
    ON disbursements USING GIN (recipient_name gin_trgm_ops)
    WHERE deleted_at IS NULL;

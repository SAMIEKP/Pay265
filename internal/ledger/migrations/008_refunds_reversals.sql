CREATE TABLE refunds (
    id UUID PRIMARY KEY,
    idempotency_key TEXT NOT NULL UNIQUE,
    original_transfer_id UUID NOT NULL REFERENCES transfers (id),
    payer_account_id UUID NOT NULL REFERENCES accounts (id),
    merchant_account_id UUID NOT NULL REFERENCES accounts (id),
    amount_tambala BIGINT NOT NULL CHECK (amount_tambala > 0),
    merchant_amount_tambala BIGINT NOT NULL CHECK (merchant_amount_tambala >= 0),
    platform_amount_tambala BIGINT NOT NULL CHECK (platform_amount_tambala >= 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (amount_tambala = merchant_amount_tambala + platform_amount_tambala)
);

CREATE TABLE refund_transfers (
    refund_id UUID NOT NULL REFERENCES refunds (id),
    transfer_id UUID NOT NULL UNIQUE REFERENCES transfers (id),
    source_account_id UUID NOT NULL REFERENCES accounts (id),
    amount_tambala BIGINT NOT NULL CHECK (amount_tambala > 0),
    PRIMARY KEY (refund_id, source_account_id)
);

CREATE TABLE merchant_refund_debts (
    id UUID PRIMARY KEY,
    refund_id UUID NOT NULL UNIQUE REFERENCES refunds (id),
    merchant_account_id UUID NOT NULL REFERENCES accounts (id),
    platform_float_account_id UUID NOT NULL REFERENCES accounts (id),
    amount_tambala BIGINT NOT NULL CHECK (amount_tambala > 0),
    outstanding_tambala BIGINT NOT NULL CHECK (outstanding_tambala >= 0 AND outstanding_tambala <= amount_tambala),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE reversal_requests (
    id UUID PRIMARY KEY,
    idempotency_key TEXT NOT NULL UNIQUE,
    original_transfer_id UUID NOT NULL REFERENCES transfers (id),
    sender_account_id UUID NOT NULL REFERENCES accounts (id),
    recipient_account_id UUID NOT NULL REFERENCES accounts (id),
    amount_tambala BIGINT NOT NULL CHECK (amount_tambala > 0),
    status TEXT NOT NULL CHECK (status IN ('pending', 'approved', 'rejected')),
    decided_by TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    decided_at TIMESTAMPTZ,
    CHECK ((status = 'pending' AND decided_at IS NULL) OR (status <> 'pending' AND decided_at IS NOT NULL))
);

CREATE INDEX reversal_requests_pending_recipient_idx
    ON reversal_requests (recipient_account_id, created_at)
    WHERE status = 'pending';

CREATE TABLE provider_payments (
    id UUID PRIMARY KEY,
    idempotency_key TEXT NOT NULL UNIQUE REFERENCES idempotency_keys (key),
    provider TEXT NOT NULL CHECK (provider IN ('airtel', 'mpamba', 'bank')),
    from_account_id UUID NOT NULL REFERENCES accounts (id),
    to_account_id UUID NOT NULL REFERENCES accounts (id),
    amount_tambala BIGINT NOT NULL CHECK (amount_tambala > 0),
    status TEXT NOT NULL CHECK (status IN ('pending', 'settling', 'settled')),
    transfer_id UUID REFERENCES transfers (id),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK ((status IN ('pending', 'settling') AND transfer_id IS NULL) OR (status = 'settled' AND transfer_id IS NOT NULL))
);

CREATE INDEX provider_payments_pending_idx
    ON provider_payments (updated_at)
    WHERE status = 'pending';

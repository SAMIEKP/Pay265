ALTER TABLE accounts ADD COLUMN pin_hash BYTEA;

CREATE TABLE ussd_pin_attempts (
    account_id UUID NOT NULL REFERENCES accounts (id),
    device_id TEXT NOT NULL CHECK (length(device_id) BETWEEN 8 AND 128),
    failed_attempts SMALLINT NOT NULL DEFAULT 0 CHECK (failed_attempts BETWEEN 0 AND 5),
    window_started_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    locked_until TIMESTAMPTZ,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (account_id, device_id)
);

ALTER TABLE accounts
    ADD COLUMN account_type TEXT NOT NULL DEFAULT 'user'
        CHECK (account_type IN ('user', 'merchant', 'provider_wallet', 'platform_float')),
    ADD COLUMN display_name TEXT NOT NULL DEFAULT '';

CREATE TABLE users (
    id UUID PRIMARY KEY,
    account_id UUID NOT NULL UNIQUE REFERENCES accounts (id),
    full_name TEXT NOT NULL,
    phone_e164 TEXT NOT NULL UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE merchants (
    id UUID PRIMARY KEY,
    account_id UUID NOT NULL UNIQUE REFERENCES accounts (id),
    merchant_code TEXT NOT NULL UNIQUE,
    display_name TEXT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('active', 'suspended')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE provider_wallets (
    id UUID PRIMARY KEY,
    account_id UUID NOT NULL UNIQUE REFERENCES accounts (id),
    provider TEXT NOT NULL CHECK (provider IN ('airtel', 'mpamba', 'bank')),
    wallet_reference TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (provider, wallet_reference)
);

CREATE TABLE ussd_problems (
    id UUID PRIMARY KEY,
    account_id UUID NOT NULL REFERENCES accounts (id),
    category TEXT NOT NULL CHECK (category IN ('payment', 'account', 'other')),
    description TEXT NOT NULL CHECK (length(description) BETWEEN 1 AND 1000),
    status TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'closed')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX ussd_problems_created_idx ON ussd_problems (created_at DESC);

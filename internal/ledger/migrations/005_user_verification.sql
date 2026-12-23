ALTER TABLE users
    ADD COLUMN verification_status TEXT NOT NULL DEFAULT 'verified'
        CHECK (verification_status IN ('pending', 'verified', 'needs_review')),
    ADD COLUMN verification_attempts SMALLINT NOT NULL DEFAULT 0
        CHECK (verification_attempts BETWEEN 0 AND 3),
    ADD COLUMN otp_hash BYTEA,
    ADD COLUMN otp_expires_at TIMESTAMPTZ;

ALTER TABLE provider_payments
    DROP CONSTRAINT provider_payments_status_check,
    DROP CONSTRAINT provider_payments_check;

ALTER TABLE provider_payments
    ADD CONSTRAINT provider_payments_status_check
        CHECK (status IN ('pending', 'paid', 'settling', 'settled')),
    ADD CONSTRAINT provider_payments_check
        CHECK ((status IN ('pending', 'paid', 'settling') AND transfer_id IS NULL) OR (status = 'settled' AND transfer_id IS NOT NULL));

CREATE INDEX provider_payments_paid_idx
    ON provider_payments (created_at, id)
    WHERE status = 'paid';

ALTER TABLE reversal_requests
    DROP CONSTRAINT reversal_requests_status_check;

ALTER TABLE reversal_requests
    ADD CONSTRAINT reversal_requests_status_check
        CHECK (status IN ('pending', 'approved', 'rejected', 'expired')),
    ADD COLUMN transfer_id UUID REFERENCES transfers (id);

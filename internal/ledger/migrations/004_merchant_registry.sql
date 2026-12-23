ALTER TABLE merchants DROP CONSTRAINT merchants_status_check;
ALTER TABLE merchants
    ADD CONSTRAINT merchants_status_check
        CHECK (status IN ('pending', 'active', 'suspended'));
ALTER TABLE merchants
    ADD COLUMN city TEXT NOT NULL DEFAULT 'Blantyre';

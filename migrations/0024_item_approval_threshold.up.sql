ALTER TABLE items
    ADD COLUMN approval_threshold_qty NUMERIC(14,4)
        CHECK (approval_threshold_qty IS NULL OR approval_threshold_qty >= 0);
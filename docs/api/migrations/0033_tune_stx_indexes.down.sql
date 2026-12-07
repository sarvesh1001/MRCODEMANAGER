DROP INDEX IF EXISTS idx_stx_company_batch_prefix;

CREATE INDEX IF NOT EXISTS idx_stx_batch_trgm
    ON stock_transactions USING gin (batch_no gin_trgm_ops)
    WHERE batch_no IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_stx_issued_to_name_trgm
    ON stock_transactions USING gin (issued_to_name gin_trgm_ops)
    WHERE issued_to_name IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_stx_reference_no_trgm
    ON stock_transactions USING gin (reference_no gin_trgm_ops)
    WHERE reference_no IS NOT NULL;
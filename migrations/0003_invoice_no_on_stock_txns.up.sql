ALTER TABLE stock_transactions
    ADD COLUMN IF NOT EXISTS invoice_no VARCHAR(100);

CREATE INDEX IF NOT EXISTS idx_stx_company_invoice
    ON stock_transactions (company_id, invoice_no, server_timestamp DESC)
    WHERE invoice_no IS NOT NULL;
ALTER TABLE stock_transactions
    ADD COLUMN cost_center_id UUID REFERENCES cost_centers(id) ON DELETE SET NULL;

CREATE INDEX idx_stx_company_cost_center
    ON stock_transactions (company_id, cost_center_id, server_timestamp DESC)
    WHERE cost_center_id IS NOT NULL;
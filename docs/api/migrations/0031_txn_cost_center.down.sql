DROP INDEX IF EXISTS idx_stx_company_cost_center;
ALTER TABLE stock_transactions DROP COLUMN IF EXISTS cost_center_id;
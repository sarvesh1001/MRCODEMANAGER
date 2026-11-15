DROP TRIGGER IF EXISTS trg_stx_no_delete ON stock_transactions;
DROP TRIGGER IF EXISTS trg_stx_no_update ON stock_transactions;
DROP FUNCTION IF EXISTS prevent_ledger_mutation();
DROP TABLE IF EXISTS stock_transactions;
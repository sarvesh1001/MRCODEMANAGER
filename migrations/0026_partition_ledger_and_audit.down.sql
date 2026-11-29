-- Restore non-partitioned stock_transactions and audit_log if rolling back
CREATE TABLE stock_transactions_unpart (LIKE stock_transactions INCLUDING DEFAULTS);
ALTER TABLE stock_transactions_unpart ADD PRIMARY KEY (id);
INSERT INTO stock_transactions_unpart SELECT * FROM stock_transactions;
DROP TABLE stock_transactions;
ALTER TABLE stock_transactions_unpart RENAME TO stock_transactions;
ALTER TABLE stock_transactions
    ADD FOREIGN KEY (company_id) REFERENCES companies(id) ON DELETE CASCADE,
    ADD FOREIGN KEY (godown_id) REFERENCES company_locations(id) ON DELETE RESTRICT,
    ADD FOREIGN KEY (item_id) REFERENCES items(id) ON DELETE RESTRICT,
    ADD FOREIGN KEY (user_id) REFERENCES company_users(user_id) ON DELETE RESTRICT,
    ADD FOREIGN KEY (reversal_of) REFERENCES stock_transactions(id) ON DELETE RESTRICT;
ALTER TABLE stock_take_lines
    ADD CONSTRAINT stock_take_lines_adjustment_txn_id_fkey
        FOREIGN KEY (adjustment_txn_id) REFERENCES stock_transactions(id) ON DELETE SET NULL;
CREATE TRIGGER trg_stx_no_update BEFORE UPDATE ON stock_transactions FOR EACH ROW EXECUTE FUNCTION prevent_ledger_mutation();
CREATE TRIGGER trg_stx_no_delete BEFORE DELETE ON stock_transactions FOR EACH ROW EXECUTE FUNCTION prevent_ledger_mutation();

CREATE TABLE audit_log_unpart (LIKE audit_log INCLUDING DEFAULTS);
ALTER TABLE audit_log_unpart ADD PRIMARY KEY (id);
INSERT INTO audit_log_unpart SELECT * FROM audit_log;
ALTER SEQUENCE audit_log_id_seq OWNED BY audit_log_unpart.id;
DROP TABLE audit_log;
ALTER TABLE audit_log_unpart RENAME TO audit_log;
CREATE TRIGGER trg_al_no_update BEFORE UPDATE ON audit_log FOR EACH ROW EXECUTE FUNCTION prevent_audit_mutation();
CREATE TRIGGER trg_al_no_delete BEFORE DELETE ON audit_log FOR EACH ROW EXECUTE FUNCTION prevent_audit_mutation();
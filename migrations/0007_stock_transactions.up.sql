CREATE TABLE stock_transactions (
    id                  UUID PRIMARY KEY,
    company_id          BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    godown_id           BIGINT NOT NULL REFERENCES company_locations(id) ON DELETE RESTRICT,
    item_id             UUID NOT NULL REFERENCES items(id) ON DELETE RESTRICT,

    txn_type            VARCHAR(20) NOT NULL
                        CHECK (txn_type IN ('opening', 'receipt', 'issue', 'return', 'adjustment', 'transfer_out', 'transfer_in')),

    quantity            NUMERIC(14,4) NOT NULL CHECK (quantity > 0),
    uom                 VARCHAR(20) NOT NULL,
    rate                NUMERIC(14,4),
    value               NUMERIC(14,2),

    issued_to_type      VARCHAR(20)
                        CHECK (issued_to_type IS NULL OR issued_to_type IN (
                            'person', 'line', 'machine', 'department', 'shift',
                            'supervisor', 'sample_room', 'maintenance', 'office',
                            'project', 'vendor', 'scrap'
                        )),
    issued_to_id        UUID,
    issued_to_name      VARCHAR(255),

    reason_code         VARCHAR(30)
                        CHECK (reason_code IS NULL OR reason_code IN (
                            'damaged', 'expired', 'over_issue', 'unknown', 'scrap',
                            'correction', 'return_to_vendor', 'wrong_item',
                            'unrecorded_issue', 'unrecorded_receipt', 'sample_use'
                        )),
    reference_no        VARCHAR(100),
    photo_url           TEXT,
    notes               TEXT,

    device_timestamp    TIMESTAMPTZ NOT NULL,
    server_timestamp    TIMESTAMPTZ NOT NULL DEFAULT now(),

    user_id             UUID NOT NULL REFERENCES company_users(user_id) ON DELETE RESTRICT,
    device_id           VARCHAR(256),

    reversal_of         UUID REFERENCES stock_transactions(id) ON DELETE RESTRICT,

    sync_status         VARCHAR(20) NOT NULL DEFAULT 'synced'
                        CHECK (sync_status IN ('pending', 'synced', 'rejected')),

    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),

    CONSTRAINT chk_adjustment_reason CHECK (
        txn_type <> 'adjustment' OR reason_code IS NOT NULL
    )
);

CREATE INDEX idx_stx_company_item_ts
    ON stock_transactions (company_id, item_id, server_timestamp DESC);
CREATE INDEX idx_stx_company_ts
    ON stock_transactions (company_id, server_timestamp DESC);
CREATE INDEX idx_stx_company_type_ts
    ON stock_transactions (company_id, txn_type, server_timestamp DESC);
CREATE INDEX idx_stx_company_godown_item
    ON stock_transactions (company_id, godown_id, item_id);
CREATE INDEX idx_stx_issued_to
    ON stock_transactions (company_id, issued_to_type, issued_to_id, server_timestamp DESC)
    WHERE issued_to_id IS NOT NULL;
CREATE INDEX idx_stx_user_ts
    ON stock_transactions (company_id, user_id, server_timestamp DESC);
CREATE INDEX idx_stx_reversal
    ON stock_transactions (reversal_of)
    WHERE reversal_of IS NOT NULL;

CREATE OR REPLACE FUNCTION prevent_ledger_mutation()
RETURNS TRIGGER AS $$
BEGIN
    RAISE EXCEPTION 'stock_transactions is append-only; use reversal entries (reversal_of) to correct'
        USING ERRCODE = '42501';
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER trg_stx_no_update
    BEFORE UPDATE ON stock_transactions
    FOR EACH ROW EXECUTE FUNCTION prevent_ledger_mutation();

CREATE TRIGGER trg_stx_no_delete
    BEFORE DELETE ON stock_transactions
    FOR EACH ROW EXECUTE FUNCTION prevent_ledger_mutation();
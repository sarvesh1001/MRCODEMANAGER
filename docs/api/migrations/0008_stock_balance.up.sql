CREATE TABLE stock_balance (
    company_id      BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    godown_id       BIGINT NOT NULL REFERENCES company_locations(id) ON DELETE CASCADE,
    item_id         UUID NOT NULL REFERENCES items(id) ON DELETE CASCADE,
    qty_on_hand     NUMERIC(14,4) NOT NULL DEFAULT 0,
    value_on_hand   NUMERIC(14,2) NOT NULL DEFAULT 0,
    last_txn_id     UUID,
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (company_id, godown_id, item_id)
);

CREATE INDEX idx_stock_balance_item ON stock_balance(company_id, item_id);
CREATE INDEX idx_stock_balance_low ON stock_balance(company_id, item_id)
    WHERE qty_on_hand <= 0;
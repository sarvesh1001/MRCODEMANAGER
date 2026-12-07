-- ============================================================
-- 0022: Real-time daily/monthly consumption aggregates (with
--       unpriced qty tracking), per-godown reorder_rules, and
--       denormalized item movement timestamps for dead-stock MIS.
-- ============================================================

CREATE TABLE daily_consumption (
    company_id            BIGINT        NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    day                   DATE          NOT NULL,
    item_id               UUID          NOT NULL REFERENCES items(id) ON DELETE CASCADE,
    godown_id             BIGINT        NOT NULL REFERENCES company_locations(id) ON DELETE CASCADE,
    cost_center_id        UUID          REFERENCES cost_centers(id) ON DELETE SET NULL,

    qty_issued            NUMERIC(14,4) NOT NULL DEFAULT 0,
    qty_returned          NUMERIC(14,4) NOT NULL DEFAULT 0,
    qty_adjusted          NUMERIC(14,4) NOT NULL DEFAULT 0,
    value_issued          NUMERIC(14,2) NOT NULL DEFAULT 0,
    value_returned        NUMERIC(14,2) NOT NULL DEFAULT 0,
    value_adjusted        NUMERIC(14,2) NOT NULL DEFAULT 0,

    unpriced_qty_issued   NUMERIC(14,4) NOT NULL DEFAULT 0,
    unpriced_qty_returned NUMERIC(14,4) NOT NULL DEFAULT 0,
    unpriced_qty_adjusted NUMERIC(14,4) NOT NULL DEFAULT 0,

    updated_at            TIMESTAMPTZ   NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX uq_daily_cons
    ON daily_consumption (
        company_id, day, item_id, godown_id,
        COALESCE(cost_center_id, '00000000-0000-0000-0000-000000000000'::uuid)
    );

CREATE INDEX idx_daily_cons_item_date
    ON daily_consumption (company_id, item_id, day DESC);

CREATE INDEX idx_daily_cons_cc_date
    ON daily_consumption (company_id, cost_center_id, day DESC)
    WHERE cost_center_id IS NOT NULL;

CREATE TABLE monthly_consumption (
    company_id            BIGINT        NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    month_start           DATE          NOT NULL,
    item_id               UUID          NOT NULL REFERENCES items(id) ON DELETE CASCADE,
    godown_id             BIGINT        NOT NULL REFERENCES company_locations(id) ON DELETE CASCADE,
    cost_center_id        UUID          REFERENCES cost_centers(id) ON DELETE SET NULL,

    qty_issued            NUMERIC(14,4) NOT NULL DEFAULT 0,
    qty_returned          NUMERIC(14,4) NOT NULL DEFAULT 0,
    qty_adjusted          NUMERIC(14,4) NOT NULL DEFAULT 0,
    value_issued          NUMERIC(14,2) NOT NULL DEFAULT 0,
    value_returned        NUMERIC(14,2) NOT NULL DEFAULT 0,
    value_adjusted        NUMERIC(14,2) NOT NULL DEFAULT 0,

    unpriced_qty_issued   NUMERIC(14,4) NOT NULL DEFAULT 0,
    unpriced_qty_returned NUMERIC(14,4) NOT NULL DEFAULT 0,
    unpriced_qty_adjusted NUMERIC(14,4) NOT NULL DEFAULT 0,

    updated_at            TIMESTAMPTZ   NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX uq_monthly_cons
    ON monthly_consumption (
        company_id, month_start, item_id, godown_id,
        COALESCE(cost_center_id, '00000000-0000-0000-0000-000000000000'::uuid)
    );

CREATE INDEX idx_monthly_cons_item
    ON monthly_consumption (company_id, item_id, month_start DESC);

CREATE INDEX idx_monthly_cons_cc
    ON monthly_consumption (company_id, cost_center_id, month_start DESC)
    WHERE cost_center_id IS NOT NULL;

CREATE TABLE reorder_rules (
    id              UUID          PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id      BIGINT        NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    item_id         UUID          NOT NULL REFERENCES items(id) ON DELETE CASCADE,
    godown_id       BIGINT        NOT NULL REFERENCES company_locations(id) ON DELETE CASCADE,

    reorder_point   NUMERIC(14,4) NOT NULL CHECK (reorder_point >= 0),
    max_level       NUMERIC(14,4),
    safety_stock    NUMERIC(14,4),
    lead_time_days  INTEGER,

    alert_enabled   BOOLEAN       NOT NULL DEFAULT true,
    last_alerted_at TIMESTAMPTZ,

    created_at      TIMESTAMPTZ   NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ   NOT NULL DEFAULT now(),

    UNIQUE (company_id, item_id, godown_id)
);

CREATE INDEX idx_rr_company_alert
    ON reorder_rules (company_id) WHERE alert_enabled = true;

CREATE INDEX idx_rr_item
    ON reorder_rules (company_id, item_id);

CREATE TRIGGER trg_reorder_rules_updated_at
    BEFORE UPDATE ON reorder_rules FOR EACH ROW EXECUTE FUNCTION set_updated_at();

ALTER TABLE items
    ADD COLUMN last_issued_at   TIMESTAMPTZ,
    ADD COLUMN last_received_at TIMESTAMPTZ;

CREATE INDEX idx_items_last_issued
    ON items (company_id, last_issued_at)
    WHERE is_active = true;
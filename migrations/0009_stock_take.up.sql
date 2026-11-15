CREATE TABLE stock_take_sessions (
    id                  UUID PRIMARY KEY,
    company_id          BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    godown_id           BIGINT NOT NULL REFERENCES company_locations(id) ON DELETE RESTRICT,
    started_by          UUID NOT NULL REFERENCES company_users(user_id),
    started_at          TIMESTAMPTZ NOT NULL,
    submitted_at        TIMESTAMPTZ,
    status              VARCHAR(20) NOT NULL DEFAULT 'open'
                        CHECK (status IN ('open', 'submitted', 'approved', 'rejected')),
    approved_by         UUID REFERENCES company_users(user_id),
    approved_at         TIMESTAMPTZ,
    rejected_by         UUID REFERENCES company_users(user_id),
    rejected_at         TIMESTAMPTZ,
    rejection_reason    TEXT,
    notes               TEXT,
    device_id           VARCHAR(256),
    device_timestamp    TIMESTAMPTZ NOT NULL,
    server_timestamp    TIMESTAMPTZ NOT NULL DEFAULT now(),
    uuid                UUID NOT NULL UNIQUE,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_sts_company_status ON stock_take_sessions(company_id, status);
CREATE INDEX idx_sts_company_godown ON stock_take_sessions(company_id, godown_id, started_at DESC);

CREATE TABLE stock_take_lines (
    id                  UUID PRIMARY KEY,
    session_id          UUID NOT NULL REFERENCES stock_take_sessions(id) ON DELETE CASCADE,
    item_id             UUID NOT NULL REFERENCES items(id) ON DELETE RESTRICT,
    expected_qty        NUMERIC(14,4) NOT NULL,
    counted_qty         NUMERIC(14,4) NOT NULL,
    variance_qty        NUMERIC(14,4) NOT NULL,
    reason_code         VARCHAR(30)
                        CHECK (reason_code IS NULL OR reason_code IN (
                            'damaged', 'expired', 'over_issue', 'unknown',
                            'scrap', 'correction', 'unrecorded_issue', 'unrecorded_receipt'
                        )),
    photo_url           TEXT,
    notes               TEXT,
    adjustment_txn_id   UUID REFERENCES stock_transactions(id) ON DELETE SET NULL,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (session_id, item_id),
    CONSTRAINT chk_variance_zero_or_reason CHECK (
        variance_qty = 0 OR reason_code IS NOT NULL
    )
);

CREATE INDEX idx_stl_session ON stock_take_lines(session_id);
CREATE INDEX idx_stl_item ON stock_take_lines(item_id);

CREATE TRIGGER trg_sts_updated_at
    BEFORE UPDATE ON stock_take_sessions
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();
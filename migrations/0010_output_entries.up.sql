CREATE TABLE output_entries (
    id                  UUID PRIMARY KEY,
    company_id          BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    line_id             UUID NOT NULL REFERENCES cost_centers(id) ON DELETE RESTRICT,
    entry_date          DATE NOT NULL,
    shift               VARCHAR(20),
    style_code          VARCHAR(50),
    quantity_produced   INTEGER NOT NULL CHECK (quantity_produced >= 0),
    quantity_rejected   INTEGER NOT NULL DEFAULT 0 CHECK (quantity_rejected >= 0),
    notes               TEXT,
    entered_by          UUID NOT NULL REFERENCES company_users(user_id),
    device_id           VARCHAR(256),
    device_timestamp    TIMESTAMPTZ NOT NULL,
    server_timestamp    TIMESTAMPTZ NOT NULL DEFAULT now(),
    uuid                UUID NOT NULL UNIQUE,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_oe_company_date ON output_entries(company_id, entry_date DESC);
CREATE INDEX idx_oe_company_line_date ON output_entries(company_id, line_id, entry_date DESC);
CREATE INDEX idx_oe_company_style_date
    ON output_entries(company_id, style_code, entry_date DESC)
    WHERE style_code IS NOT NULL;
CREATE UNIQUE INDEX uq_oe_line_date_shift_style
    ON output_entries(company_id, line_id, entry_date, COALESCE(shift, ''), COALESCE(style_code, ''));
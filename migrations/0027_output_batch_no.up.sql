ALTER TABLE output_entries
    ADD COLUMN batch_no VARCHAR(100);

DROP INDEX IF EXISTS uq_oe_line_date_shift_style;

CREATE UNIQUE INDEX uq_oe_line_date_shift_style_batch
    ON output_entries (
        company_id,
        line_id,
        entry_date,
        COALESCE(shift, ''),
        COALESCE(style_code, ''),
        COALESCE(batch_no, '')
    );

CREATE INDEX idx_oe_company_batch
    ON output_entries (company_id, batch_no, entry_date DESC)
    WHERE batch_no IS NOT NULL;
DROP INDEX IF EXISTS idx_oe_company_batch;
DROP INDEX IF EXISTS uq_oe_line_date_shift_style_batch;

CREATE UNIQUE INDEX uq_oe_line_date_shift_style
    ON output_entries (company_id, line_id, entry_date, COALESCE(shift, ''), COALESCE(style_code, ''));

ALTER TABLE output_entries
    DROP COLUMN IF EXISTS batch_no;
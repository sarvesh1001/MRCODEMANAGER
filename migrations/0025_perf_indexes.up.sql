CREATE INDEX IF NOT EXISTS idx_stx_batch_trgm
    ON stock_transactions USING gin (batch_no gin_trgm_ops)
    WHERE batch_no IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_stx_issued_to_name_trgm
    ON stock_transactions USING gin (issued_to_name gin_trgm_ops)
    WHERE issued_to_name IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_stx_reference_no_trgm
    ON stock_transactions USING gin (reference_no gin_trgm_ops)
    WHERE reference_no IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_stx_godown_item_batch
    ON stock_transactions (company_id, godown_id, item_id, batch_no)
    WHERE batch_no IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_stx_company_ts_id
    ON stock_transactions (company_id, server_timestamp DESC, id DESC);

CREATE INDEX IF NOT EXISTS idx_items_sku_trgm
    ON items USING gin (sku gin_trgm_ops)
    WHERE sku IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_items_qr_trgm
    ON items USING gin (qr_token gin_trgm_ops);

CREATE INDEX IF NOT EXISTS idx_sync_batches_company_processing
    ON sync_batches (company_id)
    WHERE status = 'processing';

CREATE INDEX IF NOT EXISTS idx_ds_revoked_cleanup
    ON device_sessions (revoked_at)
    WHERE revoked_at IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_notif_read_cleanup
    ON notifications (created_at)
    WHERE is_read = true;
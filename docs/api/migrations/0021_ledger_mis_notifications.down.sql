ALTER TABLE notifications DROP CONSTRAINT IF EXISTS notifications_type_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_type_check CHECK (
    type IN (
        'reorder', 'stock_out_risk', 'approval_request',
        'approval_result', 'weekly_summary',
        'variance_alert', 'expiry_alert', 'sync_failure'
    )
);

ALTER TABLE company_devices
    DROP COLUMN IF EXISTS push_token_updated_at,
    DROP COLUMN IF EXISTS push_token;

DROP INDEX IF EXISTS uq_persons_company_user;
ALTER TABLE persons DROP COLUMN IF EXISTS user_id;

DROP INDEX IF EXISTS idx_stx_company_batch;
ALTER TABLE stock_transactions
    DROP COLUMN IF EXISTS batch_no,
    DROP COLUMN IF EXISTS direction;
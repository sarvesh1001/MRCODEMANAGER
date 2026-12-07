DROP TABLE IF EXISTS bulk_setup_jobs;

ALTER TABLE notifications DROP CONSTRAINT IF EXISTS notifications_type_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_type_check CHECK (
    type IN (
        'reorder', 'stock_out_risk', 'approval_request',
        'approval_result', 'weekly_summary',
        'variance_alert', 'expiry_alert', 'sync_failure',
        'item_issued'
    )
);
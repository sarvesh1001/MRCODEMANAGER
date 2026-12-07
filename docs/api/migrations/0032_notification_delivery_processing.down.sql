DROP INDEX IF EXISTS idx_nd_processing_stale;

UPDATE notification_deliveries
SET status = 'pending'
WHERE status = 'processing';

ALTER TABLE notification_deliveries DROP CONSTRAINT IF EXISTS notification_deliveries_status_check;
ALTER TABLE notification_deliveries ADD CONSTRAINT notification_deliveries_status_check CHECK (
    status IN ('pending', 'sent', 'failed')
);

ALTER TABLE notification_deliveries
    DROP COLUMN IF EXISTS claimed_at;
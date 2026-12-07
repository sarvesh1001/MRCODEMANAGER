ALTER TABLE notification_deliveries
    ADD COLUMN claimed_at TIMESTAMPTZ;

ALTER TABLE notification_deliveries DROP CONSTRAINT IF EXISTS notification_deliveries_status_check;
ALTER TABLE notification_deliveries ADD CONSTRAINT notification_deliveries_status_check CHECK (
    status IN ('pending', 'processing', 'sent', 'failed')
);

CREATE INDEX idx_nd_processing_stale
    ON notification_deliveries (claimed_at)
    WHERE status = 'processing';
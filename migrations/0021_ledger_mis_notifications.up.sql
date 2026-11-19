-- ============================================================
-- 0021: Ledger direction & batch_no for MIS, person<->user link
--       for own-issue view + notifications, and push tokens.
-- ============================================================

-- 1. Unambiguous direction ('in'/'out') + batch_no on stock_transactions
ALTER TABLE stock_transactions
    ADD COLUMN direction VARCHAR(3) NOT NULL DEFAULT 'in'
        CHECK (direction IN ('in', 'out')),
    ADD COLUMN batch_no VARCHAR(100);

CREATE INDEX idx_stx_company_batch
    ON stock_transactions (company_id, batch_no, server_timestamp DESC)
    WHERE batch_no IS NOT NULL;

-- 2. Optional link from recipient person -> company_users login account
--    (lets listed workers view own issues & receive notifications)
ALTER TABLE persons
    ADD COLUMN user_id UUID REFERENCES company_users(user_id) ON DELETE SET NULL;

CREATE UNIQUE INDEX uq_persons_company_user
    ON persons (company_id, user_id)
    WHERE user_id IS NOT NULL;

-- 3. Push token storage on bound company devices
ALTER TABLE company_devices
    ADD COLUMN push_token            TEXT,
    ADD COLUMN push_token_updated_at TIMESTAMPTZ;

-- 4. Allow 'item_issued' notification type
ALTER TABLE notifications DROP CONSTRAINT IF EXISTS notifications_type_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_type_check CHECK (
    type IN (
        'reorder', 'stock_out_risk', 'approval_request',
        'approval_result', 'weekly_summary',
        'variance_alert', 'expiry_alert', 'sync_failure',
        'item_issued'
    )
);
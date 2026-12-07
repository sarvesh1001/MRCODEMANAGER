CREATE TABLE approval_requests (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id          BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    request_type        VARCHAR(30) NOT NULL
                        CHECK (request_type IN ('large_issue', 'adjustment', 'stock_take')),
    reference_type      VARCHAR(30) NOT NULL
                        CHECK (reference_type IN ('stock_transaction', 'stock_take_session')),
    reference_id        UUID NOT NULL,
    requested_by        UUID NOT NULL REFERENCES company_users(user_id),
    requested_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    status              VARCHAR(20) NOT NULL DEFAULT 'pending'
                        CHECK (status IN ('pending', 'approved', 'rejected', 'cancelled')),
    reviewed_by         UUID REFERENCES company_users(user_id),
    reviewed_at         TIMESTAMPTZ,
    rejection_reason    TEXT,
    notes               TEXT,
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_ar_company_status ON approval_requests(company_id, status);
CREATE INDEX idx_ar_company_ref ON approval_requests(company_id, reference_type, reference_id);
CREATE INDEX idx_ar_company_requested_by ON approval_requests(company_id, requested_by);

CREATE TRIGGER trg_ar_updated_at
    BEFORE UPDATE ON approval_requests
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE notifications (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id          BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    recipient_user_id   UUID REFERENCES company_users(user_id) ON DELETE CASCADE,
    type                VARCHAR(30) NOT NULL
                        CHECK (type IN ('reorder', 'stock_out_risk', 'approval_request',
                                        'approval_result', 'weekly_summary',
                                        'variance_alert', 'expiry_alert', 'sync_failure')),
    title               VARCHAR(255) NOT NULL,
    body                TEXT NOT NULL,
    payload             JSONB NOT NULL DEFAULT '{}'::jsonb,
    is_read             BOOLEAN NOT NULL DEFAULT false,
    read_at             TIMESTAMPTZ,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_notif_company_recipient_unread
    ON notifications(company_id, recipient_user_id, created_at DESC)
    WHERE is_read = false;
CREATE INDEX idx_notif_company_type
    ON notifications(company_id, type, created_at DESC);

CREATE TABLE notification_deliveries (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    notification_id     UUID NOT NULL REFERENCES notifications(id) ON DELETE CASCADE,
    channel             VARCHAR(20) NOT NULL
                        CHECK (channel IN ('push', 'in_app', 'whatsapp', 'sms')),
    status              VARCHAR(20) NOT NULL DEFAULT 'pending'
                        CHECK (status IN ('pending', 'sent', 'failed')),
    error_message       TEXT,
    provider_message_id VARCHAR(255),
    sent_at             TIMESTAMPTZ,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_nd_notification ON notification_deliveries(notification_id);
CREATE INDEX idx_nd_status_pending ON notification_deliveries(channel, created_at)
    WHERE status = 'pending';
CREATE TABLE bulk_setup_jobs (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id      BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    created_by      UUID NOT NULL REFERENCES company_users(user_id) ON DELETE CASCADE,
    kind            VARCHAR(30) NOT NULL CHECK (kind IN ('locations', 'employees')),
    status          VARCHAR(20) NOT NULL DEFAULT 'queued'
                    CHECK (status IN ('queued', 'processing', 'completed', 'failed')),
    total_rows      INT NOT NULL DEFAULT 0,
    inserted_count  INT NOT NULL DEFAULT 0,
    skipped_count   INT NOT NULL DEFAULT 0,
    failed_count    INT NOT NULL DEFAULT 0,
    payload_rows    JSONB NOT NULL DEFAULT '[]'::jsonb,
    errors          JSONB NOT NULL DEFAULT '[]'::jsonb,
    summary_message TEXT NOT NULL DEFAULT '',
    started_at      TIMESTAMPTZ,
    completed_at    TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_bsj_company_created ON bulk_setup_jobs(company_id, created_at DESC);
CREATE INDEX idx_bsj_status_queued ON bulk_setup_jobs(status, created_at ASC)
    WHERE status IN ('queued', 'processing');

CREATE TRIGGER trg_bsj_updated_at
    BEFORE UPDATE ON bulk_setup_jobs
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

ALTER TABLE notifications DROP CONSTRAINT IF EXISTS notifications_type_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_type_check CHECK (
    type IN (
        'reorder', 'stock_out_risk', 'approval_request',
        'approval_result', 'weekly_summary',
        'variance_alert', 'expiry_alert', 'sync_failure',
        'item_issued', 'bulk_setup_result'
    )
);
-- ============================================================================
-- 0002: Grant storekeeper line/ledger view permissions + ledger_export_jobs
-- ============================================================================

-- 1. Backfill store.department.view & store.issue.view_all for existing companies' storekeeper roles
INSERT INTO company_role_permissions (role_id, permission_id)
SELECT cr.role_id, p.permission_id
FROM company_roles cr
JOIN permissions p
  ON p.permission_name IN ('store.department.view', 'store.issue.view_all')
WHERE cr.role_name = 'storekeeper'
ON CONFLICT (role_id, permission_id) DO NOTHING;

-- 2. Index for filtering ledger/exports by recipient ID regardless of issued_to_type
CREATE INDEX IF NOT EXISTS idx_stx_company_issued_to_id
    ON stock_transactions (company_id, issued_to_id, server_timestamp DESC)
    WHERE issued_to_id IS NOT NULL;

-- 3. Async worker-based ledger PDF export jobs
CREATE TABLE ledger_export_jobs (
    id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id     BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    created_by     UUID NOT NULL REFERENCES company_users(user_id) ON DELETE CASCADE,
    godown_id      BIGINT REFERENCES company_locations(id) ON DELETE SET NULL,
    status         VARCHAR(20) NOT NULL DEFAULT 'queued'
                   CHECK (status IN ('queued', 'processing', 'ready', 'downloaded', 'expired', 'failed')),
    filters        JSONB NOT NULL DEFAULT '{}'::jsonb,
    include_prices BOOLEAN NOT NULL DEFAULT false,
    own_only       BOOLEAN NOT NULL DEFAULT false,
    file_path      TEXT,
    file_name      TEXT,
    file_size      BIGINT NOT NULL DEFAULT 0,
    row_count      INT NOT NULL DEFAULT 0,
    error_message  TEXT,
    started_at     TIMESTAMPTZ,
    completed_at   TIMESTAMPTZ,
    downloaded_at  TIMESTAMPTZ,
    expires_at     TIMESTAMPTZ,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_lej_company_user_created
    ON ledger_export_jobs (company_id, created_by, created_at DESC);

CREATE INDEX idx_lej_status_queued
    ON ledger_export_jobs (status, created_at ASC)
    WHERE status IN ('queued', 'processing');

CREATE INDEX idx_lej_cleanup
    ON ledger_export_jobs (expires_at)
    WHERE expires_at IS NOT NULL;

CREATE TRIGGER trg_lej_updated_at
    BEFORE UPDATE ON ledger_export_jobs
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();
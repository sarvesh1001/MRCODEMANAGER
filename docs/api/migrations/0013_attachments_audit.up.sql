CREATE TABLE attachments (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id          BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    entity_type         VARCHAR(30) NOT NULL
                        CHECK (entity_type IN ('stock_transaction', 'stock_take_line', 'item', 'user', 'company')),
    entity_id           UUID NOT NULL,
    s3_key              VARCHAR(512) NOT NULL,
    mime_type           VARCHAR(100),
    size_bytes          BIGINT,
    uploaded_by         UUID REFERENCES company_users(user_id) ON DELETE SET NULL,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_att_entity ON attachments(company_id, entity_type, entity_id);
CREATE INDEX idx_att_s3_key ON attachments(s3_key);

CREATE TABLE audit_log (
    id                  BIGSERIAL PRIMARY KEY,
    company_id          BIGINT REFERENCES companies(id) ON DELETE SET NULL,
    platform_admin_id   UUID REFERENCES platform_admin_users(admin_id) ON DELETE SET NULL,
    company_user_id     UUID REFERENCES company_users(user_id) ON DELETE SET NULL,
    device_id           VARCHAR(256),

    action              VARCHAR(100) NOT NULL,
    entity_type         VARCHAR(50) NOT NULL,
    entity_id           VARCHAR(100),

    before_json         JSONB,
    after_json          JSONB,

    ip_address          INET,
    user_agent          TEXT,

    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),

    CONSTRAINT chk_audit_actor CHECK (
        platform_admin_id IS NOT NULL OR company_user_id IS NOT NULL
    )
);

CREATE INDEX idx_al_company_time ON audit_log(company_id, created_at DESC)
    WHERE company_id IS NOT NULL;
CREATE INDEX idx_al_platform_admin_time ON audit_log(platform_admin_id, created_at DESC)
    WHERE platform_admin_id IS NOT NULL;
CREATE INDEX idx_al_company_user_time ON audit_log(company_user_id, created_at DESC)
    WHERE company_user_id IS NOT NULL;
CREATE INDEX idx_al_action ON audit_log(action, created_at DESC);
CREATE INDEX idx_al_entity ON audit_log(entity_type, entity_id, created_at DESC);

CREATE OR REPLACE FUNCTION prevent_audit_mutation()
RETURNS TRIGGER AS $$
BEGIN
    RAISE EXCEPTION 'audit_log is append-only'
        USING ERRCODE = '42501';
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER trg_al_no_update
    BEFORE UPDATE ON audit_log
    FOR EACH ROW EXECUTE FUNCTION prevent_audit_mutation();

CREATE TRIGGER trg_al_no_delete
    BEFORE DELETE ON audit_log
    FOR EACH ROW EXECUTE FUNCTION prevent_audit_mutation();
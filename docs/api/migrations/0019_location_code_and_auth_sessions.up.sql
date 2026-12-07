-- ============================================================
-- 0019: loc + code on company_locations, employee location
--       access control, and auth session tracking (JTI/admin).
-- ============================================================

-- 1. loc + code on company_locations (e.g. branch_code='YNR', code='1001')
ALTER TABLE company_locations
    ADD COLUMN branch_code VARCHAR(30);

CREATE UNIQUE INDEX uq_company_locations_branch_code
    ON company_locations (company_id, COALESCE(branch_code, ''), code)
    WHERE code IS NOT NULL;

CREATE INDEX idx_company_locations_branch
    ON company_locations (company_id, branch_code)
    WHERE active = true;

-- 2. Employee location scope + primary store/godown
ALTER TABLE company_employees
    ADD COLUMN primary_location_id BIGINT REFERENCES company_locations(id) ON DELETE SET NULL,
    ADD COLUMN location_access_scope TEXT NOT NULL DEFAULT 'all'
        CHECK (location_access_scope IN ('all', 'primary', 'selected'));

-- 3. Explicit per-store grants for 'selected' scope
CREATE TABLE employee_location_access (
    company_id   BIGINT NOT NULL,
    user_id      UUID   NOT NULL,
    location_id  BIGINT NOT NULL REFERENCES company_locations(id) ON DELETE CASCADE,
    access_level TEXT   NOT NULL DEFAULT 'view'
                 CHECK (access_level IN ('view', 'manage')),
    granted_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    granted_by   UUID,
    PRIMARY KEY (company_id, user_id, location_id),
    FOREIGN KEY (company_id, user_id)
        REFERENCES company_employees(company_id, user_id) ON DELETE CASCADE
);

CREATE INDEX idx_ela_location
    ON employee_location_access (company_id, location_id);

-- 4. JTI tracking on company device_sessions (for immediate access-token revocation)
ALTER TABLE device_sessions
    ADD COLUMN jti UUID;

CREATE INDEX idx_ds_jti
    ON device_sessions (jti)
    WHERE revoked_at IS NULL AND jti IS NOT NULL;

-- 5. Platform admin sessions (admin JWTs + refresh + revocation)
CREATE TABLE platform_admin_sessions (
    id                 UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    admin_id           UUID NOT NULL REFERENCES platform_admin_users(admin_id) ON DELETE CASCADE,
    device_id          VARCHAR(256) NOT NULL,
    jti                UUID NOT NULL UNIQUE,
    refresh_token_hash VARCHAR(128) NOT NULL UNIQUE,
    issued_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at         TIMESTAMPTZ NOT NULL,
    revoked_at         TIMESTAMPTZ,
    last_used_at       TIMESTAMPTZ,
    ip_address         INET,
    user_agent         TEXT
);

CREATE INDEX idx_pas_admin_active
    ON platform_admin_sessions (admin_id)
    WHERE revoked_at IS NULL;

CREATE INDEX idx_pas_expires
    ON platform_admin_sessions (expires_at)
    WHERE revoked_at IS NULL;
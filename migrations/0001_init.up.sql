-- ============================================================================
-- Consolidated Baseline Schema (Single ₹500/Location Per-Godown Plan)
-- ============================================================================

CREATE EXTENSION IF NOT EXISTS pg_trgm;

-- ----------------------------------------------------------------------------
-- Shared Trigger Functions
-- ----------------------------------------------------------------------------

CREATE OR REPLACE FUNCTION set_updated_at()
RETURNS TRIGGER AS $$
BEGIN
    NEW.updated_at = now();
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE OR REPLACE FUNCTION prevent_ledger_mutation()
RETURNS TRIGGER AS $$
BEGIN
    RAISE EXCEPTION 'stock_transactions is append-only; use reversal entries (reversal_of) to correct'
        USING ERRCODE = '42501';
END;
$$ LANGUAGE plpgsql;

CREATE OR REPLACE FUNCTION prevent_audit_mutation()
RETURNS TRIGGER AS $$
BEGIN
    RAISE EXCEPTION 'audit_log is append-only'
        USING ERRCODE = '42501';
END;
$$ LANGUAGE plpgsql;

-- ----------------------------------------------------------------------------
-- Plans (Pricing Catalog) — Single ₹500/Location Plan
-- ----------------------------------------------------------------------------

CREATE TABLE plans (
    code                        TEXT PRIMARY KEY,
    name                        TEXT NOT NULL,
    description                 TEXT,
    pricing_model               TEXT NOT NULL DEFAULT 'per_location'
                                CHECK (pricing_model IN ('flat', 'per_location')),
    price_monthly_inr           NUMERIC(10,2) NOT NULL DEFAULT 500,
    price_yearly_inr            NUMERIC(10,2) NOT NULL DEFAULT 6000,
    max_users                   INT NOT NULL,
    max_locations               INT NOT NULL, -- locations included per 1 paid unit (1 for per_location)
    max_items                   INT NOT NULL,
    trial_days                  INT NOT NULL DEFAULT 0,
    features                    JSONB NOT NULL DEFAULT '{}'::jsonb,
    is_public                   BOOLEAN NOT NULL DEFAULT true,
    display_order               INT NOT NULL DEFAULT 100,
    is_active                   BOOLEAN NOT NULL DEFAULT true,
    razorpay_plan_id_monthly    TEXT,
    razorpay_plan_id_yearly     TEXT,
    created_at                  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at                  TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT chk_plans_limits CHECK (
        (max_users     = -1 OR max_users     >= 1) AND
        (max_locations = -1 OR max_locations >= 1) AND
        (max_items     = -1 OR max_items     >= 1)
    )
);

CREATE TRIGGER trg_plans_updated_at
    BEFORE UPDATE ON plans
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

INSERT INTO plans (
    code, name, description, pricing_model,
    price_monthly_inr, price_yearly_inr,
    max_users, max_locations, max_items,
    trial_days, features, display_order
) VALUES (
    'store',
    'Store (Per Godown)',
    '₹500/month per godown — unlimited users & items, pay +₹500 per additional godown',
    'per_location',
    500, 6000,
    -1, 1, -1,
    30,
    '{"qr_scan":true,"leak_report":true,"reorder_alerts":true,
      "whatsapp_share":true,"multi_godown":true,"vendor_comparison":true,
      "stock_take":true}'::jsonb,
    100
) ON CONFLICT (code) DO NOTHING;

-- ----------------------------------------------------------------------------
-- Companies, Locations, Settings
-- ----------------------------------------------------------------------------

CREATE TABLE companies (
    id                      BIGSERIAL PRIMARY KEY,
    company_uuid            UUID NOT NULL UNIQUE DEFAULT gen_random_uuid(),
    name                    TEXT NOT NULL,
    slug                    TEXT NOT NULL UNIQUE,
    gstin                   TEXT,
    status                  TEXT NOT NULL DEFAULT 'trial'
                            CHECK (status IN ('trial', 'active', 'past_due', 'suspended', 'expired', 'closed')),
    plan                    TEXT NOT NULL DEFAULT 'store',
    purchased_locations     INT NOT NULL DEFAULT 1 CHECK (purchased_locations >= 1),
    trial_ends_at           TIMESTAMPTZ,
    contact_name            TEXT,
    contact_phone           TEXT,
    contact_email           TEXT,
    current_subscription_id UUID,
    max_users_override      INT,
    max_locations_override  INT,
    max_items_override      INT,
    subscription_status     TEXT,
    current_period_start    TIMESTAMPTZ,
    current_period_end      TIMESTAMPTZ,
    grace_period_ends_at    TIMESTAMPTZ,
    suspended_at            TIMESTAMPTZ,
    created_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_by              TEXT,
    CONSTRAINT fk_companies_plan_code
        FOREIGN KEY (plan) REFERENCES plans(code) ON UPDATE CASCADE,
    CONSTRAINT chk_companies_overrides CHECK (
        (max_users_override     IS NULL OR max_users_override     = -1 OR max_users_override     >= 1) AND
        (max_locations_override IS NULL OR max_locations_override = -1 OR max_locations_override >= 1) AND
        (max_items_override     IS NULL OR max_items_override     = -1 OR max_items_override     >= 1)
    )
);

CREATE INDEX idx_companies_status   ON companies(status);
CREATE INDEX idx_companies_plan     ON companies(plan);
CREATE INDEX idx_companies_expiring ON companies(current_period_end) WHERE status IN ('trial', 'active');
CREATE INDEX idx_companies_grace    ON companies(grace_period_ends_at) WHERE status = 'past_due';

CREATE TRIGGER trg_companies_updated_at
    BEFORE UPDATE ON companies
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE company_status_history (
    id          BIGSERIAL PRIMARY KEY,
    company_id  BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    from_status TEXT,
    to_status   TEXT NOT NULL,
    reason      TEXT,
    changed_by  TEXT,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_company_status_history_company
    ON company_status_history(company_id, created_at DESC);

CREATE TABLE company_locations (
    id          BIGSERIAL PRIMARY KEY,
    company_id  BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    name        TEXT NOT NULL,
    code        TEXT,
    branch_code VARCHAR(30),
    type        TEXT NOT NULL DEFAULT 'godown'
                CHECK (type IN ('godown', 'factory', 'office', 'warehouse')),
    address     TEXT,
    city        TEXT,
    state       TEXT,
    pincode     TEXT,
    is_default  BOOLEAN NOT NULL DEFAULT FALSE,
    active      BOOLEAN NOT NULL DEFAULT TRUE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (company_id, name)
);

CREATE INDEX idx_company_locations_company ON company_locations(company_id);
CREATE UNIQUE INDEX uq_company_locations_branch_code
    ON company_locations (company_id, COALESCE(branch_code, ''), code)
    WHERE code IS NOT NULL;
CREATE INDEX idx_company_locations_branch
    ON company_locations (company_id, branch_code)
    WHERE active = true;

CREATE TRIGGER trg_company_locations_updated_at
    BEFORE UPDATE ON company_locations
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE OR REPLACE FUNCTION enforce_company_location_limit()
RETURNS TRIGGER AS $$
DECLARE
    v_limit        INT;
    v_active_count INT;
BEGIN
    -- Only enforce when creating an active location or re-activating an inactive one
    IF NEW.active IS NOT TRUE THEN
        RETURN NEW;
    END IF;
    IF TG_OP = 'UPDATE' AND OLD.active IS TRUE AND NEW.company_id = OLD.company_id THEN
        RETURN NEW;
    END IF;

    -- Lock company row to prevent race conditions when adding godowns concurrently
    SELECT COALESCE(max_locations_override, purchased_locations)
      INTO v_limit
      FROM companies
     WHERE id = NEW.company_id
       FOR UPDATE;

    IF NOT FOUND OR v_limit = -1 THEN
        RETURN NEW;
    END IF;

    SELECT COUNT(*)::int
      INTO v_active_count
      FROM company_locations
     WHERE company_id = NEW.company_id
       AND active = true
       AND (TG_OP = 'INSERT' OR id <> NEW.id);

    IF v_active_count >= v_limit THEN
        RAISE EXCEPTION 'Godown limit reached (% of % allowed). Pay ₹500/month per additional godown to increase your limit.',
            v_active_count, v_limit
            USING ERRCODE = 'P0001';
    END IF;

    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER trg_company_locations_limit
    BEFORE INSERT OR UPDATE OF active, company_id ON company_locations
    FOR EACH ROW EXECUTE FUNCTION enforce_company_location_limit();

CREATE TABLE company_settings (
    company_id                BIGINT PRIMARY KEY REFERENCES companies(id) ON DELETE CASCADE,
    timezone                  TEXT NOT NULL DEFAULT 'Asia/Kolkata',
    currency                  TEXT NOT NULL DEFAULT 'INR',
    locale                    TEXT NOT NULL DEFAULT 'en',
    fy_start_month            SMALLINT NOT NULL DEFAULT 4,
    approval_threshold_amount NUMERIC(14,2),
    approval_threshold_qty    NUMERIC(14,3),
    settings_json             JSONB NOT NULL DEFAULT '{}'::jsonb,
    updated_at                TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- ----------------------------------------------------------------------------
-- Permissions & Platform Auth
-- ----------------------------------------------------------------------------

CREATE TABLE permissions (
    permission_id   UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    permission_name VARCHAR(100) NOT NULL UNIQUE,
    description     TEXT,
    category        VARCHAR(50)  NOT NULL,
    module          VARCHAR(50)  NOT NULL,
    scope           VARCHAR(20)  NOT NULL DEFAULT 'company'
                    CHECK (scope IN ('platform', 'company', 'both')),
    requires_tier   VARCHAR(20)  NOT NULL DEFAULT 'basic'
                    CHECK (requires_tier IN ('basic', 'store')),
    bit_index       INTEGER NOT NULL UNIQUE
                    CHECK (bit_index BETWEEN 0 AND 62),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_permissions_scope_module ON permissions(scope, module);

INSERT INTO permissions (permission_name, description, category, module, scope, requires_tier, bit_index)
VALUES
-- PLATFORM (15)
('platform.company.view',            'View companies',                 'company',      'platform', 'platform', 'basic', 0),
('platform.company.create',          'Create companies',               'company',      'platform', 'platform', 'basic', 1),
('platform.company.update',          'Update company details',         'company',      'platform', 'platform', 'basic', 2),
('platform.company.suspend',         'Suspend a company',              'company',      'platform', 'platform', 'basic', 3),
('platform.company.activate',        'Activate a company',             'company',      'platform', 'platform', 'basic', 4),
('platform.company.close',           'Close a company permanently',    'company',      'platform', 'platform', 'basic', 5),
('platform.company.impersonate',     'Log in as a company user',       'company',      'platform', 'platform', 'basic', 6),
('platform.subscription.view',       'View subscriptions',             'subscription', 'platform', 'platform', 'basic', 7),
('platform.subscription.manage',     'Manage subscriptions',           'subscription', 'platform', 'platform', 'basic', 8),
('platform.billing.view',            'View billing',                   'billing',      'platform', 'platform', 'basic', 9),
('platform.billing.manage',          'Manage billing',                 'billing',      'platform', 'platform', 'basic', 10),
('platform.admin_user.view',         'View platform admins',           'admin_user',   'platform', 'platform', 'basic', 11),
('platform.admin_user.manage',       'Manage platform admins',         'admin_user',   'platform', 'platform', 'basic', 12),
('platform.device.revoke',           'Revoke any device',              'device',       'platform', 'platform', 'basic', 13),
('platform.audit.view',              'View platform audit log',        'audit',        'platform', 'platform', 'basic', 14),
-- STORE — ITEMS/REFS (10)
('store.item.view',                  'View items',                     'item',         'store',    'company',  'basic', 15),
('store.item.create',                'Create items',                   'item',         'store',    'company',  'basic', 16),
('store.item.update',                'Update items',                   'item',         'store',    'company',  'basic', 17),
('store.item.delete',                'Delete items',                   'item',         'store',    'company',  'basic', 18),
('store.category.view',              'View categories',                'category',     'store',    'company',  'basic', 19),
('store.category.manage',            'Manage categories',              'category',     'store',    'company',  'basic', 20),
('store.godown.view',                'View godowns',                   'godown',       'store',    'company',  'basic', 21),
('store.godown.manage',              'Manage godowns',                 'godown',       'store',    'company',  'basic', 22),
('store.department.view',            'View departments / machines',    'department',   'store',    'company',  'basic', 23),
('store.department.manage',          'Manage departments / machines',  'department',   'store',    'company',  'basic', 24),
-- STORE — TRANSACTIONS (8)
('store.issue.create',               'Issue items',                    'issue',        'store',    'company',  'basic', 25),
('store.issue.view_own',             'View own issues',                'issue',        'store',    'company',  'basic', 26),
('store.issue.view_all',             'View all issues',                'issue',        'store',    'company',  'basic', 27),
('store.issue.approve',              'Approve large issues',           'issue',        'store',    'company',  'basic', 28),
('store.receive.create',             'Receive stock',                  'receive',      'store',    'company',  'basic', 29),
('store.return.create',              'Record returns',                 'return',       'store',    'company',  'basic', 30),
('store.adjustment.create',          'Create adjustments',             'adjustment',   'store',    'company',  'basic', 31),
('store.adjustment.approve',         'Approve adjustments',            'adjustment',   'store',    'company',  'basic', 32),
-- STORE — COUNT (3)
('store.count.create',               'Start / submit stock take',      'count',        'store',    'company',  'basic', 33),
('store.count.view_own',             'View own stock takes',           'count',        'store',    'company',  'basic', 34),
('store.count.approve',              'Approve stock takes',            'count',        'store',    'company',  'basic', 35),
-- STORE — OUTPUT (2)
('store.output.create',              'Enter production output',        'output',       'store',    'company',  'basic', 36),
('store.output.view',                'View production output',         'output',       'store',    'company',  'basic', 37),
-- STORE — REPORTS (6)
('store.consumption.view_own',       'View own consumption',           'consumption',  'store',    'company',  'basic', 38),
('store.consumption.view_all',       'View all consumption',           'consumption',  'store',    'company',  'basic', 39),
('store.report.leak',                'View leak report',               'report',       'store',    'company',  'basic', 40),
('store.report.consumption_per_unit','View consumption per unit',      'report',       'store',    'company',  'basic', 41),
('store.report.deadstock',           'View dead stock report',         'report',       'store',    'company',  'basic', 42),
('store.report.export',              'Export any report',              'report',       'store',    'company',  'basic', 43),
-- STORE — REORDER / VENDOR (4)
('store.reorder.view',               'View reorder alerts',            'reorder',      'store',    'company',  'basic', 44),
('store.reorder.manage',             'Manage reorder points',          'reorder',      'store',    'company',  'basic', 45),
('store.vendor.view',                'View vendors',                   'vendor',       'store',    'company',  'basic', 46),
('store.vendor.manage',              'Manage vendors',                 'vendor',       'store',    'company',  'basic', 47),
-- STORE — SETTINGS/ADMIN (6)
('store.user.view',                  'View company users',             'user',         'store',    'company',  'basic', 48),
('store.user.manage',                'Manage company users',           'user',         'store',    'company',  'basic', 49),
('store.device.view',                'View devices',                   'device',       'store',    'company',  'basic', 50),
('store.device.revoke',              'Revoke devices',                 'device',       'store',    'company',  'basic', 51),
('store.settings.view',              'View company settings',          'settings',     'store',    'company',  'basic', 52),
('store.settings.manage',            'Manage company settings',        'settings',     'store',    'company',  'basic', 53)
ON CONFLICT (permission_name) DO NOTHING;

CREATE TABLE platform_admin_roles (
    admin_role_id   UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    role_name       VARCHAR(100) NOT NULL UNIQUE,
    role_level      INTEGER NOT NULL DEFAULT 1000,
    role_type       INTEGER NOT NULL DEFAULT 1,
    is_system_role  BOOLEAN NOT NULL DEFAULT false,
    description     TEXT,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT check_admin_role_type CHECK (role_type IN (1, 2, 4)),
    CONSTRAINT unique_super_admin_role EXCLUDE USING btree (role_type WITH =) WHERE (role_type = 4)
);

CREATE TRIGGER trg_platform_admin_roles_updated_at
    BEFORE UPDATE ON platform_admin_roles
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE platform_admin_role_permissions (
    admin_role_id   UUID NOT NULL REFERENCES platform_admin_roles(admin_role_id) ON DELETE CASCADE,
    permission_id   UUID NOT NULL REFERENCES permissions(permission_id) ON DELETE CASCADE,
    granted_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    granted_by      UUID,
    PRIMARY KEY (admin_role_id, permission_id)
);

INSERT INTO platform_admin_roles (admin_role_id, role_name, role_level, role_type, is_system_role, description)
VALUES
  ('00000000-0000-0000-0000-000000000001', 'super_admin', 0,   4, true, 'Full platform access; only one'),
  ('00000000-0000-0000-0000-000000000002', 'operations',  100, 2, true, 'Day-to-day operations'),
  ('00000000-0000-0000-0000-000000000003', 'support',     500, 1, true, 'Read-only companies + revoke devices'),
  ('00000000-0000-0000-0000-000000000004', 'billing',     500, 1, true, 'Billing + subscriptions'),
  ('00000000-0000-0000-0000-000000000005', 'read_only',   900, 1, true, 'Read-only across the platform')
ON CONFLICT (role_name) DO NOTHING;

INSERT INTO platform_admin_role_permissions (admin_role_id, permission_id)
SELECT '00000000-0000-0000-0000-000000000001', permission_id
FROM permissions WHERE scope IN ('platform', 'both')
ON CONFLICT DO NOTHING;

INSERT INTO platform_admin_role_permissions (admin_role_id, permission_id)
SELECT '00000000-0000-0000-0000-000000000002', permission_id
FROM permissions
WHERE scope IN ('platform', 'both')
  AND permission_name NOT IN ('platform.company.impersonate', 'platform.billing.manage')
ON CONFLICT DO NOTHING;

INSERT INTO platform_admin_role_permissions (admin_role_id, permission_id)
SELECT '00000000-0000-0000-0000-000000000003', permission_id
FROM permissions
WHERE permission_name IN (
  'platform.company.view', 'platform.admin_user.view',
  'platform.device.revoke', 'platform.audit.view'
)
ON CONFLICT DO NOTHING;

INSERT INTO platform_admin_role_permissions (admin_role_id, permission_id)
SELECT '00000000-0000-0000-0000-000000000004', permission_id
FROM permissions
WHERE permission_name IN (
  'platform.company.view', 'platform.subscription.view',
  'platform.subscription.manage', 'platform.billing.view', 'platform.billing.manage'
)
ON CONFLICT DO NOTHING;

INSERT INTO platform_admin_role_permissions (admin_role_id, permission_id)
SELECT '00000000-0000-0000-0000-000000000005', permission_id
FROM permissions
WHERE permission_name IN (
  'platform.company.view', 'platform.admin_user.view', 'platform.audit.view'
)
ON CONFLICT DO NOTHING;

CREATE TABLE platform_admin_users (
    admin_id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    username                VARCHAR(100) NOT NULL UNIQUE,
    full_name               VARCHAR(255),
    full_name_encrypted     BYTEA,
    full_name_encrypted_dek TEXT,
    full_name_key_id        UUID,
    phone_hash              VARCHAR(128) NOT NULL,
    phone_encrypted         BYTEA NOT NULL,
    phone_encrypted_dek     TEXT NOT NULL,
    phone_key_id            UUID NOT NULL,
    password_hash           TEXT,
    password_updated_at     TIMESTAMPTZ,
    must_change_password    BOOLEAN NOT NULL DEFAULT false,
    admin_role_id           UUID NOT NULL REFERENCES platform_admin_roles(admin_role_id),
    role_type               INTEGER NOT NULL DEFAULT 1,
    reports_to              UUID REFERENCES platform_admin_users(admin_id),
    is_active               BOOLEAN NOT NULL DEFAULT true,
    failed_login_attempts   INTEGER NOT NULL DEFAULT 0,
    locked_until            TIMESTAMPTZ,
    last_login              TIMESTAMPTZ,
    created_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_by              UUID,
    CONSTRAINT uq_platform_admin_users_phone_hash UNIQUE (phone_hash),
    CONSTRAINT chk_pau_phone_hash_format CHECK (phone_hash ~ '^[a-f0-9]{64}$'),
    CONSTRAINT chk_pau_full_name_encryption_complete CHECK (
        (full_name_encrypted IS NULL AND full_name_encrypted_dek IS NULL AND full_name_key_id IS NULL)
        OR
        (full_name_encrypted IS NOT NULL AND full_name_encrypted_dek IS NOT NULL AND full_name_key_id IS NOT NULL)
    ),
    CONSTRAINT check_admin_user_role_type CHECK (role_type IN (1, 2, 4)),
    CONSTRAINT unique_super_admin_user EXCLUDE USING btree (role_type WITH =) WHERE (role_type = 4)
);

CREATE INDEX idx_platform_admin_users_phone_hash ON platform_admin_users(phone_hash);
CREATE INDEX idx_platform_admin_users_role ON platform_admin_users(admin_role_id);

CREATE TRIGGER trg_platform_admin_users_updated_at
    BEFORE UPDATE ON platform_admin_users
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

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

CREATE INDEX idx_pas_admin_active ON platform_admin_sessions (admin_id) WHERE revoked_at IS NULL;
CREATE INDEX idx_pas_expires      ON platform_admin_sessions (expires_at) WHERE revoked_at IS NULL;

-- ----------------------------------------------------------------------------
-- Company Auth & Team
-- ----------------------------------------------------------------------------

CREATE TABLE company_users (
    user_id                 UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    username                VARCHAR(100) NOT NULL,
    full_name               VARCHAR(255),
    full_name_encrypted     BYTEA,
    full_name_encrypted_dek TEXT,
    full_name_key_id        UUID,
    phone_hash              VARCHAR(128) NOT NULL,
    phone_encrypted         BYTEA NOT NULL,
    phone_encrypted_dek     TEXT NOT NULL,
    phone_key_id            UUID NOT NULL,
    password_hash           TEXT,
    password_updated_at     TIMESTAMPTZ,
    must_change_password    BOOLEAN NOT NULL DEFAULT false,
    failed_login_attempts   INTEGER NOT NULL DEFAULT 0,
    locked_until            TIMESTAMPTZ,
    is_active               BOOLEAN NOT NULL DEFAULT true,
    last_login              TIMESTAMPTZ,
    created_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT unique_company_user_username UNIQUE (username),
    CONSTRAINT uq_company_users_phone_hash UNIQUE (phone_hash),
    CONSTRAINT chk_cu_phone_hash_format CHECK (phone_hash ~ '^[a-f0-9]{64}$'),
    CONSTRAINT chk_cu_full_name_encryption_complete CHECK (
        (full_name_encrypted IS NULL AND full_name_encrypted_dek IS NULL AND full_name_key_id IS NULL)
        OR
        (full_name_encrypted IS NOT NULL AND full_name_encrypted_dek IS NOT NULL AND full_name_key_id IS NOT NULL)
    )
);

CREATE INDEX idx_company_users_phone_hash ON company_users(phone_hash);

CREATE TRIGGER trg_company_users_updated_at
    BEFORE UPDATE ON company_users
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE company_roles (
    role_id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id      BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    role_name       VARCHAR(100) NOT NULL,
    role_level      INTEGER NOT NULL DEFAULT 1000,
    is_system_role  BOOLEAN NOT NULL DEFAULT false,
    description     TEXT,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (company_id, role_name)
);

CREATE INDEX idx_company_roles_company ON company_roles(company_id);

CREATE TRIGGER trg_company_roles_updated_at
    BEFORE UPDATE ON company_roles
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE company_role_permissions (
    role_id       UUID NOT NULL REFERENCES company_roles(role_id) ON DELETE CASCADE,
    permission_id UUID NOT NULL REFERENCES permissions(permission_id) ON DELETE CASCADE,
    granted_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    granted_by    UUID,
    PRIMARY KEY (role_id, permission_id)
);

CREATE TABLE company_employees (
    company_id            BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    user_id               UUID   NOT NULL REFERENCES company_users(user_id) ON DELETE CASCADE,
    role_id               UUID   NOT NULL REFERENCES company_roles(role_id),
    employee_code         VARCHAR(100),
    primary_location_id   BIGINT REFERENCES company_locations(id) ON DELETE SET NULL,
    location_access_scope TEXT NOT NULL DEFAULT 'all'
                          CHECK (location_access_scope IN ('all', 'primary', 'selected')),
    is_active             BOOLEAN NOT NULL DEFAULT true,
    joined_at             TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (company_id, user_id)
);

CREATE INDEX idx_company_employees_user ON company_employees(user_id);
CREATE INDEX idx_company_employees_role ON company_employees(role_id);

CREATE TRIGGER trg_company_employees_updated_at
    BEFORE UPDATE ON company_employees
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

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

CREATE INDEX idx_ela_location ON employee_location_access (company_id, location_id);

-- ----------------------------------------------------------------------------
-- Reference Data (Vendors, Categories, Items, Cost Centers)
-- ----------------------------------------------------------------------------

CREATE TABLE vendors (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id  BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    name        VARCHAR(255) NOT NULL,
    phone       VARCHAR(30),
    gstin       VARCHAR(20),
    address     TEXT,
    is_active   BOOLEAN NOT NULL DEFAULT true,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (company_id, name)
);

CREATE INDEX idx_vendors_company ON vendors(company_id) WHERE is_active = true;

CREATE TRIGGER trg_vendors_updated_at
    BEFORE UPDATE ON vendors FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE categories (
    id                 UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id         BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    name               VARCHAR(100) NOT NULL,
    parent_id          UUID REFERENCES categories(id) ON DELETE SET NULL,
    default_item_class VARCHAR(20),
    default_issue_mode VARCHAR(20),
    display_order      INTEGER NOT NULL DEFAULT 100,
    is_active          BOOLEAN NOT NULL DEFAULT true,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (company_id, name)
);

CREATE INDEX idx_categories_company ON categories(company_id) WHERE is_active = true;
CREATE INDEX idx_categories_parent  ON categories(parent_id) WHERE parent_id IS NOT NULL;

CREATE TRIGGER trg_categories_updated_at
    BEFORE UPDATE ON categories FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE items (
    id                      UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id              BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    qr_token                VARCHAR(50) NOT NULL UNIQUE,
    sku                     VARCHAR(100),
    name                    VARCHAR(255) NOT NULL,
    short_name              VARCHAR(100),
    category_id             UUID REFERENCES categories(id) ON DELETE SET NULL,
    item_class              VARCHAR(20) NOT NULL DEFAULT 'overhead'
                            CHECK (item_class IN ('intensity', 'cadence', 'continuous', 'batch', 'overhead')),
    default_issue_mode      VARCHAR(20) NOT NULL DEFAULT 'department'
                            CHECK (default_issue_mode IN ('person', 'line', 'machine', 'department')),
    item_type               VARCHAR(20) NOT NULL DEFAULT 'consumable'
                            CHECK (item_type IN ('consumable', 'raw_material', 'finished_good', 'spare_part')),
    base_uom                VARCHAR(20) NOT NULL
                            CHECK (base_uom IN ('pcs', 'kg', 'g', 'litre', 'ml', 'metre', 'box', 'pack', 'roll', 'cone', 'drum', 'set')),
    issue_uom               VARCHAR(20) NOT NULL,
    conversion_factor       NUMERIC(14,6) NOT NULL DEFAULT 1 CHECK (conversion_factor > 0),
    grams_per_issue_unit    NUMERIC(14,4),
    pieces_per_issue_unit   INTEGER,
    reorder_point           NUMERIC(14,4) NOT NULL DEFAULT 0,
    min_level               NUMERIC(14,4),
    max_level               NUMERIC(14,4),
    safety_stock            NUMERIC(14,4),
    lead_time_days          INTEGER,
    approval_threshold_qty  NUMERIC(14,4)
                            CHECK (approval_threshold_qty IS NULL OR approval_threshold_qty >= 0),
    preferred_vendor_id     UUID REFERENCES vendors(id) ON DELETE SET NULL,
    last_purchase_rate      NUMERIC(14,4),
    moving_avg_rate         NUMERIC(14,4),
    shelf_life_days         INTEGER,
    default_qty             NUMERIC(14,4) DEFAULT 1,
    photo_url               TEXT,
    notes                   TEXT,
    last_issued_at          TIMESTAMPTZ,
    last_received_at        TIMESTAMPTZ,
    is_active               BOOLEAN NOT NULL DEFAULT true,
    created_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (company_id, name)
);

CREATE INDEX idx_items_company_active ON items(company_id) WHERE is_active = true;
CREATE INDEX idx_items_category       ON items(category_id) WHERE category_id IS NOT NULL;
CREATE INDEX idx_items_class          ON items(company_id, item_class) WHERE is_active = true;
CREATE INDEX idx_items_name_trgm      ON items USING gin (name gin_trgm_ops);
CREATE INDEX idx_items_sku_trgm       ON items USING gin (sku gin_trgm_ops) WHERE sku IS NOT NULL;
CREATE INDEX idx_items_qr_trgm        ON items USING gin (qr_token gin_trgm_ops);
CREATE INDEX idx_items_last_issued    ON items(company_id, last_issued_at) WHERE is_active = true;

CREATE TRIGGER trg_items_updated_at
    BEFORE UPDATE ON items FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE cost_centers (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id    BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    name          VARCHAR(255) NOT NULL,
    code          VARCHAR(50),
    type          VARCHAR(20) NOT NULL
                  CHECK (type IN ('department', 'line', 'machine', 'shift', 'office', 'maintenance')),
    parent_id     UUID REFERENCES cost_centers(id) ON DELETE SET NULL,
    display_order INTEGER NOT NULL DEFAULT 100,
    is_active     BOOLEAN NOT NULL DEFAULT true,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (company_id, type, name)
);

CREATE INDEX idx_cost_centers_company ON cost_centers(company_id) WHERE is_active = true;
CREATE INDEX idx_cost_centers_type    ON cost_centers(company_id, type) WHERE is_active = true;
CREATE INDEX idx_cost_centers_parent  ON cost_centers(parent_id) WHERE parent_id IS NOT NULL;

CREATE TRIGGER trg_cost_centers_updated_at
    BEFORE UPDATE ON cost_centers FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE item_vendors (
    item_id          UUID NOT NULL REFERENCES items(id) ON DELETE CASCADE,
    vendor_id        UUID NOT NULL REFERENCES vendors(id) ON DELETE CASCADE,
    last_rate        NUMERIC(14,4),
    last_purchase_at TIMESTAMPTZ,
    lead_time_days   INTEGER,
    is_preferred     BOOLEAN NOT NULL DEFAULT false,
    PRIMARY KEY (item_id, vendor_id)
);

-- ----------------------------------------------------------------------------
-- Stock Transactions (Append-only Ledger, Hash-Partitioned by company_id)
-- ----------------------------------------------------------------------------

CREATE TABLE stock_transactions (
    id                  UUID NOT NULL,
    company_id          BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    godown_id           BIGINT NOT NULL REFERENCES company_locations(id) ON DELETE RESTRICT,
    item_id             UUID NOT NULL REFERENCES items(id) ON DELETE RESTRICT,
    cost_center_id      UUID REFERENCES cost_centers(id) ON DELETE SET NULL,
    txn_type            VARCHAR(20) NOT NULL
                        CHECK (txn_type IN ('opening', 'receipt', 'issue', 'return', 'adjustment', 'transfer_out', 'transfer_in')),
    direction           VARCHAR(3) NOT NULL DEFAULT 'in'
                        CHECK (direction IN ('in', 'out')),
    quantity            NUMERIC(14,4) NOT NULL CHECK (quantity > 0),
    uom                 VARCHAR(20) NOT NULL,
    rate                NUMERIC(14,4),
    value               NUMERIC(14,2),
    issued_to_type      VARCHAR(20)
                        CHECK (issued_to_type IS NULL OR issued_to_type IN (
                            'person', 'line', 'machine', 'department', 'shift',
                            'supervisor', 'sample_room', 'maintenance', 'office',
                            'project', 'vendor', 'scrap'
                        )),
    issued_to_id        UUID,
    issued_to_name      VARCHAR(255),
    reason_code         VARCHAR(30)
                        CHECK (reason_code IS NULL OR reason_code IN (
                            'damaged', 'expired', 'over_issue', 'unknown', 'scrap',
                            'correction', 'return_to_vendor', 'wrong_item',
                            'unrecorded_issue', 'unrecorded_receipt', 'sample_use'
                        )),
    batch_no            VARCHAR(100),
    reference_no        VARCHAR(100),
    photo_url           TEXT,
    notes               TEXT,
    device_timestamp    TIMESTAMPTZ NOT NULL,
    server_timestamp    TIMESTAMPTZ NOT NULL DEFAULT now(),
    user_id             UUID NOT NULL REFERENCES company_users(user_id) ON DELETE RESTRICT,
    device_id           VARCHAR(256),
    reversal_of         UUID,
    sync_status         VARCHAR(20) NOT NULL DEFAULT 'synced'
                        CHECK (sync_status IN ('pending', 'synced', 'rejected')),
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (company_id, id),
    CONSTRAINT chk_adjustment_reason CHECK (
        txn_type <> 'adjustment' OR reason_code IS NOT NULL
    )
) PARTITION BY HASH (company_id);

CREATE TABLE stock_transactions_p0  PARTITION OF stock_transactions FOR VALUES WITH (MODULUS 16, REMAINDER 0);
CREATE TABLE stock_transactions_p1  PARTITION OF stock_transactions FOR VALUES WITH (MODULUS 16, REMAINDER 1);
CREATE TABLE stock_transactions_p2  PARTITION OF stock_transactions FOR VALUES WITH (MODULUS 16, REMAINDER 2);
CREATE TABLE stock_transactions_p3  PARTITION OF stock_transactions FOR VALUES WITH (MODULUS 16, REMAINDER 3);
CREATE TABLE stock_transactions_p4  PARTITION OF stock_transactions FOR VALUES WITH (MODULUS 16, REMAINDER 4);
CREATE TABLE stock_transactions_p5  PARTITION OF stock_transactions FOR VALUES WITH (MODULUS 16, REMAINDER 5);
CREATE TABLE stock_transactions_p6  PARTITION OF stock_transactions FOR VALUES WITH (MODULUS 16, REMAINDER 6);
CREATE TABLE stock_transactions_p7  PARTITION OF stock_transactions FOR VALUES WITH (MODULUS 16, REMAINDER 7);
CREATE TABLE stock_transactions_p8  PARTITION OF stock_transactions FOR VALUES WITH (MODULUS 16, REMAINDER 8);
CREATE TABLE stock_transactions_p9  PARTITION OF stock_transactions FOR VALUES WITH (MODULUS 16, REMAINDER 9);
CREATE TABLE stock_transactions_p10 PARTITION OF stock_transactions FOR VALUES WITH (MODULUS 16, REMAINDER 10);
CREATE TABLE stock_transactions_p11 PARTITION OF stock_transactions FOR VALUES WITH (MODULUS 16, REMAINDER 11);
CREATE TABLE stock_transactions_p12 PARTITION OF stock_transactions FOR VALUES WITH (MODULUS 16, REMAINDER 12);
CREATE TABLE stock_transactions_p13 PARTITION OF stock_transactions FOR VALUES WITH (MODULUS 16, REMAINDER 13);
CREATE TABLE stock_transactions_p14 PARTITION OF stock_transactions FOR VALUES WITH (MODULUS 16, REMAINDER 14);
CREATE TABLE stock_transactions_p15 PARTITION OF stock_transactions FOR VALUES WITH (MODULUS 16, REMAINDER 15);

ALTER TABLE stock_transactions
    ADD CONSTRAINT fk_stx_reversal
        FOREIGN KEY (company_id, reversal_of)
        REFERENCES stock_transactions(company_id, id) ON DELETE RESTRICT;

CREATE INDEX idx_stx_company_item_ts      ON stock_transactions (company_id, item_id, server_timestamp DESC);
CREATE INDEX idx_stx_company_ts           ON stock_transactions (company_id, server_timestamp DESC);
CREATE INDEX idx_stx_company_ts_id        ON stock_transactions (company_id, server_timestamp DESC, id DESC);
CREATE INDEX idx_stx_company_type_ts      ON stock_transactions (company_id, txn_type, server_timestamp DESC);
CREATE INDEX idx_stx_company_godown_item  ON stock_transactions (company_id, godown_id, item_id);
CREATE INDEX idx_stx_issued_to            ON stock_transactions (company_id, issued_to_type, issued_to_id, server_timestamp DESC) WHERE issued_to_id IS NOT NULL;
CREATE INDEX idx_stx_user_ts              ON stock_transactions (company_id, user_id, server_timestamp DESC);
CREATE INDEX idx_stx_reversal             ON stock_transactions (reversal_of) WHERE reversal_of IS NOT NULL;
CREATE INDEX idx_stx_company_batch        ON stock_transactions (company_id, batch_no, server_timestamp DESC) WHERE batch_no IS NOT NULL;
CREATE INDEX idx_stx_godown_item_batch    ON stock_transactions (company_id, godown_id, item_id, batch_no) WHERE batch_no IS NOT NULL;
CREATE INDEX idx_stx_company_cost_center  ON stock_transactions (company_id, cost_center_id, server_timestamp DESC) WHERE cost_center_id IS NOT NULL;
CREATE INDEX idx_stx_company_batch_prefix ON stock_transactions (company_id, batch_no text_pattern_ops) WHERE batch_no IS NOT NULL;

CREATE TRIGGER trg_stx_no_update
    BEFORE UPDATE ON stock_transactions
    FOR EACH ROW EXECUTE FUNCTION prevent_ledger_mutation();

CREATE TRIGGER trg_stx_no_delete
    BEFORE DELETE ON stock_transactions
    FOR EACH ROW EXECUTE FUNCTION prevent_ledger_mutation();

-- ----------------------------------------------------------------------------
-- Stock Balance, Stock Take, Output Entries
-- ----------------------------------------------------------------------------

CREATE TABLE stock_balance (
    company_id    BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    godown_id     BIGINT NOT NULL REFERENCES company_locations(id) ON DELETE CASCADE,
    item_id       UUID NOT NULL REFERENCES items(id) ON DELETE CASCADE,
    qty_on_hand   NUMERIC(14,4) NOT NULL DEFAULT 0,
    value_on_hand NUMERIC(14,2) NOT NULL DEFAULT 0,
    last_txn_id   UUID,
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (company_id, godown_id, item_id)
);

CREATE INDEX idx_stock_balance_item ON stock_balance(company_id, item_id);
CREATE INDEX idx_stock_balance_low  ON stock_balance(company_id, item_id) WHERE qty_on_hand <= 0;

CREATE TABLE stock_take_sessions (
    id               UUID PRIMARY KEY,
    company_id       BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    godown_id        BIGINT NOT NULL REFERENCES company_locations(id) ON DELETE RESTRICT,
    started_by       UUID NOT NULL REFERENCES company_users(user_id),
    started_at       TIMESTAMPTZ NOT NULL,
    submitted_at     TIMESTAMPTZ,
    status           VARCHAR(20) NOT NULL DEFAULT 'open'
                     CHECK (status IN ('open', 'submitted', 'approved', 'rejected')),
    approved_by      UUID REFERENCES company_users(user_id),
    approved_at      TIMESTAMPTZ,
    rejected_by      UUID REFERENCES company_users(user_id),
    rejected_at      TIMESTAMPTZ,
    rejection_reason TEXT,
    notes            TEXT,
    device_id        VARCHAR(256),
    device_timestamp TIMESTAMPTZ NOT NULL,
    server_timestamp TIMESTAMPTZ NOT NULL DEFAULT now(),
    uuid             UUID NOT NULL UNIQUE,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_sts_company_status ON stock_take_sessions(company_id, status);
CREATE INDEX idx_sts_company_godown ON stock_take_sessions(company_id, godown_id, started_at DESC);

CREATE TRIGGER trg_sts_updated_at
    BEFORE UPDATE ON stock_take_sessions
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE stock_take_lines (
    id                UUID PRIMARY KEY,
    session_id        UUID NOT NULL REFERENCES stock_take_sessions(id) ON DELETE CASCADE,
    item_id           UUID NOT NULL REFERENCES items(id) ON DELETE RESTRICT,
    expected_qty      NUMERIC(14,4) NOT NULL,
    counted_qty       NUMERIC(14,4) NOT NULL,
    variance_qty      NUMERIC(14,4) NOT NULL,
    reason_code       VARCHAR(30)
                      CHECK (reason_code IS NULL OR reason_code IN (
                          'damaged', 'expired', 'over_issue', 'unknown',
                          'scrap', 'correction', 'unrecorded_issue', 'unrecorded_receipt'
                      )),
    photo_url         TEXT,
    notes             TEXT,
    adjustment_txn_id UUID,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (session_id, item_id),
    CONSTRAINT chk_variance_zero_or_reason CHECK (
        variance_qty = 0 OR reason_code IS NOT NULL
    )
);

CREATE INDEX idx_stl_session ON stock_take_lines(session_id);
CREATE INDEX idx_stl_item    ON stock_take_lines(item_id);

CREATE TABLE output_entries (
    id                UUID PRIMARY KEY,
    company_id        BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    line_id           UUID NOT NULL REFERENCES cost_centers(id) ON DELETE RESTRICT,
    entry_date        DATE NOT NULL,
    shift             VARCHAR(20),
    style_code        VARCHAR(50),
    batch_no          VARCHAR(100),
    quantity_produced INTEGER NOT NULL CHECK (quantity_produced >= 0),
    quantity_rejected INTEGER NOT NULL DEFAULT 0 CHECK (quantity_rejected >= 0),
    notes             TEXT,
    entered_by        UUID NOT NULL REFERENCES company_users(user_id),
    device_id         VARCHAR(256),
    device_timestamp  TIMESTAMPTZ NOT NULL,
    server_timestamp  TIMESTAMPTZ NOT NULL DEFAULT now(),
    uuid              UUID NOT NULL UNIQUE,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_oe_company_date       ON output_entries(company_id, entry_date DESC);
CREATE INDEX idx_oe_company_line_date  ON output_entries(company_id, line_id, entry_date DESC);
CREATE INDEX idx_oe_company_style_date ON output_entries(company_id, style_code, entry_date DESC) WHERE style_code IS NOT NULL;
CREATE INDEX idx_oe_company_batch      ON output_entries(company_id, batch_no, entry_date DESC) WHERE batch_no IS NOT NULL;
CREATE UNIQUE INDEX uq_oe_line_date_shift_style_batch
    ON output_entries (
        company_id,
        line_id,
        entry_date,
        COALESCE(shift, ''),
        COALESCE(style_code, ''),
        COALESCE(batch_no, '')
    );

-- ----------------------------------------------------------------------------
-- Approvals & Notifications
-- ----------------------------------------------------------------------------

CREATE TABLE approval_requests (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id       BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    request_type     VARCHAR(30) NOT NULL
                     CHECK (request_type IN ('large_issue', 'adjustment', 'stock_take')),
    reference_type   VARCHAR(30) NOT NULL
                     CHECK (reference_type IN ('stock_transaction', 'stock_take_session')),
    reference_id     UUID NOT NULL,
    requested_by     UUID NOT NULL REFERENCES company_users(user_id),
    requested_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    status           VARCHAR(20) NOT NULL DEFAULT 'pending'
                     CHECK (status IN ('pending', 'approved', 'rejected', 'cancelled')),
    reviewed_by      UUID REFERENCES company_users(user_id),
    reviewed_at      TIMESTAMPTZ,
    rejection_reason TEXT,
    notes            TEXT,
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_ar_company_status       ON approval_requests(company_id, status);
CREATE INDEX idx_ar_company_ref          ON approval_requests(company_id, reference_type, reference_id);
CREATE INDEX idx_ar_company_requested_by ON approval_requests(company_id, requested_by);

CREATE TRIGGER trg_ar_updated_at
    BEFORE UPDATE ON approval_requests
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE notifications (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id        BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    recipient_user_id UUID REFERENCES company_users(user_id) ON DELETE CASCADE,
    type              VARCHAR(30) NOT NULL
                      CHECK (type IN (
                          'reorder', 'stock_out_risk', 'approval_request',
                          'approval_result', 'weekly_summary',
                          'variance_alert', 'expiry_alert', 'sync_failure',
                          'item_issued', 'bulk_setup_result'
                      )),
    title             VARCHAR(255) NOT NULL,
    body              TEXT NOT NULL,
    payload           JSONB NOT NULL DEFAULT '{}'::jsonb,
    is_read           BOOLEAN NOT NULL DEFAULT false,
    read_at           TIMESTAMPTZ,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_notif_company_recipient_unread
    ON notifications(company_id, recipient_user_id, created_at DESC)
    WHERE is_read = false;
CREATE INDEX idx_notif_company_type ON notifications(company_id, type, created_at DESC);
CREATE INDEX idx_notif_read_cleanup ON notifications(created_at) WHERE is_read = true;

CREATE TABLE notification_deliveries (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    notification_id     UUID NOT NULL REFERENCES notifications(id) ON DELETE CASCADE,
    channel             VARCHAR(20) NOT NULL
                        CHECK (channel IN ('push', 'in_app', 'whatsapp', 'sms')),
    status              VARCHAR(20) NOT NULL DEFAULT 'pending'
                        CHECK (status IN ('pending', 'processing', 'sent', 'failed')),
    claimed_at          TIMESTAMPTZ,
    error_message       TEXT,
    provider_message_id VARCHAR(255),
    sent_at             TIMESTAMPTZ,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_nd_notification     ON notification_deliveries(notification_id);
CREATE INDEX idx_nd_status_pending   ON notification_deliveries(channel, created_at) WHERE status = 'pending';
CREATE INDEX idx_nd_processing_stale ON notification_deliveries(claimed_at) WHERE status = 'processing';

-- ----------------------------------------------------------------------------
-- Devices, Sessions, OTP, MPIN
-- ----------------------------------------------------------------------------

CREATE TABLE company_devices (
    id                    VARCHAR(256) PRIMARY KEY,
    company_id            BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    user_id               UUID REFERENCES company_users(user_id) ON DELETE SET NULL,
    platform              VARCHAR(20) NOT NULL CHECK (platform IN ('android', 'ios', 'web')),
    device_name           VARCHAR(255),
    app_version           VARCHAR(50),
    os_version            VARCHAR(50),
    push_token            TEXT,
    push_token_updated_at TIMESTAMPTZ,
    bound_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    revoked_at            TIMESTAMPTZ,
    revoked_by            UUID REFERENCES platform_admin_users(admin_id),
    revoke_reason         TEXT
);

CREATE INDEX idx_cd_company ON company_devices(company_id) WHERE revoked_at IS NULL;
CREATE INDEX idx_cd_user    ON company_devices(user_id) WHERE revoked_at IS NULL;

CREATE TABLE device_sessions (
    id                 UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    device_id          VARCHAR(256) NOT NULL REFERENCES company_devices(id) ON DELETE CASCADE,
    user_id            UUID NOT NULL REFERENCES company_users(user_id) ON DELETE CASCADE,
    company_id         BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    jti                UUID,
    refresh_token_hash VARCHAR(128) NOT NULL,
    issued_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at         TIMESTAMPTZ NOT NULL,
    revoked_at         TIMESTAMPTZ,
    last_used_at       TIMESTAMPTZ,
    ip_address         INET,
    user_agent         TEXT
);

CREATE INDEX idx_ds_refresh_hash    ON device_sessions(refresh_token_hash) WHERE revoked_at IS NULL;
CREATE INDEX idx_ds_user_active     ON device_sessions(user_id) WHERE revoked_at IS NULL;
CREATE INDEX idx_ds_expires         ON device_sessions(expires_at) WHERE revoked_at IS NULL;
CREATE INDEX idx_ds_jti             ON device_sessions(jti) WHERE revoked_at IS NULL AND jti IS NOT NULL;
CREATE INDEX idx_ds_revoked_cleanup ON device_sessions(revoked_at) WHERE revoked_at IS NOT NULL;

CREATE TABLE otp_requests (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    phone_hash          VARCHAR(128) NOT NULL,
    phone_encrypted     BYTEA NOT NULL,
    phone_encrypted_dek TEXT NOT NULL,
    phone_key_id        UUID NOT NULL,
    otp_hash            VARCHAR(128) NOT NULL,
    purpose             VARCHAR(20) NOT NULL DEFAULT 'login'
                        CHECK (purpose IN ('login', 'mpin_reset', 'device_bind')),
    attempts            INTEGER NOT NULL DEFAULT 0,
    max_attempts        INTEGER NOT NULL DEFAULT 3,
    expires_at          TIMESTAMPTZ NOT NULL,
    verified_at         TIMESTAMPTZ,
    consumed_at         TIMESTAMPTZ,
    ip_address          INET,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_otp_phone_hash_active
    ON otp_requests(phone_hash, created_at DESC)
    WHERE consumed_at IS NULL;

CREATE TABLE mpin_attempts (
    id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id        UUID NOT NULL REFERENCES company_users(user_id) ON DELETE CASCADE,
    device_id      VARCHAR(256),
    success        BOOLEAN NOT NULL,
    failure_reason VARCHAR(100),
    ip_address     INET,
    attempted_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_ma_user_time ON mpin_attempts(user_id, attempted_at DESC);
CREATE INDEX idx_ma_failed    ON mpin_attempts(user_id, attempted_at DESC) WHERE success = false;

-- ----------------------------------------------------------------------------
-- Attachments, Audit Log (Range-Partitioned), Idempotency
-- ----------------------------------------------------------------------------

CREATE TABLE attachments (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id  BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    entity_type VARCHAR(30) NOT NULL
                CHECK (entity_type IN ('stock_transaction', 'stock_take_line', 'item', 'user', 'company')),
    entity_id   UUID NOT NULL,
    s3_key      VARCHAR(512) NOT NULL,
    mime_type   VARCHAR(100),
    size_bytes  BIGINT,
    uploaded_by UUID REFERENCES company_users(user_id) ON DELETE SET NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_att_entity ON attachments(company_id, entity_type, entity_id);
CREATE INDEX idx_att_s3_key ON attachments(s3_key);

CREATE TABLE audit_log (
    id                BIGSERIAL NOT NULL,
    company_id        BIGINT REFERENCES companies(id) ON DELETE SET NULL,
    platform_admin_id UUID REFERENCES platform_admin_users(admin_id) ON DELETE SET NULL,
    company_user_id   UUID REFERENCES company_users(user_id) ON DELETE SET NULL,
    device_id         VARCHAR(256),
    action            VARCHAR(100) NOT NULL,
    entity_type       VARCHAR(50) NOT NULL,
    entity_id         VARCHAR(100),
    before_json       JSONB,
    after_json        JSONB,
    ip_address        INET,
    user_agent        TEXT,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (id, created_at),
    CONSTRAINT chk_audit_actor CHECK (
        platform_admin_id IS NOT NULL OR company_user_id IS NOT NULL
    )
) PARTITION BY RANGE (created_at);

CREATE TABLE audit_log_2025    PARTITION OF audit_log FOR VALUES FROM ('2025-01-01 00:00:00+00') TO ('2026-01-01 00:00:00+00');
CREATE TABLE audit_log_2026    PARTITION OF audit_log FOR VALUES FROM ('2026-01-01 00:00:00+00') TO ('2027-01-01 00:00:00+00');
CREATE TABLE audit_log_2027    PARTITION OF audit_log FOR VALUES FROM ('2027-01-01 00:00:00+00') TO ('2028-01-01 00:00:00+00');
CREATE TABLE audit_log_2028    PARTITION OF audit_log FOR VALUES FROM ('2028-01-01 00:00:00+00') TO ('2029-01-01 00:00:00+00');
CREATE TABLE audit_log_default PARTITION OF audit_log DEFAULT;

CREATE INDEX idx_al_company_time        ON audit_log(company_id, created_at DESC) WHERE company_id IS NOT NULL;
CREATE INDEX idx_al_platform_admin_time ON audit_log(platform_admin_id, created_at DESC) WHERE platform_admin_id IS NOT NULL;
CREATE INDEX idx_al_company_user_time   ON audit_log(company_user_id, created_at DESC) WHERE company_user_id IS NOT NULL;
CREATE INDEX idx_al_action              ON audit_log(action, created_at DESC);
CREATE INDEX idx_al_entity              ON audit_log(entity_type, entity_id, created_at DESC);

CREATE TRIGGER trg_al_no_update
    BEFORE UPDATE ON audit_log
    FOR EACH ROW EXECUTE FUNCTION prevent_audit_mutation();

CREATE TRIGGER trg_al_no_delete
    BEFORE DELETE ON audit_log
    FOR EACH ROW EXECUTE FUNCTION prevent_audit_mutation();

CREATE TABLE idempotency_keys (
    key         VARCHAR(255) PRIMARY KEY,
    status_code INT NOT NULL,
    response    JSONB NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at  TIMESTAMPTZ NOT NULL DEFAULT now() + INTERVAL '24 hours'
);

CREATE INDEX idx_idem_expires ON idempotency_keys(expires_at);

-- ----------------------------------------------------------------------------
-- Billing & Subscriptions (Per-Location Quantity Model)
-- ----------------------------------------------------------------------------

CREATE TABLE subscriptions (
    subscription_id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id              BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    plan_code               TEXT NOT NULL DEFAULT 'store' REFERENCES plans(code) ON DELETE RESTRICT,
    status                  TEXT NOT NULL
                            CHECK (status IN ('trialing', 'active', 'past_due', 'canceled', 'expired')),
    billing_cycle           TEXT NOT NULL CHECK (billing_cycle IN ('monthly', 'yearly')),
    duration_days           INT NOT NULL,
    period_start            TIMESTAMPTZ NOT NULL,
    period_end              TIMESTAMPTZ NOT NULL,
    trial_start             TIMESTAMPTZ,
    trial_end               TIMESTAMPTZ,
    location_quantity       INT NOT NULL DEFAULT 1 CHECK (location_quantity >= 1),
    unit_price_locked_in    NUMERIC(10,2) NOT NULL DEFAULT 500.00 CHECK (unit_price_locked_in >= 0),
    price_locked_in         NUMERIC(10,2) NOT NULL CHECK (price_locked_in >= 0), -- total = unit_price_locked_in * location_quantity
    currency                TEXT NOT NULL DEFAULT 'INR',
    auto_renew              BOOLEAN NOT NULL DEFAULT true,
    cancel_at_period_end    BOOLEAN NOT NULL DEFAULT false,
    canceled_at             TIMESTAMPTZ,
    cancel_reason           TEXT,
    gateway                 TEXT CHECK (gateway IS NULL OR gateway IN ('razorpay', 'stripe')),
    gateway_subscription_id TEXT,
    gateway_customer_id     TEXT,
    payment_link            TEXT,
    created_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT chk_sub_period CHECK (period_end > period_start)
);

ALTER TABLE companies
    ADD CONSTRAINT fk_companies_current_subscription
        FOREIGN KEY (current_subscription_id) REFERENCES subscriptions(subscription_id) ON DELETE SET NULL;

CREATE UNIQUE INDEX uniq_active_subscription_per_company
    ON subscriptions(company_id)
    WHERE status IN ('trialing', 'active', 'past_due');
CREATE INDEX idx_subscriptions_company     ON subscriptions(company_id, created_at DESC);
CREATE INDEX idx_subscriptions_expiring    ON subscriptions(status, period_end) WHERE status IN ('trialing', 'active', 'past_due');
CREATE INDEX idx_subscriptions_gateway_sub ON subscriptions(gateway, gateway_subscription_id) WHERE gateway_subscription_id IS NOT NULL;

CREATE TRIGGER trg_subscriptions_updated_at
    BEFORE UPDATE ON subscriptions
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE subscription_events (
    event_id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    subscription_id        UUID NOT NULL REFERENCES subscriptions(subscription_id) ON DELETE CASCADE,
    company_id             BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    event_type             TEXT NOT NULL CHECK (event_type IN (
        'trial_started', 'trial_ended', 'upgraded', 'downgraded',
        'locations_added', 'locations_removed',
        'renewed', 'payment_succeeded', 'payment_failed',
        'entered_grace', 'suspended', 'reactivated', 'canceled', 'expired'
    )),
    from_status            TEXT,
    to_status              TEXT,
    from_plan_code         TEXT,
    to_plan_code           TEXT,
    from_location_quantity INT,
    to_location_quantity   INT,
    metadata               JSONB NOT NULL DEFAULT '{}'::jsonb,
    actor_type             TEXT NOT NULL CHECK (actor_type IN ('customer', 'admin', 'system', 'webhook')),
    actor_id               UUID,
    created_at             TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_sub_events_sub     ON subscription_events(subscription_id, created_at DESC);
CREATE INDEX idx_sub_events_company ON subscription_events(company_id, created_at DESC);
CREATE INDEX idx_sub_events_type    ON subscription_events(event_type, created_at DESC);

CREATE TABLE subscription_invoices (
    invoice_id       UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id       BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    subscription_id  UUID REFERENCES subscriptions(subscription_id) ON DELETE SET NULL,
    invoice_number   TEXT NOT NULL,
    invoice_date     TIMESTAMPTZ NOT NULL DEFAULT now(),
    period_start     TIMESTAMPTZ,
    period_end       TIMESTAMPTZ,
    currency         TEXT NOT NULL DEFAULT 'INR',
    subtotal         NUMERIC(10,2) NOT NULL DEFAULT 0,
    discount_amount  NUMERIC(10,2) NOT NULL DEFAULT 0,
    tax_amount       NUMERIC(10,2) NOT NULL DEFAULT 0,
    total            NUMERIC(10,2) NOT NULL DEFAULT 0,
    status           TEXT NOT NULL DEFAULT 'draft'
                     CHECK (status IN ('draft', 'open', 'paid', 'void', 'uncollectible')),
    issued_at        TIMESTAMPTZ,
    due_at           TIMESTAMPTZ,
    paid_at          TIMESTAMPTZ,
    voided_at        TIMESTAMPTZ,
    customer_gstin   TEXT,
    place_of_supply  TEXT,
    tax_type         TEXT CHECK (tax_type IS NULL OR tax_type IN ('cgst_sgst', 'igst', 'exempt')),
    pdf_url          TEXT,
    notes            TEXT,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (company_id, invoice_number)
);

CREATE INDEX idx_invoices_company    ON subscription_invoices(company_id, invoice_date DESC);
CREATE INDEX idx_invoices_status_due ON subscription_invoices(status, due_at) WHERE status IN ('open', 'uncollectible');

CREATE TRIGGER trg_invoices_updated_at
    BEFORE UPDATE ON subscription_invoices
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE subscription_invoice_items (
    item_id      UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    invoice_id   UUID NOT NULL REFERENCES subscription_invoices(invoice_id) ON DELETE CASCADE,
    description  TEXT NOT NULL,
    plan_code    TEXT REFERENCES plans(code) ON DELETE SET NULL,
    quantity     NUMERIC(10,4) NOT NULL DEFAULT 1,
    unit_price   NUMERIC(10,2) NOT NULL,
    amount       NUMERIC(10,2) NOT NULL,
    tax_rate     NUMERIC(5,2) NOT NULL DEFAULT 18.00,
    tax_amount   NUMERIC(10,2) NOT NULL DEFAULT 0,
    period_start TIMESTAMPTZ,
    period_end   TIMESTAMPTZ,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_invoice_items_invoice ON subscription_invoice_items(invoice_id);

CREATE TABLE payments (
    payment_id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id         BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    invoice_id         UUID REFERENCES subscription_invoices(invoice_id) ON DELETE SET NULL,
    amount             NUMERIC(10,2) NOT NULL CHECK (amount > 0),
    currency           TEXT NOT NULL DEFAULT 'INR',
    status             TEXT NOT NULL DEFAULT 'created'
                       CHECK (status IN ('created', 'pending', 'succeeded', 'failed', 'refunded', 'partially_refunded')),
    method             TEXT CHECK (method IS NULL OR method IN (
                          'upi', 'card', 'netbanking', 'wallet', 'bank_transfer', 'cash', 'cheque')),
    gateway            TEXT CHECK (gateway IS NULL OR gateway IN ('razorpay', 'stripe')),
    gateway_order_id   TEXT,
    gateway_payment_id TEXT,
    gateway_signature  TEXT,
    gateway_response   JSONB,
    reference_number   TEXT,
    notes              TEXT,
    initiated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    paid_at            TIMESTAMPTZ,
    refunded_at        TIMESTAMPTZ,
    refund_reason      TEXT,
    recorded_by        UUID REFERENCES platform_admin_users(admin_id) ON DELETE SET NULL,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (gateway, gateway_payment_id)
);

CREATE INDEX idx_payments_company ON payments(company_id, created_at DESC);
CREATE INDEX idx_payments_invoice ON payments(invoice_id) WHERE invoice_id IS NOT NULL;
CREATE INDEX idx_payments_status  ON payments(status, created_at DESC);

CREATE TRIGGER trg_payments_updated_at
    BEFORE UPDATE ON payments
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE refunds (
    refund_id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    payment_id        UUID NOT NULL REFERENCES payments(payment_id) ON DELETE CASCADE,
    company_id        BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    amount            NUMERIC(10,2) NOT NULL CHECK (amount > 0),
    reason            TEXT NOT NULL,
    status            TEXT NOT NULL DEFAULT 'pending'
                      CHECK (status IN ('pending', 'succeeded', 'failed')),
    gateway_refund_id TEXT,
    gateway_response  JSONB,
    initiated_by      UUID REFERENCES platform_admin_users(admin_id) ON DELETE SET NULL,
    processed_at      TIMESTAMPTZ,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_refunds_payment ON refunds(payment_id);
CREATE INDEX idx_refunds_company ON refunds(company_id, created_at DESC);

CREATE TABLE coupons (
    coupon_id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    code                  TEXT NOT NULL UNIQUE,
    description           TEXT,
    discount_type         TEXT NOT NULL CHECK (discount_type IN ('percent', 'fixed_amount')),
    discount_value        NUMERIC(10,2) NOT NULL CHECK (discount_value > 0),
    max_redemptions       INT,
    current_redemptions   INT NOT NULL DEFAULT 0,
    valid_from            TIMESTAMPTZ NOT NULL DEFAULT now(),
    valid_until           TIMESTAMPTZ,
    applicable_plan_codes TEXT[],
    min_billing_cycle     TEXT CHECK (min_billing_cycle IS NULL OR min_billing_cycle IN ('monthly', 'yearly')),
    duration_months       INT,
    is_active             BOOLEAN NOT NULL DEFAULT true,
    created_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT chk_coupons_discount CHECK (
        (discount_type = 'percent' AND discount_value <= 100) OR
        (discount_type = 'fixed_amount')
    )
);

CREATE INDEX idx_coupons_active ON coupons(code) WHERE is_active = true;

CREATE TRIGGER trg_coupons_updated_at
    BEFORE UPDATE ON coupons
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE coupon_redemptions (
    redemption_id    UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    coupon_id        UUID NOT NULL REFERENCES coupons(coupon_id) ON DELETE CASCADE,
    company_id       BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    subscription_id  UUID REFERENCES subscriptions(subscription_id) ON DELETE SET NULL,
    invoice_id       UUID REFERENCES subscription_invoices(invoice_id) ON DELETE SET NULL,
    discount_applied NUMERIC(10,2) NOT NULL,
    redeemed_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (coupon_id, company_id)
);

CREATE INDEX idx_coupon_redemptions_company ON coupon_redemptions(company_id);

CREATE TABLE subscription_reminders (
    reminder_id     UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id      BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    subscription_id UUID REFERENCES subscriptions(subscription_id) ON DELETE CASCADE,
    reminder_type   TEXT NOT NULL CHECK (reminder_type IN (
        'trial_ending_7d', 'trial_ending_3d', 'trial_ending_1d', 'trial_ended',
        'renewal_due_7d', 'renewal_due_3d', 'renewal_due_1d', 'renewal_due_today',
        'renewed_successfully', 'payment_failed', 'grace_ending',
        'subscription_expired', 'subscription_canceled'
    )),
    scheduled_for   TIMESTAMPTZ NOT NULL,
    sent_at         TIMESTAMPTZ,
    channel         TEXT CHECK (channel IS NULL OR channel IN ('email', 'sms', 'whatsapp', 'push', 'in_app')),
    recipient       TEXT,
    subject         TEXT,
    body            TEXT,
    error           TEXT,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (subscription_id, reminder_type)
);

CREATE INDEX idx_reminders_pending ON subscription_reminders(scheduled_for) WHERE sent_at IS NULL;
CREATE INDEX idx_reminders_company ON subscription_reminders(company_id, created_at DESC);

CREATE TABLE webhook_events (
    event_id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    gateway          TEXT NOT NULL CHECK (gateway IN ('razorpay', 'stripe')),
    gateway_event_id TEXT NOT NULL,
    event_type       TEXT NOT NULL,
    payload          JSONB NOT NULL,
    status           TEXT NOT NULL DEFAULT 'pending'
                     CHECK (status IN ('pending', 'processed', 'failed', 'ignored')),
    error            TEXT,
    retry_count      INT NOT NULL DEFAULT 0,
    received_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    processed_at     TIMESTAMPTZ,
    UNIQUE (gateway, gateway_event_id)
);

CREATE INDEX idx_webhooks_status ON webhook_events(status, received_at) WHERE status = 'pending';

CREATE TABLE billing_contacts (
    contact_id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    name       TEXT NOT NULL,
    email      TEXT NOT NULL,
    phone      TEXT,
    gstin      TEXT,
    is_primary BOOLEAN NOT NULL DEFAULT false,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_billing_contacts_company ON billing_contacts(company_id);
CREATE UNIQUE INDEX uniq_primary_billing_contact_per_company
    ON billing_contacts(company_id) WHERE is_primary = true;

-- ----------------------------------------------------------------------------
-- MIS Aggregates & Reorder Rules
-- ----------------------------------------------------------------------------

CREATE TABLE daily_consumption (
    company_id            BIGINT        NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    day                   DATE          NOT NULL,
    item_id               UUID          NOT NULL REFERENCES items(id) ON DELETE CASCADE,
    godown_id             BIGINT        NOT NULL REFERENCES company_locations(id) ON DELETE CASCADE,
    cost_center_id        UUID          REFERENCES cost_centers(id) ON DELETE SET NULL,
    qty_issued            NUMERIC(14,4) NOT NULL DEFAULT 0,
    qty_returned          NUMERIC(14,4) NOT NULL DEFAULT 0,
    qty_adjusted          NUMERIC(14,4) NOT NULL DEFAULT 0,
    value_issued          NUMERIC(14,2) NOT NULL DEFAULT 0,
    value_returned        NUMERIC(14,2) NOT NULL DEFAULT 0,
    value_adjusted        NUMERIC(14,2) NOT NULL DEFAULT 0,
    unpriced_qty_issued   NUMERIC(14,4) NOT NULL DEFAULT 0,
    unpriced_qty_returned NUMERIC(14,4) NOT NULL DEFAULT 0,
    unpriced_qty_adjusted NUMERIC(14,4) NOT NULL DEFAULT 0,
    updated_at            TIMESTAMPTZ   NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX uq_daily_cons
    ON daily_consumption (
        company_id, day, item_id, godown_id,
        COALESCE(cost_center_id, '00000000-0000-0000-0000-000000000000'::uuid)
    );
CREATE INDEX idx_daily_cons_item_date ON daily_consumption (company_id, item_id, day DESC);
CREATE INDEX idx_daily_cons_cc_date   ON daily_consumption (company_id, cost_center_id, day DESC) WHERE cost_center_id IS NOT NULL;

CREATE TABLE monthly_consumption (
    company_id            BIGINT        NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    month_start           DATE          NOT NULL,
    item_id               UUID          NOT NULL REFERENCES items(id) ON DELETE CASCADE,
    godown_id             BIGINT        NOT NULL REFERENCES company_locations(id) ON DELETE CASCADE,
    cost_center_id        UUID          REFERENCES cost_centers(id) ON DELETE SET NULL,
    qty_issued            NUMERIC(14,4) NOT NULL DEFAULT 0,
    qty_returned          NUMERIC(14,4) NOT NULL DEFAULT 0,
    qty_adjusted          NUMERIC(14,4) NOT NULL DEFAULT 0,
    value_issued          NUMERIC(14,2) NOT NULL DEFAULT 0,
    value_returned        NUMERIC(14,2) NOT NULL DEFAULT 0,
    value_adjusted        NUMERIC(14,2) NOT NULL DEFAULT 0,
    unpriced_qty_issued   NUMERIC(14,4) NOT NULL DEFAULT 0,
    unpriced_qty_returned NUMERIC(14,4) NOT NULL DEFAULT 0,
    unpriced_qty_adjusted NUMERIC(14,4) NOT NULL DEFAULT 0,
    updated_at            TIMESTAMPTZ   NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX uq_monthly_cons
    ON monthly_consumption (
        company_id, month_start, item_id, godown_id,
        COALESCE(cost_center_id, '00000000-0000-0000-0000-000000000000'::uuid)
    );
CREATE INDEX idx_monthly_cons_item ON monthly_consumption (company_id, item_id, month_start DESC);
CREATE INDEX idx_monthly_cons_cc   ON monthly_consumption (company_id, cost_center_id, month_start DESC) WHERE cost_center_id IS NOT NULL;

CREATE TABLE reorder_rules (
    id              UUID          PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id      BIGINT        NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    item_id         UUID          NOT NULL REFERENCES items(id) ON DELETE CASCADE,
    godown_id       BIGINT        NOT NULL REFERENCES company_locations(id) ON DELETE CASCADE,
    reorder_point   NUMERIC(14,4) NOT NULL CHECK (reorder_point >= 0),
    max_level       NUMERIC(14,4),
    safety_stock    NUMERIC(14,4),
    lead_time_days  INTEGER,
    alert_enabled   BOOLEAN       NOT NULL DEFAULT true,
    last_alerted_at TIMESTAMPTZ,
    created_at      TIMESTAMPTZ   NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ   NOT NULL DEFAULT now(),
    UNIQUE (company_id, item_id, godown_id)
);

CREATE INDEX idx_rr_company_alert ON reorder_rules (company_id) WHERE alert_enabled = true;
CREATE INDEX idx_rr_item          ON reorder_rules (company_id, item_id);

CREATE TRIGGER trg_reorder_rules_updated_at
    BEFORE UPDATE ON reorder_rules FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- ----------------------------------------------------------------------------
-- Offline Sync Batches & Bulk Setup Jobs
-- ----------------------------------------------------------------------------

CREATE TABLE sync_batches (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id      BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    godown_id       BIGINT NOT NULL REFERENCES company_locations(id) ON DELETE RESTRICT,
    user_id         UUID NOT NULL REFERENCES company_users(user_id) ON DELETE RESTRICT,
    device_id       VARCHAR(256),
    client_batch_id UUID NOT NULL,
    status          VARCHAR(20) NOT NULL DEFAULT 'queued'
                    CHECK (status IN ('queued', 'processing', 'completed', 'partial', 'failed')),
    total_items     INTEGER NOT NULL DEFAULT 0,
    synced_count    INTEGER NOT NULL DEFAULT 0,
    duplicate_count INTEGER NOT NULL DEFAULT 0,
    rejected_count  INTEGER NOT NULL DEFAULT 0,
    started_at      TIMESTAMPTZ,
    completed_at    TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (company_id, client_batch_id)
);

CREATE INDEX idx_sync_batches_queue              ON sync_batches (status, created_at ASC) WHERE status IN ('queued', 'processing');
CREATE INDEX idx_sync_batches_company_user       ON sync_batches (company_id, user_id, created_at DESC);
CREATE INDEX idx_sync_batches_company_processing ON sync_batches (company_id) WHERE status = 'processing';

CREATE TRIGGER trg_sync_batches_updated_at
    BEFORE UPDATE ON sync_batches FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE sync_batch_items (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    batch_id         UUID NOT NULL REFERENCES sync_batches(id) ON DELETE CASCADE,
    company_id       BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    seq              INTEGER NOT NULL,
    op_type          VARCHAR(40) NOT NULL
                     CHECK (op_type IN (
                         'stock.opening', 'stock.receive', 'stock.issue',
                         'stock.return', 'stock.adjust', 'stock.transfer',
                         'production.output', 'stock_take.sync'
                     )),
    client_txn_id    UUID NOT NULL,
    device_timestamp TIMESTAMPTZ NOT NULL,
    payload          JSONB NOT NULL,
    status           VARCHAR(20) NOT NULL DEFAULT 'pending'
                     CHECK (status IN ('pending', 'synced', 'duplicate', 'rejected')),
    result_id        UUID,
    error_code       VARCHAR(64),
    error_message    TEXT,
    processed_at     TIMESTAMPTZ,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (batch_id, seq)
);

CREATE INDEX idx_sync_batch_items_pending
    ON sync_batch_items (batch_id, device_timestamp ASC, seq ASC);

CREATE TABLE bulk_setup_jobs (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id      BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    created_by      UUID NOT NULL REFERENCES company_users(user_id) ON DELETE CASCADE,
    kind            VARCHAR(30) NOT NULL
                    CHECK (kind IN ('locations', 'employees', 'categories', 'vendors', 'items', 'stock')),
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
CREATE INDEX idx_bsj_status_queued   ON bulk_setup_jobs(status, created_at ASC) WHERE status IN ('queued', 'processing');

CREATE TRIGGER trg_bsj_updated_at
    BEFORE UPDATE ON bulk_setup_jobs
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();
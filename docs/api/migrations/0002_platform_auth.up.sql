CREATE TABLE permissions (
    permission_id   UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    permission_name VARCHAR(100) NOT NULL UNIQUE,
    description     TEXT,
    category        VARCHAR(50)  NOT NULL,
    module          VARCHAR(50)  NOT NULL,
    scope           VARCHAR(20)  NOT NULL DEFAULT 'company'
                    CHECK (scope IN ('platform', 'company', 'both')),
    requires_tier   VARCHAR(20)  NOT NULL DEFAULT 'basic'
                    CHECK (requires_tier IN ('basic', 'store', 'store_pro')),
    bit_index       INTEGER NOT NULL UNIQUE
                    CHECK (bit_index BETWEEN 0 AND 62),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_permissions_scope_module ON permissions(scope, module);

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

CREATE TABLE platform_admin_role_permissions (
    admin_role_id   UUID NOT NULL REFERENCES platform_admin_roles(admin_role_id) ON DELETE CASCADE,
    permission_id   UUID NOT NULL REFERENCES permissions(permission_id) ON DELETE CASCADE,
    granted_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    granted_by      UUID,
    PRIMARY KEY (admin_role_id, permission_id)
);

CREATE TABLE platform_admin_users (
    admin_id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    username              VARCHAR(100) NOT NULL UNIQUE,
    full_name             VARCHAR(255),
    phone_hash            VARCHAR(128) NOT NULL,
    phone_encrypted       BYTEA NOT NULL,
    phone_encrypted_dek   TEXT NOT NULL,
    phone_key_id          UUID NOT NULL,
    admin_role_id         UUID NOT NULL REFERENCES platform_admin_roles(admin_role_id),
    role_type             INTEGER NOT NULL DEFAULT 1,
    reports_to            UUID REFERENCES platform_admin_users(admin_id),
    is_active             BOOLEAN NOT NULL DEFAULT true,
    failed_login_attempts INTEGER NOT NULL DEFAULT 0,
    locked_until          TIMESTAMPTZ,
    last_login            TIMESTAMPTZ,
    created_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_by            UUID,
    CONSTRAINT check_admin_user_role_type CHECK (role_type IN (1, 2, 4)),
    CONSTRAINT unique_super_admin_user EXCLUDE USING btree (role_type WITH =) WHERE (role_type = 4)
);

CREATE INDEX idx_platform_admin_users_phone_hash ON platform_admin_users(phone_hash);
CREATE INDEX idx_platform_admin_users_role ON platform_admin_users(admin_role_id);

CREATE TRIGGER trg_platform_admin_roles_updated_at
    BEFORE UPDATE ON platform_admin_roles
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TRIGGER trg_platform_admin_users_updated_at
    BEFORE UPDATE ON platform_admin_users
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();
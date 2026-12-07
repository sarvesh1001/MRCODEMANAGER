CREATE TABLE company_users (
    user_id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    username            VARCHAR(100) NOT NULL,
    full_name           VARCHAR(255),
    phone_hash          VARCHAR(128) NOT NULL,
    phone_encrypted     BYTEA NOT NULL,
    phone_encrypted_dek TEXT NOT NULL,
    phone_key_id        UUID NOT NULL,
    is_active           BOOLEAN NOT NULL DEFAULT true,
    last_login          TIMESTAMPTZ,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT unique_company_user_username UNIQUE (username)
);

CREATE INDEX idx_company_users_phone_hash ON company_users(phone_hash);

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

CREATE TABLE company_role_permissions (
    role_id       UUID NOT NULL REFERENCES company_roles(role_id) ON DELETE CASCADE,
    permission_id UUID NOT NULL REFERENCES permissions(permission_id) ON DELETE CASCADE,
    granted_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    granted_by    UUID,
    PRIMARY KEY (role_id, permission_id)
);

CREATE TABLE company_employees (
    company_id     BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    user_id        UUID   NOT NULL REFERENCES company_users(user_id) ON DELETE CASCADE,
    role_id        UUID   NOT NULL REFERENCES company_roles(role_id),
    employee_code  VARCHAR(100),
    is_active      BOOLEAN NOT NULL DEFAULT true,
    joined_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (company_id, user_id)
);

CREATE INDEX idx_company_employees_user ON company_employees(user_id);
CREATE INDEX idx_company_employees_role ON company_employees(role_id);

CREATE TRIGGER trg_company_users_updated_at
    BEFORE UPDATE ON company_users
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TRIGGER trg_company_roles_updated_at
    BEFORE UPDATE ON company_roles
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TRIGGER trg_company_employees_updated_at
    BEFORE UPDATE ON company_employees
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();
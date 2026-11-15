CREATE TABLE companies (
    id                BIGSERIAL PRIMARY KEY,
    company_uuid      UUID NOT NULL UNIQUE DEFAULT gen_random_uuid(),
    name              TEXT NOT NULL,
    slug              TEXT NOT NULL UNIQUE,
    gstin             TEXT,
    status            TEXT NOT NULL DEFAULT 'trial'
                      CHECK (status IN ('trial', 'active', 'suspended', 'closed')),
    plan              TEXT NOT NULL DEFAULT 'store'
                      CHECK (plan IN ('free', 'store', 'store_pro')),
    trial_ends_at     TIMESTAMPTZ,
    contact_name      TEXT,
    contact_phone     TEXT,
    contact_email     TEXT,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_by        TEXT
);

CREATE INDEX idx_companies_status ON companies(status);
CREATE INDEX idx_companies_plan   ON companies(plan);

CREATE TABLE company_status_history (
    id                BIGSERIAL PRIMARY KEY,
    company_id        BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    from_status       TEXT,
    to_status         TEXT NOT NULL,
    reason            TEXT,
    changed_by        TEXT,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_company_status_history_company
    ON company_status_history(company_id, created_at DESC);

CREATE TABLE company_locations (
    id                BIGSERIAL PRIMARY KEY,
    company_id        BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    name              TEXT NOT NULL,
    code              TEXT,
    type              TEXT NOT NULL DEFAULT 'godown'
                      CHECK (type IN ('godown', 'factory', 'office', 'warehouse')),
    address           TEXT,
    city              TEXT,
    state             TEXT,
    pincode           TEXT,
    is_default        BOOLEAN NOT NULL DEFAULT FALSE,
    active            BOOLEAN NOT NULL DEFAULT TRUE,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (company_id, name)
);

CREATE INDEX idx_company_locations_company ON company_locations(company_id);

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

CREATE OR REPLACE FUNCTION set_updated_at()
RETURNS TRIGGER AS $$
BEGIN
    NEW.updated_at = now();
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER trg_companies_updated_at
    BEFORE UPDATE ON companies
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TRIGGER trg_company_locations_updated_at
    BEFORE UPDATE ON company_locations
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();
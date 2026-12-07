CREATE TABLE IF NOT EXISTS persons (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id      BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    name            VARCHAR(255) NOT NULL,
    employee_code   VARCHAR(100),
    cost_center_id  UUID REFERENCES cost_centers(id) ON DELETE SET NULL,
    user_id         UUID REFERENCES company_users(user_id) ON DELETE SET NULL,
    is_active       BOOLEAN NOT NULL DEFAULT true,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_persons_company ON persons(company_id) WHERE is_active = true;
CREATE INDEX IF NOT EXISTS idx_persons_name_trgm ON persons USING gin (name gin_trgm_ops);
CREATE UNIQUE INDEX IF NOT EXISTS uq_persons_company_user
    ON persons (company_id, user_id) WHERE user_id IS NOT NULL;
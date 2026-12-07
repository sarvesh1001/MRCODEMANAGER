-- ============================================================
-- 0020: Password-based authentication columns on company_users
--       and platform_admin_users (platform_admin_users already
--       has failed_login_attempts & locked_until from 0002).
-- ============================================================

ALTER TABLE company_users
    ADD COLUMN password_hash         TEXT,
    ADD COLUMN password_updated_at   TIMESTAMPTZ,
    ADD COLUMN must_change_password  BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN failed_login_attempts INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN locked_until          TIMESTAMPTZ;

ALTER TABLE platform_admin_users
    ADD COLUMN password_hash         TEXT,
    ADD COLUMN password_updated_at   TIMESTAMPTZ,
    ADD COLUMN must_change_password  BOOLEAN NOT NULL DEFAULT false;
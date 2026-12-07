ALTER TABLE platform_admin_users
    DROP COLUMN IF EXISTS must_change_password,
    DROP COLUMN IF EXISTS password_updated_at,
    DROP COLUMN IF EXISTS password_hash;

ALTER TABLE company_users
    DROP COLUMN IF EXISTS locked_until,
    DROP COLUMN IF EXISTS failed_login_attempts,
    DROP COLUMN IF EXISTS must_change_password,
    DROP COLUMN IF EXISTS password_updated_at,
    DROP COLUMN IF EXISTS password_hash;
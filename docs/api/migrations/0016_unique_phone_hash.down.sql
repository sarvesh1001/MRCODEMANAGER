ALTER TABLE company_users
    DROP CONSTRAINT IF EXISTS uq_company_users_phone_hash;

ALTER TABLE platform_admin_users
    DROP CONSTRAINT IF EXISTS uq_platform_admin_users_phone_hash;
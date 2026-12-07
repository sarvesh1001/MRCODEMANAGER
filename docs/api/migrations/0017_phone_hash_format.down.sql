ALTER TABLE company_users
    DROP CONSTRAINT IF EXISTS chk_cu_phone_hash_format;

ALTER TABLE platform_admin_users
    DROP CONSTRAINT IF EXISTS chk_pau_phone_hash_format;

DROP TABLE IF EXISTS platform_admin_sessions;

DROP INDEX IF EXISTS idx_ds_jti;
ALTER TABLE device_sessions DROP COLUMN IF EXISTS jti;

DROP TABLE IF EXISTS employee_location_access;

ALTER TABLE company_employees
    DROP COLUMN IF EXISTS location_access_scope,
    DROP COLUMN IF EXISTS primary_location_id;

DROP INDEX IF EXISTS idx_company_locations_branch;
DROP INDEX IF EXISTS uq_company_locations_branch_code;
ALTER TABLE company_locations DROP COLUMN IF EXISTS branch_code;
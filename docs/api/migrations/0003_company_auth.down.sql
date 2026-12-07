DROP TRIGGER IF EXISTS trg_company_employees_updated_at ON company_employees;
DROP TRIGGER IF EXISTS trg_company_roles_updated_at ON company_roles;
DROP TRIGGER IF EXISTS trg_company_users_updated_at ON company_users;
DROP TABLE IF EXISTS company_employees;
DROP TABLE IF EXISTS company_role_permissions;
DROP TABLE IF EXISTS company_roles;
DROP TABLE IF EXISTS company_users;
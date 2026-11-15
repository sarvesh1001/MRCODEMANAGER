DROP TRIGGER IF EXISTS trg_platform_admin_users_updated_at ON platform_admin_users;
DROP TRIGGER IF EXISTS trg_platform_admin_roles_updated_at ON platform_admin_roles;
DROP TABLE IF EXISTS platform_admin_users;
DROP TABLE IF EXISTS platform_admin_role_permissions;
DROP TABLE IF EXISTS platform_admin_roles;
DROP TABLE IF EXISTS permissions;
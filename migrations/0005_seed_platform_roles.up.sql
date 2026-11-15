INSERT INTO platform_admin_roles (admin_role_id, role_name, role_level, role_type, is_system_role, description)
VALUES
  ('00000000-0000-0000-0000-000000000001', 'super_admin', 0,   4, true, 'Full platform access; only one'),
  ('00000000-0000-0000-0000-000000000002', 'operations',  100, 2, true, 'Day-to-day operations'),
  ('00000000-0000-0000-0000-000000000003', 'support',     500, 1, true, 'Read-only companies + revoke devices'),
  ('00000000-0000-0000-0000-000000000004', 'billing',     500, 1, true, 'Billing + subscriptions'),
  ('00000000-0000-0000-0000-000000000005', 'read_only',   900, 1, true, 'Read-only across the platform')
ON CONFLICT (role_name) DO NOTHING;

-- super_admin: all platform permissions
INSERT INTO platform_admin_role_permissions (admin_role_id, permission_id)
SELECT '00000000-0000-0000-0000-000000000001', permission_id
FROM permissions WHERE scope IN ('platform', 'both')
ON CONFLICT DO NOTHING;

-- operations: all except impersonate + billing.manage
INSERT INTO platform_admin_role_permissions (admin_role_id, permission_id)
SELECT '00000000-0000-0000-0000-000000000002', permission_id
FROM permissions
WHERE scope IN ('platform', 'both')
  AND permission_name NOT IN ('platform.company.impersonate', 'platform.billing.manage')
ON CONFLICT DO NOTHING;

-- support
INSERT INTO platform_admin_role_permissions (admin_role_id, permission_id)
SELECT '00000000-0000-0000-0000-000000000003', permission_id
FROM permissions
WHERE permission_name IN (
  'platform.company.view',
  'platform.admin_user.view',
  'platform.device.revoke',
  'platform.audit.view'
)
ON CONFLICT DO NOTHING;

-- billing
INSERT INTO platform_admin_role_permissions (admin_role_id, permission_id)
SELECT '00000000-0000-0000-0000-000000000004', permission_id
FROM permissions
WHERE permission_name IN (
  'platform.company.view',
  'platform.subscription.view',
  'platform.subscription.manage',
  'platform.billing.view',
  'platform.billing.manage'
)
ON CONFLICT DO NOTHING;

-- read_only
INSERT INTO platform_admin_role_permissions (admin_role_id, permission_id)
SELECT '00000000-0000-0000-0000-000000000005', permission_id
FROM permissions
WHERE permission_name IN (
  'platform.company.view',
  'platform.admin_user.view',
  'platform.audit.view'
)
ON CONFLICT DO NOTHING;
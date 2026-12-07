-- 1. Drop legacy persons table
DROP TRIGGER IF EXISTS trg_persons_updated_at ON persons;
DROP TABLE IF EXISTS persons;

-- 2. Add built-in 'person' role (level 950) to every existing company
INSERT INTO company_roles (company_id, role_name, role_level, is_system_role, description)
SELECT c.id, 'person', 950, true, 'Worker / Thekedar — receives stock and views own issued items & alerts'
FROM companies c
WHERE NOT EXISTS (
    SELECT 1 FROM company_roles cr
    WHERE cr.company_id = c.id AND cr.role_name = 'person'
);

-- 3. Grant minimal view/alert permissions to the 'person' role
INSERT INTO company_role_permissions (role_id, permission_id)
SELECT cr.role_id, p.permission_id
FROM company_roles cr
JOIN permissions p ON p.permission_name IN (
    'store.issue.view_own',
    'store.consumption.view_own',
    'store.item.view',
    'store.godown.view'
)
WHERE cr.role_name = 'person'
ON CONFLICT DO NOTHING;
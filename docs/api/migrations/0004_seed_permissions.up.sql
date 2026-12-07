INSERT INTO permissions (permission_name, description, category, module, scope, requires_tier, bit_index)
VALUES
-- PLATFORM (15)
('platform.company.view',         'View companies',                 'company',      'platform', 'platform', 'basic', 0),
('platform.company.create',       'Create companies',               'company',      'platform', 'platform', 'basic', 1),
('platform.company.update',       'Update company details',         'company',      'platform', 'platform', 'basic', 2),
('platform.company.suspend',      'Suspend a company',              'company',      'platform', 'platform', 'basic', 3),
('platform.company.activate',     'Activate a company',             'company',      'platform', 'platform', 'basic', 4),
('platform.company.close',        'Close a company permanently',    'company',      'platform', 'platform', 'basic', 5),
('platform.company.impersonate',  'Log in as a company user',       'company',      'platform', 'platform', 'basic', 6),
('platform.subscription.view',    'View subscriptions',             'subscription', 'platform', 'platform', 'basic', 7),
('platform.subscription.manage',  'Manage subscriptions',           'subscription', 'platform', 'platform', 'basic', 8),
('platform.billing.view',         'View billing',                   'billing',      'platform', 'platform', 'basic', 9),
('platform.billing.manage',       'Manage billing',                 'billing',      'platform', 'platform', 'basic', 10),
('platform.admin_user.view',      'View platform admins',           'admin_user',   'platform', 'platform', 'basic', 11),
('platform.admin_user.manage',    'Manage platform admins',         'admin_user',   'platform', 'platform', 'basic', 12),
('platform.device.revoke',        'Revoke any device',              'device',       'platform', 'platform', 'basic', 13),
('platform.audit.view',           'View platform audit log',        'audit',        'platform', 'platform', 'basic', 14),

-- STORE — ITEMS/REFS (10)
('store.item.view',               'View items',                    'item',         'store',    'company',  'basic', 15),
('store.item.create',             'Create items',                  'item',         'store',    'company',  'basic', 16),
('store.item.update',             'Update items',                  'item',         'store',    'company',  'basic', 17),
('store.item.delete',             'Delete items',                  'item',         'store',    'company',  'basic', 18),
('store.category.view',           'View categories',               'category',     'store',    'company',  'basic', 19),
('store.category.manage',         'Manage categories',             'category',     'store',    'company',  'basic', 20),
('store.godown.view',             'View godowns',                  'godown',       'store',    'company',  'basic', 21),
('store.godown.manage',           'Manage godowns',                'godown',       'store',    'company',  'basic', 22),
('store.department.view',         'View departments / machines',   'department',   'store',    'company',  'basic', 23),
('store.department.manage',       'Manage departments / machines', 'department',   'store',    'company',  'basic', 24),

-- STORE — TRANSACTIONS (8)
('store.issue.create',            'Issue items',                   'issue',        'store',    'company',  'basic', 25),
('store.issue.view_own',          'View own issues',               'issue',        'store',    'company',  'basic', 26),
('store.issue.view_all',          'View all issues',               'issue',        'store',    'company',  'basic', 27),
('store.issue.approve',           'Approve large issues',          'issue',        'store',    'company',  'basic', 28),
('store.receive.create',          'Receive stock',                 'receive',      'store',    'company',  'basic', 29),
('store.return.create',           'Record returns',                'return',       'store',    'company',  'basic', 30),
('store.adjustment.create',       'Create adjustments',            'adjustment',   'store',    'company',  'basic', 31),
('store.adjustment.approve',      'Approve adjustments',           'adjustment',   'store',    'company',  'basic', 32),

-- STORE — COUNT (3)
('store.count.create',            'Start / submit stock take',     'count',        'store',    'company',  'basic', 33),
('store.count.view_own',          'View own stock takes',          'count',        'store',    'company',  'basic', 34),
('store.count.approve',           'Approve stock takes',           'count',        'store',    'company',  'basic', 35),

-- STORE — OUTPUT (2)
('store.output.create',           'Enter production output',       'output',       'store',    'company',  'basic', 36),
('store.output.view',             'View production output',        'output',       'store',    'company',  'basic', 37),

-- STORE — REPORTS (6)
('store.consumption.view_own',    'View own consumption',          'consumption',  'store',    'company',  'basic', 38),
('store.consumption.view_all',    'View all consumption',          'consumption',  'store',    'company',  'basic', 39),
('store.report.leak',             'View leak report',              'report',       'store',    'company',  'basic', 40),
('store.report.consumption_per_unit', 'View consumption per unit', 'report',       'store',    'company',  'basic', 41),
('store.report.deadstock',        'View dead stock report',        'report',       'store',    'company',  'basic', 42),
('store.report.export',           'Export any report',             'report',       'store',    'company',  'basic', 43),

-- STORE — REORDER / VENDOR (4)
('store.reorder.view',            'View reorder alerts',           'reorder',      'store',    'company',  'basic', 44),
('store.reorder.manage',          'Manage reorder points',         'reorder',      'store',    'company',  'basic', 45),
('store.vendor.view',             'View vendors',                  'vendor',       'store',    'company',  'basic', 46),
('store.vendor.manage',           'Manage vendors',                'vendor',       'store',    'company',  'basic', 47),

-- STORE — SETTINGS/ADMIN (6)
('store.user.view',               'View company users',            'user',         'store',    'company',  'basic', 48),
('store.user.manage',             'Manage company users',          'user',         'store',    'company',  'basic', 49),
('store.device.view',             'View devices',                  'device',       'store',    'company',  'basic', 50),
('store.device.revoke',           'Revoke devices',                'device',       'store',    'company',  'basic', 51),
('store.settings.view',           'View company settings',         'settings',     'store',    'company',  'basic', 52),
('store.settings.manage',         'Manage company settings',       'settings',     'store',    'company',  'basic', 53)
ON CONFLICT (permission_name) DO NOTHING;



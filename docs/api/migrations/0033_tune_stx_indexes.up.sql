DROP INDEX IF EXISTS idx_stx_batch_trgm;
DROP INDEX IF EXISTS idx_stx_issued_to_name_trgm;
DROP INDEX IF EXISTS idx_stx_reference_no_trgm;

CREATE INDEX IF NOT EXISTS idx_stx_company_batch_prefix
    ON stock_transactions (company_id, batch_no text_pattern_ops)
    WHERE batch_no IS NOT NULL;
INSERT INTO company_role_permissions (role_id, permission_id)
SELECT DISTINCT cr.role_id, p.permission_id
FROM company_roles cr
JOIN permissions p
  ON p.permission_name IN ('store.department.view', 'store.vendor.view')
WHERE cr.role_name = 'storekeeper'
ON CONFLICT DO NOTHING;    
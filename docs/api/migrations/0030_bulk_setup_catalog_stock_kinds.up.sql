ALTER TABLE bulk_setup_jobs DROP CONSTRAINT IF EXISTS bulk_setup_jobs_kind_check;
ALTER TABLE bulk_setup_jobs ADD CONSTRAINT bulk_setup_jobs_kind_check CHECK (
    kind IN ('locations', 'employees', 'categories', 'vendors', 'items', 'stock')
);
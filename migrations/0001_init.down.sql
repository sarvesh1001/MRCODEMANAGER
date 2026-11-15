DROP TRIGGER IF EXISTS trg_company_locations_updated_at ON company_locations;
DROP TRIGGER IF EXISTS trg_companies_updated_at ON companies;
DROP FUNCTION IF EXISTS set_updated_at();
DROP TABLE IF EXISTS company_settings;
DROP TABLE IF EXISTS company_locations;
DROP TABLE IF EXISTS company_status_history;
DROP TABLE IF EXISTS companies;
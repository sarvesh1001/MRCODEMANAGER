DROP TRIGGER IF EXISTS trg_al_no_delete ON audit_log;
DROP TRIGGER IF EXISTS trg_al_no_update ON audit_log;
DROP FUNCTION IF EXISTS prevent_audit_mutation();
DROP TABLE IF EXISTS audit_log;
DROP TABLE IF EXISTS attachments;
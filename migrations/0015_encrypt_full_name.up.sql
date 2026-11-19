-- Encrypt full_name at rest. Username stays plaintext (identifier).
-- Phone columns already exist from 0002/0003.
--
-- Dual-write during v1: code writes BOTH plaintext full_name (legacy) AND
-- encrypted columns (new). Reads use encrypted. Drop plaintext full_name
-- in a future migration after a verified backfill window.

ALTER TABLE platform_admin_users
    ADD COLUMN full_name_encrypted     BYTEA,
    ADD COLUMN full_name_encrypted_dek TEXT,
    ADD COLUMN full_name_key_id        UUID;

ALTER TABLE platform_admin_users
    ADD CONSTRAINT chk_pau_full_name_encryption_complete CHECK (
        (full_name_encrypted IS NULL AND full_name_encrypted_dek IS NULL AND full_name_key_id IS NULL)
        OR
        (full_name_encrypted IS NOT NULL AND full_name_encrypted_dek IS NOT NULL AND full_name_key_id IS NOT NULL)
    );

ALTER TABLE company_users
    ADD COLUMN full_name_encrypted     BYTEA,
    ADD COLUMN full_name_encrypted_dek TEXT,
    ADD COLUMN full_name_key_id        UUID;

ALTER TABLE company_users
    ADD CONSTRAINT chk_cu_full_name_encryption_complete CHECK (
        (full_name_encrypted IS NULL AND full_name_encrypted_dek IS NULL AND full_name_key_id IS NULL)
        OR
        (full_name_encrypted IS NOT NULL AND full_name_encrypted_dek IS NOT NULL AND full_name_key_id IS NOT NULL)
    );
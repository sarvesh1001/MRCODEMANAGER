-- Belt-and-braces: even if a code path bypasses phone.IsValidIndiaMobile,
-- the DB rejects any phone_hash that isn't a 64-char lowercase hex HMAC digest.
-- Catches:
--   - accidentally passing the raw phone into phone_hash instead of the HMAC
--   - truncation bugs
--   - manual UPDATEs with garbage
-- Does NOT validate the phone number itself (that's encrypted, can't check).

ALTER TABLE platform_admin_users
    ADD CONSTRAINT chk_pau_phone_hash_format
        CHECK (phone_hash ~ '^[a-f0-9]{64}$');

ALTER TABLE company_users
    ADD CONSTRAINT chk_cu_phone_hash_format
        CHECK (phone_hash ~ '^[a-f0-9]{64}$');

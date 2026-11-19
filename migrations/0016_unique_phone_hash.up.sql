-- Phone is the login identity (OTP → phone_hash → user). Two rows sharing a
-- phone_hash makes login ambiguous — the OTP can land on the wrong account.
-- Enforce uniqueness at the database level so no service bug can bypass it.

-- Platform admins: one phone = one admin. Global uniqueness (no company scoping).
ALTER TABLE platform_admin_users
    ADD CONSTRAINT uq_platform_admin_users_phone_hash UNIQUE (phone_hash);

-- Company users: same rule in v1. One phone = one user across the platform.
-- (The multi-company phone-reuse case isn't supported — company_users has no
-- company_id in the current schema; that's a v2 change.)
ALTER TABLE company_users
    ADD CONSTRAINT uq_company_users_phone_hash UNIQUE (phone_hash);
CREATE TABLE company_devices (
    id                  VARCHAR(256) PRIMARY KEY,
    company_id          BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    user_id             UUID REFERENCES company_users(user_id) ON DELETE SET NULL,
    platform            VARCHAR(20) NOT NULL
                        CHECK (platform IN ('android', 'ios', 'web')),
    device_name         VARCHAR(255),
    app_version         VARCHAR(50),
    os_version          VARCHAR(50),
    bound_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    revoked_at          TIMESTAMPTZ,
    revoked_by          UUID REFERENCES platform_admin_users(admin_id),
    revoke_reason       TEXT
);

CREATE INDEX idx_cd_company ON company_devices(company_id) WHERE revoked_at IS NULL;
CREATE INDEX idx_cd_user ON company_devices(user_id) WHERE revoked_at IS NULL;

CREATE TABLE device_sessions (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    device_id           VARCHAR(256) NOT NULL REFERENCES company_devices(id) ON DELETE CASCADE,
    user_id             UUID NOT NULL REFERENCES company_users(user_id) ON DELETE CASCADE,
    company_id          BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    refresh_token_hash  VARCHAR(128) NOT NULL,
    issued_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at          TIMESTAMPTZ NOT NULL,
    revoked_at          TIMESTAMPTZ,
    last_used_at        TIMESTAMPTZ,
    ip_address          INET,
    user_agent          TEXT
);

CREATE INDEX idx_ds_refresh_hash ON device_sessions(refresh_token_hash) WHERE revoked_at IS NULL;
CREATE INDEX idx_ds_user_active ON device_sessions(user_id) WHERE revoked_at IS NULL;
CREATE INDEX idx_ds_expires ON device_sessions(expires_at) WHERE revoked_at IS NULL;

CREATE TABLE otp_requests (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    phone_hash          VARCHAR(128) NOT NULL,
    phone_encrypted     BYTEA NOT NULL,
    phone_encrypted_dek TEXT NOT NULL,
    phone_key_id        UUID NOT NULL,
    otp_hash            VARCHAR(128) NOT NULL,
    purpose             VARCHAR(20) NOT NULL DEFAULT 'login'
                        CHECK (purpose IN ('login', 'mpin_reset', 'device_bind')),
    attempts            INTEGER NOT NULL DEFAULT 0,
    max_attempts        INTEGER NOT NULL DEFAULT 3,
    expires_at          TIMESTAMPTZ NOT NULL,
    verified_at         TIMESTAMPTZ,
    consumed_at         TIMESTAMPTZ,
    ip_address          INET,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_otp_phone_hash_active
    ON otp_requests(phone_hash, created_at DESC)
    WHERE consumed_at IS NULL;

CREATE TABLE mpin_attempts (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id             UUID NOT NULL REFERENCES company_users(user_id) ON DELETE CASCADE,
    device_id           VARCHAR(256),
    success             BOOLEAN NOT NULL,
    failure_reason      VARCHAR(100),
    ip_address          INET,
    attempted_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_ma_user_time ON mpin_attempts(user_id, attempted_at DESC);
CREATE INDEX idx_ma_failed ON mpin_attempts(user_id, attempted_at DESC)
    WHERE success = false;
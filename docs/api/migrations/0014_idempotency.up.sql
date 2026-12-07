-- Idempotency keys cache successful responses for a short TTL.
-- A request with the same key within the window gets the cached response
-- instead of re-executing the business logic.
--
-- NOT for concurrent-request protection (v1). Rely on business UNIQUE
-- constraints (company.slug, payment_number) for that.

CREATE TABLE idempotency_keys (
    key         VARCHAR(255) PRIMARY KEY,
    status_code INT NOT NULL,
    response    JSONB NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at  TIMESTAMPTZ NOT NULL DEFAULT now() + INTERVAL '24 hours'
);

CREATE INDEX idx_idem_expires ON idempotency_keys(expires_at);
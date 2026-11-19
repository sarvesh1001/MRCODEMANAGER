CREATE TABLE sync_batches (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id      BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    godown_id       BIGINT NOT NULL REFERENCES company_locations(id) ON DELETE RESTRICT,
    user_id         UUID NOT NULL REFERENCES company_users(user_id) ON DELETE RESTRICT,
    device_id       VARCHAR(256),
    client_batch_id UUID NOT NULL,
    status          VARCHAR(20) NOT NULL DEFAULT 'queued'
                    CHECK (status IN ('queued', 'processing', 'completed', 'partial', 'failed')),
    total_items     INTEGER NOT NULL DEFAULT 0,
    synced_count    INTEGER NOT NULL DEFAULT 0,
    duplicate_count INTEGER NOT NULL DEFAULT 0,
    rejected_count  INTEGER NOT NULL DEFAULT 0,
    started_at      TIMESTAMPTZ,
    completed_at    TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (company_id, client_batch_id)
);

CREATE INDEX idx_sync_batches_queue
    ON sync_batches (status, created_at ASC)
    WHERE status IN ('queued', 'processing');

CREATE INDEX idx_sync_batches_company_user
    ON sync_batches (company_id, user_id, created_at DESC);

CREATE TRIGGER trg_sync_batches_updated_at
    BEFORE UPDATE ON sync_batches FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE sync_batch_items (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    batch_id         UUID NOT NULL REFERENCES sync_batches(id) ON DELETE CASCADE,
    company_id       BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    seq              INTEGER NOT NULL,
    op_type          VARCHAR(40) NOT NULL
                     CHECK (op_type IN (
                         'stock.opening', 'stock.receive', 'stock.issue',
                         'stock.return', 'stock.adjust', 'stock.transfer',
                         'production.output', 'stock_take.sync'
                     )),
    client_txn_id    UUID NOT NULL,
    device_timestamp TIMESTAMPTZ NOT NULL,
    payload          JSONB NOT NULL,
    status           VARCHAR(20) NOT NULL DEFAULT 'pending'
                     CHECK (status IN ('pending', 'synced', 'duplicate', 'rejected')),
    result_id        UUID,
    error_code       VARCHAR(64),
    error_message    TEXT,
    processed_at     TIMESTAMPTZ,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (batch_id, seq)
);

CREATE INDEX idx_sync_batch_items_pending
    ON sync_batch_items (batch_id, device_timestamp ASC, seq ASC);
-- 1. Partition stock_transactions by HASH (company_id) into 16 partitions
ALTER TABLE stock_take_lines DROP CONSTRAINT IF EXISTS stock_take_lines_adjustment_txn_id_fkey;

CREATE TABLE stock_transactions_part (
    id                  UUID NOT NULL,
    company_id          BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    godown_id           BIGINT NOT NULL REFERENCES company_locations(id) ON DELETE RESTRICT,
    item_id             UUID NOT NULL REFERENCES items(id) ON DELETE RESTRICT,
    txn_type            VARCHAR(20) NOT NULL
                        CHECK (txn_type IN ('opening', 'receipt', 'issue', 'return', 'adjustment', 'transfer_out', 'transfer_in')),
    direction           VARCHAR(3) NOT NULL DEFAULT 'in'
                        CHECK (direction IN ('in', 'out')),
    quantity            NUMERIC(14,4) NOT NULL CHECK (quantity > 0),
    uom                 VARCHAR(20) NOT NULL,
    rate                NUMERIC(14,4),
    value               NUMERIC(14,2),
    issued_to_type      VARCHAR(20)
                        CHECK (issued_to_type IS NULL OR issued_to_type IN (
                            'person', 'line', 'machine', 'department', 'shift',
                            'supervisor', 'sample_room', 'maintenance', 'office',
                            'project', 'vendor', 'scrap'
                        )),
    issued_to_id        UUID,
    issued_to_name      VARCHAR(255),
    reason_code         VARCHAR(30)
                        CHECK (reason_code IS NULL OR reason_code IN (
                            'damaged', 'expired', 'over_issue', 'unknown', 'scrap',
                            'correction', 'return_to_vendor', 'wrong_item',
                            'unrecorded_issue', 'unrecorded_receipt', 'sample_use'
                        )),
    batch_no            VARCHAR(100),
    reference_no        VARCHAR(100),
    photo_url           TEXT,
    notes               TEXT,
    device_timestamp    TIMESTAMPTZ NOT NULL,
    server_timestamp    TIMESTAMPTZ NOT NULL DEFAULT now(),
    user_id             UUID NOT NULL REFERENCES company_users(user_id) ON DELETE RESTRICT,
    device_id           VARCHAR(256),
    reversal_of         UUID,
    sync_status         VARCHAR(20) NOT NULL DEFAULT 'synced'
                        CHECK (sync_status IN ('pending', 'synced', 'rejected')),
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (company_id, id),
    CONSTRAINT chk_adjustment_reason CHECK (
        txn_type <> 'adjustment' OR reason_code IS NOT NULL
    )
) PARTITION BY HASH (company_id);

CREATE TABLE stock_transactions_p0  PARTITION OF stock_transactions_part FOR VALUES WITH (MODULUS 16, REMAINDER 0);
CREATE TABLE stock_transactions_p1  PARTITION OF stock_transactions_part FOR VALUES WITH (MODULUS 16, REMAINDER 1);
CREATE TABLE stock_transactions_p2  PARTITION OF stock_transactions_part FOR VALUES WITH (MODULUS 16, REMAINDER 2);
CREATE TABLE stock_transactions_p3  PARTITION OF stock_transactions_part FOR VALUES WITH (MODULUS 16, REMAINDER 3);
CREATE TABLE stock_transactions_p4  PARTITION OF stock_transactions_part FOR VALUES WITH (MODULUS 16, REMAINDER 4);
CREATE TABLE stock_transactions_p5  PARTITION OF stock_transactions_part FOR VALUES WITH (MODULUS 16, REMAINDER 5);
CREATE TABLE stock_transactions_p6  PARTITION OF stock_transactions_part FOR VALUES WITH (MODULUS 16, REMAINDER 6);
CREATE TABLE stock_transactions_p7  PARTITION OF stock_transactions_part FOR VALUES WITH (MODULUS 16, REMAINDER 7);
CREATE TABLE stock_transactions_p8  PARTITION OF stock_transactions_part FOR VALUES WITH (MODULUS 16, REMAINDER 8);
CREATE TABLE stock_transactions_p9  PARTITION OF stock_transactions_part FOR VALUES WITH (MODULUS 16, REMAINDER 9);
CREATE TABLE stock_transactions_p10 PARTITION OF stock_transactions_part FOR VALUES WITH (MODULUS 16, REMAINDER 10);
CREATE TABLE stock_transactions_p11 PARTITION OF stock_transactions_part FOR VALUES WITH (MODULUS 16, REMAINDER 11);
CREATE TABLE stock_transactions_p12 PARTITION OF stock_transactions_part FOR VALUES WITH (MODULUS 16, REMAINDER 12);
CREATE TABLE stock_transactions_p13 PARTITION OF stock_transactions_part FOR VALUES WITH (MODULUS 16, REMAINDER 13);
CREATE TABLE stock_transactions_p14 PARTITION OF stock_transactions_part FOR VALUES WITH (MODULUS 16, REMAINDER 14);
CREATE TABLE stock_transactions_p15 PARTITION OF stock_transactions_part FOR VALUES WITH (MODULUS 16, REMAINDER 15);

INSERT INTO stock_transactions_part (
    id, company_id, godown_id, item_id, txn_type, direction,
    quantity, uom, rate, value,
    issued_to_type, issued_to_id, issued_to_name,
    reason_code, batch_no, reference_no, photo_url, notes,
    device_timestamp, server_timestamp, user_id, device_id,
    reversal_of, sync_status, created_at
)
SELECT
    id, company_id, godown_id, item_id, txn_type, direction,
    quantity, uom, rate, value,
    issued_to_type, issued_to_id, issued_to_name,
    reason_code, batch_no, reference_no, photo_url, notes,
    device_timestamp, server_timestamp, user_id, device_id,
    reversal_of, sync_status, created_at
FROM stock_transactions;

ALTER TABLE stock_transactions RENAME TO stock_transactions_old;
ALTER TABLE stock_transactions_part RENAME TO stock_transactions;
DROP TABLE stock_transactions_old;

ALTER TABLE stock_transactions
    ADD CONSTRAINT fk_stx_reversal
        FOREIGN KEY (company_id, reversal_of)
        REFERENCES stock_transactions(company_id, id) ON DELETE RESTRICT;

CREATE INDEX idx_stx_company_item_ts     ON stock_transactions (company_id, item_id, server_timestamp DESC);
CREATE INDEX idx_stx_company_ts          ON stock_transactions (company_id, server_timestamp DESC);
CREATE INDEX idx_stx_company_ts_id       ON stock_transactions (company_id, server_timestamp DESC, id DESC);
CREATE INDEX idx_stx_company_type_ts     ON stock_transactions (company_id, txn_type, server_timestamp DESC);
CREATE INDEX idx_stx_company_godown_item ON stock_transactions (company_id, godown_id, item_id);
CREATE INDEX idx_stx_issued_to           ON stock_transactions (company_id, issued_to_type, issued_to_id, server_timestamp DESC) WHERE issued_to_id IS NOT NULL;
CREATE INDEX idx_stx_user_ts             ON stock_transactions (company_id, user_id, server_timestamp DESC);
CREATE INDEX idx_stx_reversal            ON stock_transactions (reversal_of) WHERE reversal_of IS NOT NULL;
CREATE INDEX idx_stx_company_batch       ON stock_transactions (company_id, batch_no, server_timestamp DESC) WHERE batch_no IS NOT NULL;
CREATE INDEX idx_stx_godown_item_batch   ON stock_transactions (company_id, godown_id, item_id, batch_no) WHERE batch_no IS NOT NULL;
CREATE INDEX idx_stx_batch_trgm          ON stock_transactions USING gin (batch_no gin_trgm_ops) WHERE batch_no IS NOT NULL;
CREATE INDEX idx_stx_issued_to_name_trgm ON stock_transactions USING gin (issued_to_name gin_trgm_ops) WHERE issued_to_name IS NOT NULL;
CREATE INDEX idx_stx_reference_no_trgm   ON stock_transactions USING gin (reference_no gin_trgm_ops) WHERE reference_no IS NOT NULL;

CREATE TRIGGER trg_stx_no_update
    BEFORE UPDATE ON stock_transactions
    FOR EACH ROW EXECUTE FUNCTION prevent_ledger_mutation();

CREATE TRIGGER trg_stx_no_delete
    BEFORE DELETE ON stock_transactions
    FOR EACH ROW EXECUTE FUNCTION prevent_ledger_mutation();


-- 2. Partition audit_log by RANGE (created_at)
CREATE TABLE audit_log_part (
    id                  BIGINT NOT NULL DEFAULT nextval('audit_log_id_seq'),
    company_id          BIGINT REFERENCES companies(id) ON DELETE SET NULL,
    platform_admin_id   UUID REFERENCES platform_admin_users(admin_id) ON DELETE SET NULL,
    company_user_id     UUID REFERENCES company_users(user_id) ON DELETE SET NULL,
    device_id           VARCHAR(256),
    action              VARCHAR(100) NOT NULL,
    entity_type         VARCHAR(50) NOT NULL,
    entity_id           VARCHAR(100),
    before_json         JSONB,
    after_json          JSONB,
    ip_address          INET,
    user_agent          TEXT,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (id, created_at),
    CONSTRAINT chk_audit_actor CHECK (
        platform_admin_id IS NOT NULL OR company_user_id IS NOT NULL
    )
) PARTITION BY RANGE (created_at);

CREATE TABLE audit_log_2025    PARTITION OF audit_log_part FOR VALUES FROM ('2025-01-01 00:00:00+00') TO ('2026-01-01 00:00:00+00');
CREATE TABLE audit_log_2026    PARTITION OF audit_log_part FOR VALUES FROM ('2026-01-01 00:00:00+00') TO ('2027-01-01 00:00:00+00');
CREATE TABLE audit_log_2027    PARTITION OF audit_log_part FOR VALUES FROM ('2027-01-01 00:00:00+00') TO ('2028-01-01 00:00:00+00');
CREATE TABLE audit_log_2028    PARTITION OF audit_log_part FOR VALUES FROM ('2028-01-01 00:00:00+00') TO ('2029-01-01 00:00:00+00');
CREATE TABLE audit_log_default PARTITION OF audit_log_part DEFAULT;

INSERT INTO audit_log_part (
    id, company_id, platform_admin_id, company_user_id, device_id,
    action, entity_type, entity_id, before_json, after_json,
    ip_address, user_agent, created_at
)
SELECT
    id, company_id, platform_admin_id, company_user_id, device_id,
    action, entity_type, entity_id, before_json, after_json,
    ip_address, user_agent, created_at
FROM audit_log;

ALTER SEQUENCE audit_log_id_seq OWNED BY audit_log_part.id;
ALTER TABLE audit_log RENAME TO audit_log_old;
ALTER TABLE audit_log_part RENAME TO audit_log;
DROP TABLE audit_log_old;

CREATE INDEX idx_al_company_time        ON audit_log(company_id, created_at DESC) WHERE company_id IS NOT NULL;
CREATE INDEX idx_al_platform_admin_time ON audit_log(platform_admin_id, created_at DESC) WHERE platform_admin_id IS NOT NULL;
CREATE INDEX idx_al_company_user_time   ON audit_log(company_user_id, created_at DESC) WHERE company_user_id IS NOT NULL;
CREATE INDEX idx_al_action              ON audit_log(action, created_at DESC);
CREATE INDEX idx_al_entity              ON audit_log(entity_type, entity_id, created_at DESC);

CREATE TRIGGER trg_al_no_update
    BEFORE UPDATE ON audit_log
    FOR EACH ROW EXECUTE FUNCTION prevent_audit_mutation();

CREATE TRIGGER trg_al_no_delete
    BEFORE DELETE ON audit_log
    FOR EACH ROW EXECUTE FUNCTION prevent_audit_mutation();
-- ============================================================================
-- 0004: BOM, Multi-level ATP, Production Holds, and Line Production Runs
-- ============================================================================

-- 1. New permissions (bits 54..57)
INSERT INTO permissions (permission_name, description, category, module, scope, requires_tier, bit_index)
VALUES
('store.bom.view',           'View bills of materials and availability',                     'bom',        'store', 'company', 'basic', 54),
('store.bom.manage',         'Create and update bills of materials',                         'bom',        'store', 'company', 'basic', 55),
('store.production.manage',  'Start production runs, holds, and record run outputs',         'production', 'store', 'company', 'basic', 56),
('store.production.resolve', 'Owner-only resolution of production wastage and excess output','production', 'store', 'company', 'basic', 57)
ON CONFLICT (permission_name) DO NOTHING;

-- Backfill existing company roles
INSERT INTO company_role_permissions (role_id, permission_id)
SELECT cr.role_id, p.permission_id
FROM company_roles cr
JOIN permissions p
  ON (
    (cr.role_name = 'owner'       AND p.permission_name IN ('store.bom.view', 'store.bom.manage', 'store.production.manage', 'store.production.resolve'))
    OR (cr.role_name IN ('admin', 'supervisor') AND p.permission_name IN ('store.bom.view', 'store.bom.manage', 'store.production.manage'))
    OR (cr.role_name = 'storekeeper' AND p.permission_name IN ('store.bom.view', 'store.production.manage'))
  )
ON CONFLICT (role_id, permission_id) DO NOTHING;

-- 2. Add semi_finished item_type
ALTER TABLE items DROP CONSTRAINT IF EXISTS items_item_type_check;
ALTER TABLE items
    ADD CONSTRAINT items_item_type_check
    CHECK (item_type IN ('consumable', 'raw_material', 'semi_finished', 'finished_good', 'spare_part'));

-- 3. Add production_in txn_type on stock_transactions
ALTER TABLE stock_transactions DROP CONSTRAINT IF EXISTS stock_transactions_txn_type_check;
ALTER TABLE stock_transactions
    ADD CONSTRAINT stock_transactions_txn_type_check
    CHECK (txn_type IN ('opening', 'receipt', 'issue', 'return', 'adjustment', 'transfer_out', 'transfer_in', 'production_in'));

-- 4. Add production_alert notification type
ALTER TABLE notifications DROP CONSTRAINT IF EXISTS notifications_type_check;
ALTER TABLE notifications
    ADD CONSTRAINT notifications_type_check
    CHECK (type IN (
        'reorder', 'stock_out_risk', 'approval_request',
        'approval_result', 'weekly_summary',
        'variance_alert', 'expiry_alert', 'sync_failure',
        'item_issued', 'bulk_setup_result', 'production_alert'
    ));

-- 5. BOM Tables (supports batch yield e.g. 100 + 40 = 3750, decimals 0.5, and co-products)
CREATE TABLE bom_headers (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id      BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    product_item_id UUID NOT NULL REFERENCES items(id) ON DELETE RESTRICT,
    name            VARCHAR(150) NOT NULL DEFAULT 'Standard',
    output_qty      NUMERIC(14,4) NOT NULL CHECK (output_qty > 0),
    is_default      BOOLEAN NOT NULL DEFAULT false,
    is_active       BOOLEAN NOT NULL DEFAULT true,
    notes           TEXT,
    created_by      UUID REFERENCES company_users(user_id) ON DELETE SET NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (company_id, product_item_id, name)
);

CREATE INDEX idx_bom_headers_company_product ON bom_headers (company_id, product_item_id) WHERE is_active = true;

CREATE TRIGGER trg_bom_headers_updated_at
    BEFORE UPDATE ON bom_headers FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE bom_inputs (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    bom_id     UUID NOT NULL REFERENCES bom_headers(id) ON DELETE CASCADE,
    item_id    UUID NOT NULL REFERENCES items(id) ON DELETE RESTRICT,
    quantity   NUMERIC(14,4) NOT NULL CHECK (quantity > 0),
    sort_order INT NOT NULL DEFAULT 100,
    UNIQUE (bom_id, item_id)
);

CREATE INDEX idx_bom_inputs_bom ON bom_inputs (bom_id);

CREATE TABLE bom_co_outputs (
    id       UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    bom_id   UUID NOT NULL REFERENCES bom_headers(id) ON DELETE CASCADE,
    item_id  UUID NOT NULL REFERENCES items(id) ON DELETE RESTRICT,
    quantity NUMERIC(14,4) NOT NULL CHECK (quantity > 0),
    UNIQUE (bom_id, item_id)
);

CREATE INDEX idx_bom_co_outputs_bom ON bom_co_outputs (bom_id);

-- 6. Production Holds (Soft Reservations)
CREATE TABLE production_holds (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id      BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    godown_id       BIGINT NOT NULL REFERENCES company_locations(id) ON DELETE RESTRICT,
    product_item_id UUID NOT NULL REFERENCES items(id) ON DELETE RESTRICT,
    bom_id          UUID NOT NULL REFERENCES bom_headers(id) ON DELETE RESTRICT,
    hold_qty        NUMERIC(14,4) NOT NULL CHECK (hold_qty > 0),
    status          VARCHAR(20) NOT NULL DEFAULT 'active'
                    CHECK (status IN ('active', 'released', 'consumed')),
    reference_no    VARCHAR(100),
    notes           TEXT,
    created_by      UUID NOT NULL REFERENCES company_users(user_id) ON DELETE RESTRICT,
    released_by     UUID REFERENCES company_users(user_id) ON DELETE SET NULL,
    released_at     TIMESTAMPTZ,
    consumed_run_id UUID,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_ph_company_godown_status ON production_holds (company_id, godown_id, status, created_at DESC);

CREATE TRIGGER trg_production_holds_updated_at
    BEFORE UPDATE ON production_holds FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE production_hold_allocations (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    hold_id      UUID NOT NULL REFERENCES production_holds(id) ON DELETE CASCADE,
    company_id   BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    godown_id    BIGINT NOT NULL REFERENCES company_locations(id) ON DELETE RESTRICT,
    item_id      UUID NOT NULL REFERENCES items(id) ON DELETE RESTRICT,
    reserved_qty NUMERIC(14,4) NOT NULL CHECK (reserved_qty > 0),
    status       VARCHAR(20) NOT NULL DEFAULT 'active'
                 CHECK (status IN ('active', 'released', 'consumed')),
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (hold_id, item_id)
);

CREATE INDEX idx_pha_active
    ON production_hold_allocations (company_id, godown_id, item_id)
    WHERE status = 'active';

-- 7. Production Runs ("Line Started Today" + Yield Control Red/Green/Yellow + Owner Resolution)
CREATE TABLE production_runs (
    id                   UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id           BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    godown_id            BIGINT NOT NULL REFERENCES company_locations(id) ON DELETE RESTRICT,
    line_id              UUID NOT NULL REFERENCES cost_centers(id) ON DELETE RESTRICT,
    product_item_id      UUID NOT NULL REFERENCES items(id) ON DELETE RESTRICT,
    bom_id               UUID NOT NULL REFERENCES bom_headers(id) ON DELETE RESTRICT,
    hold_id              UUID REFERENCES production_holds(id) ON DELETE SET NULL,
    run_date             DATE NOT NULL,
    shift                VARCHAR(20),
    batch_no             VARCHAR(100) NOT NULL,
    expected_output      NUMERIC(14,4) NOT NULL CHECK (expected_output > 0),
    actual_good_qty      NUMERIC(14,4) NOT NULL DEFAULT 0 CHECK (actual_good_qty >= 0),
    reported_wastage_qty NUMERIC(14,4) NOT NULL DEFAULT 0 CHECK (reported_wastage_qty >= 0),
    approved_wastage_qty NUMERIC(14,4) NOT NULL DEFAULT 0 CHECK (approved_wastage_qty >= 0),
    wastage_reason       TEXT,
    yield_status         VARCHAR(20) NOT NULL DEFAULT 'in_progress'
                         CHECK (yield_status IN ('in_progress', 'red_shortage', 'green_ok', 'yellow_excess')),
    owner_resolved       BOOLEAN NOT NULL DEFAULT false,
    resolved_by          UUID REFERENCES company_users(user_id) ON DELETE SET NULL,
    resolved_at          TIMESTAMPTZ,
    resolution_notes     TEXT,
    notes                TEXT,
    started_by           UUID NOT NULL REFERENCES company_users(user_id) ON DELETE RESTRICT,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (company_id, batch_no)
);

CREATE INDEX idx_pr_company_date   ON production_runs (company_id, run_date DESC, created_at DESC);
CREATE INDEX idx_pr_company_status ON production_runs (company_id, yield_status, owner_resolved);

CREATE TRIGGER trg_production_runs_updated_at
    BEFORE UPDATE ON production_runs FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE production_run_materials (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    run_id       UUID NOT NULL REFERENCES production_runs(id) ON DELETE CASCADE,
    item_id      UUID NOT NULL REFERENCES items(id) ON DELETE RESTRICT,
    issued_qty   NUMERIC(14,4) NOT NULL DEFAULT 0,
    returned_qty NUMERIC(14,4) NOT NULL DEFAULT 0,
    last_txn_id  UUID,
    UNIQUE (run_id, item_id)
);

CREATE TABLE production_run_outputs (
    id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    run_id         UUID NOT NULL REFERENCES production_runs(id) ON DELETE CASCADE,
    item_id        UUID NOT NULL REFERENCES items(id) ON DELETE RESTRICT,
    good_qty       NUMERIC(14,4) NOT NULL DEFAULT 0 CHECK (good_qty >= 0),
    wastage_qty    NUMERIC(14,4) NOT NULL DEFAULT 0 CHECK (wastage_qty >= 0),
    wastage_reason TEXT,
    notes          TEXT,
    txn_id         UUID,
    entered_by     UUID NOT NULL REFERENCES company_users(user_id) ON DELETE RESTRICT,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_pro_run ON production_run_outputs (run_id, created_at DESC);
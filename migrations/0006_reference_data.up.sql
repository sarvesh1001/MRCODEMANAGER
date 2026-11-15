CREATE EXTENSION IF NOT EXISTS pg_trgm;

CREATE TABLE vendors (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id      BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    name            VARCHAR(255) NOT NULL,
    phone           VARCHAR(30),
    gstin           VARCHAR(20),
    address         TEXT,
    is_active       BOOLEAN NOT NULL DEFAULT true,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (company_id, name)
);

CREATE INDEX idx_vendors_company ON vendors(company_id) WHERE is_active = true;

CREATE TABLE categories (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id      BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    name            VARCHAR(100) NOT NULL,
    parent_id       UUID REFERENCES categories(id) ON DELETE SET NULL,
    default_item_class VARCHAR(20),
    default_issue_mode VARCHAR(20),
    display_order   INTEGER NOT NULL DEFAULT 100,
    is_active       BOOLEAN NOT NULL DEFAULT true,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (company_id, name)
);

CREATE INDEX idx_categories_company ON categories(company_id) WHERE is_active = true;
CREATE INDEX idx_categories_parent ON categories(parent_id) WHERE parent_id IS NOT NULL;

CREATE TABLE items (
    id                    UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id            BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    qr_token              VARCHAR(50) NOT NULL UNIQUE,
    sku                   VARCHAR(100),
    name                  VARCHAR(255) NOT NULL,
    short_name            VARCHAR(100),
    category_id           UUID REFERENCES categories(id) ON DELETE SET NULL,

    item_class            VARCHAR(20) NOT NULL DEFAULT 'overhead'
                          CHECK (item_class IN ('intensity', 'cadence', 'continuous', 'batch', 'overhead')),
    default_issue_mode    VARCHAR(20) NOT NULL DEFAULT 'department'
                          CHECK (default_issue_mode IN ('person', 'line', 'machine', 'department')),
    item_type             VARCHAR(20) NOT NULL DEFAULT 'consumable'
                          CHECK (item_type IN ('consumable', 'raw_material', 'finished_good', 'spare_part')),

    base_uom              VARCHAR(20) NOT NULL
                          CHECK (base_uom IN ('pcs', 'kg', 'g', 'litre', 'ml', 'metre', 'box', 'pack', 'roll', 'cone', 'drum', 'set')),
    issue_uom             VARCHAR(20) NOT NULL,
    conversion_factor     NUMERIC(14,6) NOT NULL DEFAULT 1
                          CHECK (conversion_factor > 0),
    grams_per_issue_unit  NUMERIC(14,4),
    pieces_per_issue_unit INTEGER,

    reorder_point         NUMERIC(14,4) NOT NULL DEFAULT 0,
    min_level             NUMERIC(14,4),
    max_level             NUMERIC(14,4),
    safety_stock          NUMERIC(14,4),
    lead_time_days        INTEGER,

    preferred_vendor_id   UUID REFERENCES vendors(id) ON DELETE SET NULL,
    last_purchase_rate    NUMERIC(14,4),
    moving_avg_rate       NUMERIC(14,4),

    shelf_life_days       INTEGER,
    default_qty           NUMERIC(14,4) DEFAULT 1,

    photo_url             TEXT,
    notes                 TEXT,

    is_active             BOOLEAN NOT NULL DEFAULT true,
    created_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (company_id, name)
);

CREATE INDEX idx_items_company_active ON items(company_id) WHERE is_active = true;
CREATE INDEX idx_items_category ON items(category_id) WHERE category_id IS NOT NULL;
CREATE INDEX idx_items_class ON items(company_id, item_class) WHERE is_active = true;
CREATE INDEX idx_items_name_trgm ON items USING gin (name gin_trgm_ops);

CREATE TABLE cost_centers (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id      BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    name            VARCHAR(255) NOT NULL,
    code            VARCHAR(50),
    type            VARCHAR(20) NOT NULL
                    CHECK (type IN ('department', 'line', 'machine', 'shift', 'office', 'maintenance')),
    parent_id       UUID REFERENCES cost_centers(id) ON DELETE SET NULL,
    display_order   INTEGER NOT NULL DEFAULT 100,
    is_active       BOOLEAN NOT NULL DEFAULT true,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (company_id, type, name)
);

CREATE INDEX idx_cost_centers_company ON cost_centers(company_id) WHERE is_active = true;
CREATE INDEX idx_cost_centers_type ON cost_centers(company_id, type) WHERE is_active = true;
CREATE INDEX idx_cost_centers_parent ON cost_centers(parent_id) WHERE parent_id IS NOT NULL;

CREATE TABLE persons (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id      BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    name            VARCHAR(255) NOT NULL,
    employee_code   VARCHAR(100),
    cost_center_id  UUID REFERENCES cost_centers(id) ON DELETE SET NULL,
    is_active       BOOLEAN NOT NULL DEFAULT true,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_persons_company ON persons(company_id) WHERE is_active = true;
CREATE INDEX idx_persons_name_trgm ON persons USING gin (name gin_trgm_ops);
CREATE INDEX idx_persons_cost_center ON persons(cost_center_id) WHERE cost_center_id IS NOT NULL;

CREATE TABLE item_vendors (
    item_id         UUID NOT NULL REFERENCES items(id) ON DELETE CASCADE,
    vendor_id       UUID NOT NULL REFERENCES vendors(id) ON DELETE CASCADE,
    last_rate       NUMERIC(14,4),
    last_purchase_at TIMESTAMPTZ,
    lead_time_days  INTEGER,
    is_preferred    BOOLEAN NOT NULL DEFAULT false,
    PRIMARY KEY (item_id, vendor_id)
);

CREATE TRIGGER trg_vendors_updated_at
    BEFORE UPDATE ON vendors FOR EACH ROW EXECUTE FUNCTION set_updated_at();
CREATE TRIGGER trg_categories_updated_at
    BEFORE UPDATE ON categories FOR EACH ROW EXECUTE FUNCTION set_updated_at();
CREATE TRIGGER trg_items_updated_at
    BEFORE UPDATE ON items FOR EACH ROW EXECUTE FUNCTION set_updated_at();
CREATE TRIGGER trg_cost_centers_updated_at
    BEFORE UPDATE ON cost_centers FOR EACH ROW EXECUTE FUNCTION set_updated_at();
CREATE TRIGGER trg_persons_updated_at
    BEFORE UPDATE ON persons FOR EACH ROW EXECUTE FUNCTION set_updated_at();
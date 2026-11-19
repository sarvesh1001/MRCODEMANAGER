-- ============================================================
-- Billing & subscription system
-- ============================================================
--
-- Layered design:
--   plans          → the pricing catalog (free / store / store_pro)
--   subscriptions  → which plan a company is currently on + period
--   companies      → caches plan + limits for fast reads
--   ResolvedLimits → override ?? plan_default ?? fallback
--
-- Twelve tables. Every one earns its keep. See the comments for the bug each
-- prevents.

-- ─────────────────────────────────────────────────────────────
-- 1. plans — the pricing catalog
-- ─────────────────────────────────────────────────────────────
--
-- Source of truth for limits. Plans live in the DB (not in Go constants) so
-- "bump Store from 3 users to 5" is an UPDATE, not a deploy.
-- -1 = unlimited. Positive integer = hard cap.

CREATE TABLE plans (
    code                        TEXT PRIMARY KEY,
    name                        TEXT NOT NULL,
    description                 TEXT,
    price_monthly_inr           NUMERIC(10,2) NOT NULL DEFAULT 0,
    price_yearly_inr            NUMERIC(10,2) NOT NULL DEFAULT 0,
    max_users                   INT NOT NULL,
    max_locations               INT NOT NULL,
    max_items                   INT NOT NULL,
    trial_days                  INT NOT NULL DEFAULT 0,
    features                    JSONB NOT NULL DEFAULT '{}'::jsonb,
    is_public                   BOOLEAN NOT NULL DEFAULT true,
    display_order               INT NOT NULL DEFAULT 100,
    is_active                   BOOLEAN NOT NULL DEFAULT true,
    razorpay_plan_id_monthly    TEXT,
    razorpay_plan_id_yearly     TEXT,
    created_at                  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at                  TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT chk_plans_limits CHECK (
        (max_users     = -1 OR max_users     >= 1) AND
        (max_locations = -1 OR max_locations >= 1) AND
        (max_items     = -1 OR max_items     >= 1)
    )
);

INSERT INTO plans (
    code, name, description,
    price_monthly_inr, price_yearly_inr,
    max_users, max_locations, max_items,
    trial_days, features, display_order
) VALUES
  ('free', 'Free', '1 user, 50 items, no leak report', 0, 0, 1, 1, 50, 0,
    '{"qr_scan":false,"leak_report":false,"reorder_alerts":false,
      "whatsapp_share":false,"multi_godown":false,"vendor_comparison":false,
      "stock_take":false}'::jsonb, 100),
  ('store', 'Store', '3 users, unlimited items, QR + leak report',
    800, 8000, 3, 1, -1, 30,
    '{"qr_scan":true,"leak_report":true,"reorder_alerts":true,
      "whatsapp_share":true,"multi_godown":false,"vendor_comparison":false,
      "stock_take":true}'::jsonb, 200),
  ('store_pro', 'Store Pro', 'Unlimited users, multi-godown, vendor comparison',
    1500, 15000, -1, -1, -1, 30,
    '{"qr_scan":true,"leak_report":true,"reorder_alerts":true,
      "whatsapp_share":true,"multi_godown":true,"vendor_comparison":true,
      "stock_take":true}'::jsonb, 300);

-- ─────────────────────────────────────────────────────────────
-- 2. subscriptions — the lifecycle
-- ─────────────────────────────────────────────────────────────
--
-- One row per continuous paid relationship. Upgrading plan = close old
-- subscription (status='expired') + open new row. Renewal of same plan =
-- extend period_end on existing row. This preserves price_locked_in across
-- renewals (existing customers keep old price when you raise it).

CREATE TABLE subscriptions (
    subscription_id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id              BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    plan_code               TEXT NOT NULL REFERENCES plans(code) ON DELETE RESTRICT,
    status                  TEXT NOT NULL
                            CHECK (status IN ('trialing', 'active', 'past_due', 'canceled', 'expired')),
    billing_cycle           TEXT NOT NULL
                            CHECK (billing_cycle IN ('monthly', 'yearly')),
    duration_days           INT NOT NULL,
    period_start            TIMESTAMPTZ NOT NULL,
    period_end              TIMESTAMPTZ NOT NULL,
    trial_start             TIMESTAMPTZ,
    trial_end               TIMESTAMPTZ,
    price_locked_in         NUMERIC(10,2) NOT NULL,
    currency                TEXT NOT NULL DEFAULT 'INR',
    auto_renew              BOOLEAN NOT NULL DEFAULT true,
    cancel_at_period_end    BOOLEAN NOT NULL DEFAULT false,
    canceled_at             TIMESTAMPTZ,
    cancel_reason           TEXT,
    gateway                 TEXT CHECK (gateway IS NULL OR gateway IN ('razorpay', 'stripe')),
    gateway_subscription_id TEXT,
    gateway_customer_id     TEXT,
    payment_link            TEXT,
    created_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT chk_sub_period CHECK (period_end > period_start)
);

-- Exactly one active subscription per company. Enforced at DB level; this
-- is the kind of rule that becomes silent data corruption if only enforced
-- in app code.
CREATE UNIQUE INDEX uniq_active_subscription_per_company
    ON subscriptions(company_id)
    WHERE status IN ('trialing', 'active', 'past_due');

CREATE INDEX idx_subscriptions_company
    ON subscriptions(company_id, created_at DESC);
CREATE INDEX idx_subscriptions_expiring
    ON subscriptions(status, period_end)
    WHERE status IN ('trialing', 'active', 'past_due');
CREATE INDEX idx_subscriptions_gateway_sub
    ON subscriptions(gateway, gateway_subscription_id)
    WHERE gateway_subscription_id IS NOT NULL;

-- ─────────────────────────────────────────────────────────────
-- 3. Alter companies — cache plan + limits + period
-- ─────────────────────────────────────────────────────────────
--
-- current_subscription_id is nullable (free plan has no subscription row).
-- plan is the cached effective plan; ResolvedLimits reads it.
-- *override columns are for negotiated deals — NULL means "use plan default".

ALTER TABLE companies
    ADD COLUMN current_subscription_id  UUID REFERENCES subscriptions(subscription_id) ON DELETE SET NULL,
    ADD COLUMN max_users_override       INT,
    ADD COLUMN max_locations_override   INT,
    ADD COLUMN max_items_override       INT,
    ADD COLUMN subscription_status      TEXT,
    ADD COLUMN current_period_start     TIMESTAMPTZ,
    ADD COLUMN current_period_end       TIMESTAMPTZ,
    ADD COLUMN grace_period_ends_at     TIMESTAMPTZ,
    ADD COLUMN suspended_at             TIMESTAMPTZ;

ALTER TABLE companies
    ADD CONSTRAINT chk_companies_overrides CHECK (
        (max_users_override     IS NULL OR max_users_override     = -1 OR max_users_override     >= 1) AND
        (max_locations_override IS NULL OR max_locations_override = -1 OR max_locations_override >= 1) AND
        (max_items_override     IS NULL OR max_items_override     = -1 OR max_items_override     >= 1)
    );

-- plans table just landed; safe to add FK on existing plan column.
-- Existing rows must have plan_code IN ('free','store','store_pro') — which
-- the current CHECK already enforces, so FK succeeds.
ALTER TABLE companies
    ADD CONSTRAINT fk_companies_plan_code
        FOREIGN KEY (plan) REFERENCES plans(code) ON UPDATE CASCADE;

-- The old CHECK on plan is now redundant; FK is stronger. Drop it.
ALTER TABLE companies DROP CONSTRAINT IF EXISTS companies_plan_check;

-- Extend status enum to include payment lifecycle states.
ALTER TABLE companies DROP CONSTRAINT IF EXISTS companies_status_check;
ALTER TABLE companies ADD CONSTRAINT companies_status_check CHECK (
    status IN ('trial', 'active', 'past_due', 'suspended', 'expired', 'closed')
);

CREATE INDEX idx_companies_expiring
    ON companies(current_period_end)
    WHERE status IN ('trial', 'active');
CREATE INDEX idx_companies_grace
    ON companies(grace_period_ends_at)
    WHERE status = 'past_due';

-- ─────────────────────────────────────────────────────────────
-- 4. subscription_events — audit of every state change
-- ─────────────────────────────────────────────────────────────
--
-- Separate from audit_log: typed, indexed, queryable. "Show me every
-- downgrade last month" is a one-liner here; unsearchable in audit_log's
-- JSONB.

CREATE TABLE subscription_events (
    event_id        UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    subscription_id UUID NOT NULL REFERENCES subscriptions(subscription_id) ON DELETE CASCADE,
    company_id      BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    event_type      TEXT NOT NULL CHECK (event_type IN (
        'trial_started', 'trial_ended', 'upgraded', 'downgraded',
        'renewed', 'payment_succeeded', 'payment_failed',
        'entered_grace', 'suspended', 'reactivated', 'canceled', 'expired'
    )),
    from_status     TEXT,
    to_status       TEXT,
    from_plan_code  TEXT,
    to_plan_code    TEXT,
    metadata        JSONB NOT NULL DEFAULT '{}'::jsonb,
    actor_type      TEXT NOT NULL CHECK (actor_type IN ('customer', 'admin', 'system', 'webhook')),
    actor_id        UUID,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_sub_events_sub     ON subscription_events(subscription_id, created_at DESC);
CREATE INDEX idx_sub_events_company ON subscription_events(company_id, created_at DESC);
CREATE INDEX idx_sub_events_type    ON subscription_events(event_type, created_at DESC);

-- ─────────────────────────────────────────────────────────────
-- 5. subscription_invoices — the bill
-- ─────────────────────────────────────────────────────────────

CREATE TABLE subscription_invoices (
    invoice_id       UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id       BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    subscription_id  UUID REFERENCES subscriptions(subscription_id) ON DELETE SET NULL,
    invoice_number   TEXT NOT NULL,
    invoice_date     TIMESTAMPTZ NOT NULL DEFAULT now(),
    period_start     TIMESTAMPTZ,
    period_end       TIMESTAMPTZ,
    currency         TEXT NOT NULL DEFAULT 'INR',
    subtotal         NUMERIC(10,2) NOT NULL DEFAULT 0,
    discount_amount  NUMERIC(10,2) NOT NULL DEFAULT 0,
    tax_amount       NUMERIC(10,2) NOT NULL DEFAULT 0,
    total            NUMERIC(10,2) NOT NULL DEFAULT 0,
    status           TEXT NOT NULL DEFAULT 'draft'
                     CHECK (status IN ('draft', 'open', 'paid', 'void', 'uncollectible')),
    issued_at        TIMESTAMPTZ,
    due_at           TIMESTAMPTZ,
    paid_at          TIMESTAMPTZ,
    voided_at        TIMESTAMPTZ,
    customer_gstin   TEXT,
    place_of_supply  TEXT,
    tax_type         TEXT CHECK (tax_type IS NULL OR tax_type IN ('cgst_sgst', 'igst', 'exempt')),
    pdf_url          TEXT,
    notes            TEXT,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (company_id, invoice_number)
);

CREATE INDEX idx_invoices_company        ON subscription_invoices(company_id, invoice_date DESC);
CREATE INDEX idx_invoices_status_due     ON subscription_invoices(status, due_at) WHERE status IN ('open', 'uncollectible');

-- ─────────────────────────────────────────────────────────────
-- 6. subscription_invoice_items — line items
-- ─────────────────────────────────────────────────────────────

CREATE TABLE subscription_invoice_items (
    item_id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    invoice_id      UUID NOT NULL REFERENCES subscription_invoices(invoice_id) ON DELETE CASCADE,
    description     TEXT NOT NULL,
    plan_code       TEXT REFERENCES plans(code) ON DELETE SET NULL,
    quantity        NUMERIC(10,4) NOT NULL DEFAULT 1,
    unit_price      NUMERIC(10,2) NOT NULL,
    amount          NUMERIC(10,2) NOT NULL,
    tax_rate        NUMERIC(5,2) NOT NULL DEFAULT 18.00,
    tax_amount      NUMERIC(10,2) NOT NULL DEFAULT 0,
    period_start    TIMESTAMPTZ,
    period_end      TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_invoice_items_invoice ON subscription_invoice_items(invoice_id);

-- ─────────────────────────────────────────────────────────────
-- 7. payments — every attempt
-- ─────────────────────────────────────────────────────────────
--
-- UNIQUE (gateway, gateway_payment_id) = idempotency for gateway webhooks.
-- Prevents double-crediting on retries. The #1 cause of SaaS billing
-- incidents (Razorpay retries webhooks 3x).

CREATE TABLE payments (
    payment_id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id           BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    invoice_id           UUID REFERENCES subscription_invoices(invoice_id) ON DELETE SET NULL,
    amount               NUMERIC(10,2) NOT NULL CHECK (amount > 0),
    currency             TEXT NOT NULL DEFAULT 'INR',
    status               TEXT NOT NULL DEFAULT 'created'
                         CHECK (status IN ('created', 'pending', 'succeeded', 'failed', 'refunded', 'partially_refunded')),
    method               TEXT CHECK (method IS NULL OR method IN (
                            'upi', 'card', 'netbanking', 'wallet', 'bank_transfer', 'cash', 'cheque')),
    gateway              TEXT CHECK (gateway IS NULL OR gateway IN ('razorpay', 'stripe')),
    gateway_order_id     TEXT,
    gateway_payment_id   TEXT,
    gateway_signature    TEXT,
    gateway_response     JSONB,
    reference_number     TEXT,
    notes                TEXT,
    initiated_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    paid_at              TIMESTAMPTZ,
    refunded_at          TIMESTAMPTZ,
    refund_reason        TEXT,
    recorded_by          UUID REFERENCES platform_admin_users(admin_id) ON DELETE SET NULL,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (gateway, gateway_payment_id)
);

CREATE INDEX idx_payments_company ON payments(company_id, created_at DESC);
CREATE INDEX idx_payments_invoice ON payments(invoice_id) WHERE invoice_id IS NOT NULL;
CREATE INDEX idx_payments_status  ON payments(status, created_at DESC);

-- ─────────────────────────────────────────────────────────────
-- 8. refunds — separate entity, not a mutation
-- ─────────────────────────────────────────────────────────────
--
-- Refunds have their own gateway IDs and audit needs. Mutating
-- payments.status = 'refunded' loses the "how much, when, why, by whom" trail.

CREATE TABLE refunds (
    refund_id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    payment_id         UUID NOT NULL REFERENCES payments(payment_id) ON DELETE CASCADE,
    company_id         BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    amount             NUMERIC(10,2) NOT NULL CHECK (amount > 0),
    reason             TEXT NOT NULL,
    status             TEXT NOT NULL DEFAULT 'pending'
                       CHECK (status IN ('pending', 'succeeded', 'failed')),
    gateway_refund_id  TEXT,
    gateway_response   JSONB,
    initiated_by       UUID REFERENCES platform_admin_users(admin_id) ON DELETE SET NULL,
    processed_at       TIMESTAMPTZ,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_refunds_payment ON refunds(payment_id);
CREATE INDEX idx_refunds_company ON refunds(company_id, created_at DESC);

-- ─────────────────────────────────────────────────────────────
-- 9. coupons — promo codes
-- ─────────────────────────────────────────────────────────────

CREATE TABLE coupons (
    coupon_id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    code                  TEXT NOT NULL UNIQUE,
    description           TEXT,
    discount_type         TEXT NOT NULL CHECK (discount_type IN ('percent', 'fixed_amount')),
    discount_value        NUMERIC(10,2) NOT NULL CHECK (discount_value > 0),
    max_redemptions       INT,
    current_redemptions   INT NOT NULL DEFAULT 0,
    valid_from            TIMESTAMPTZ NOT NULL DEFAULT now(),
    valid_until           TIMESTAMPTZ,
    applicable_plan_codes TEXT[],
    min_billing_cycle     TEXT CHECK (min_billing_cycle IS NULL OR min_billing_cycle IN ('monthly', 'yearly')),
    duration_months       INT,
    is_active             BOOLEAN NOT NULL DEFAULT true,
    created_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT chk_coupons_discount CHECK (
        (discount_type = 'percent' AND discount_value <= 100) OR
        (discount_type = 'fixed_amount')
    )
);

CREATE INDEX idx_coupons_active ON coupons(code) WHERE is_active = true;

-- ─────────────────────────────────────────────────────────────
-- 10. coupon_redemptions — one redemption per company per coupon
-- ─────────────────────────────────────────────────────────────

CREATE TABLE coupon_redemptions (
    redemption_id      UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    coupon_id          UUID NOT NULL REFERENCES coupons(coupon_id) ON DELETE CASCADE,
    company_id         BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    subscription_id    UUID REFERENCES subscriptions(subscription_id) ON DELETE SET NULL,
    invoice_id         UUID REFERENCES subscription_invoices(invoice_id) ON DELETE SET NULL,
    discount_applied   NUMERIC(10,2) NOT NULL,
    redeemed_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (coupon_id, company_id)
);

CREATE INDEX idx_coupon_redemptions_company ON coupon_redemptions(company_id);

-- ─────────────────────────────────────────────────────────────
-- 11. subscription_reminders — scheduled emails/SMS
-- ─────────────────────────────────────────────────────────────
--
-- UNIQUE (subscription_id, reminder_type) = "send trial_ending_7d exactly
-- once per subscription". Even if the cron runs 12 times, the customer
-- gets one email.

CREATE TABLE subscription_reminders (
    reminder_id     UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id      BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    subscription_id UUID REFERENCES subscriptions(subscription_id) ON DELETE CASCADE,
    reminder_type   TEXT NOT NULL CHECK (reminder_type IN (
        'trial_ending_7d', 'trial_ending_3d', 'trial_ending_1d', 'trial_ended',
        'renewal_due_7d', 'renewal_due_3d', 'renewal_due_1d', 'renewal_due_today',
        'renewed_successfully', 'payment_failed', 'grace_ending',
        'subscription_expired', 'subscription_canceled'
    )),
    scheduled_for   TIMESTAMPTZ NOT NULL,
    sent_at         TIMESTAMPTZ,
    channel         TEXT CHECK (channel IS NULL OR channel IN ('email', 'sms', 'whatsapp', 'push', 'in_app')),
    recipient       TEXT,
    subject         TEXT,
    body            TEXT,
    error           TEXT,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (subscription_id, reminder_type)
);

CREATE INDEX idx_reminders_pending ON subscription_reminders(scheduled_for) WHERE sent_at IS NULL;
CREATE INDEX idx_reminders_company ON subscription_reminders(company_id, created_at DESC);

-- ─────────────────────────────────────────────────────────────
-- 12. webhook_events — gateway callbacks
-- ─────────────────────────────────────────────────────────────
--
-- UNIQUE (gateway, gateway_event_id) = process each Razorpay webhook once,
-- even when it retries 3x. Store the raw payload so debugging is possible
-- later.

CREATE TABLE webhook_events (
    event_id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    gateway           TEXT NOT NULL CHECK (gateway IN ('razorpay', 'stripe')),
    gateway_event_id  TEXT NOT NULL,
    event_type        TEXT NOT NULL,
    payload           JSONB NOT NULL,
    status            TEXT NOT NULL DEFAULT 'pending'
                      CHECK (status IN ('pending', 'processed', 'failed', 'ignored')),
    error             TEXT,
    retry_count       INT NOT NULL DEFAULT 0,
    received_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    processed_at      TIMESTAMPTZ,
    UNIQUE (gateway, gateway_event_id)
);

CREATE INDEX idx_webhooks_status ON webhook_events(status, received_at) WHERE status = 'pending';

-- ─────────────────────────────────────────────────────────────
-- 13. billing_contacts — invoices go to finance, not the owner
-- ─────────────────────────────────────────────────────────────

CREATE TABLE billing_contacts (
    contact_id  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id  BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    name        TEXT NOT NULL,
    email       TEXT NOT NULL,
    phone       TEXT,
    gstin       TEXT,
    is_primary  BOOLEAN NOT NULL DEFAULT false,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_billing_contacts_company ON billing_contacts(company_id);

-- Only one primary contact per company.
CREATE UNIQUE INDEX uniq_primary_billing_contact_per_company
    ON billing_contacts(company_id) WHERE is_primary = true;

-- ─────────────────────────────────────────────────────────────
-- 14. Triggers
-- ─────────────────────────────────────────────────────────────

CREATE TRIGGER trg_plans_updated_at
    BEFORE UPDATE ON plans
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();
CREATE TRIGGER trg_subscriptions_updated_at
    BEFORE UPDATE ON subscriptions
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();
CREATE TRIGGER trg_invoices_updated_at
    BEFORE UPDATE ON subscription_invoices
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();
CREATE TRIGGER trg_payments_updated_at
    BEFORE UPDATE ON payments
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();
CREATE TRIGGER trg_coupons_updated_at
    BEFORE UPDATE ON coupons
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();
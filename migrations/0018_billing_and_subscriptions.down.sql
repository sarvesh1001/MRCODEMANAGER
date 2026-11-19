DROP TRIGGER IF EXISTS trg_coupons_updated_at ON coupons;
DROP TRIGGER IF EXISTS trg_payments_updated_at ON payments;
DROP TRIGGER IF EXISTS trg_invoices_updated_at ON subscription_invoices;
DROP TRIGGER IF EXISTS trg_subscriptions_updated_at ON subscriptions;
DROP TRIGGER IF EXISTS trg_plans_updated_at ON plans;

DROP TABLE IF EXISTS billing_contacts;
DROP TABLE IF EXISTS webhook_events;
DROP TABLE IF EXISTS subscription_reminders;
DROP TABLE IF EXISTS coupon_redemptions;
DROP TABLE IF EXISTS coupons;
DROP TABLE IF EXISTS refunds;
DROP TABLE IF EXISTS payments;
DROP TABLE IF EXISTS subscription_invoice_items;
DROP TABLE IF EXISTS subscription_invoices;
DROP TABLE IF EXISTS subscription_events;

-- companies FKs must go before subscriptions / plans tables
ALTER TABLE companies
    DROP CONSTRAINT IF EXISTS fk_companies_plan_code,
    DROP CONSTRAINT IF EXISTS chk_companies_overrides,
    DROP COLUMN IF EXISTS current_subscription_id,
    DROP COLUMN IF EXISTS max_users_override,
    DROP COLUMN IF EXISTS max_locations_override,
    DROP COLUMN IF EXISTS max_items_override,
    DROP COLUMN IF EXISTS subscription_status,
    DROP COLUMN IF EXISTS current_period_start,
    DROP COLUMN IF EXISTS current_period_end,
    DROP COLUMN IF EXISTS grace_period_ends_at,
    DROP COLUMN IF EXISTS suspended_at;

DROP TABLE IF EXISTS subscriptions;
DROP TABLE IF EXISTS plans;
DROP INDEX IF EXISTS idx_items_last_issued;
ALTER TABLE items
    DROP COLUMN IF EXISTS last_received_at,
    DROP COLUMN IF EXISTS last_issued_at;

DROP TABLE IF EXISTS reorder_rules;
DROP TABLE IF EXISTS monthly_consumption;
DROP TABLE IF EXISTS daily_consumption;
DROP TRIGGER IF EXISTS trg_persons_updated_at ON persons;
DROP TRIGGER IF EXISTS trg_cost_centers_updated_at ON cost_centers;
DROP TRIGGER IF EXISTS trg_items_updated_at ON items;
DROP TRIGGER IF EXISTS trg_categories_updated_at ON categories;
DROP TRIGGER IF EXISTS trg_vendors_updated_at ON vendors;

DROP TABLE IF EXISTS item_vendors;
DROP TABLE IF EXISTS persons;
DROP TABLE IF EXISTS cost_centers;
DROP TABLE IF EXISTS items;
DROP TABLE IF EXISTS categories;
DROP TABLE IF EXISTS vendors;
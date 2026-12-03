DROP INDEX IF EXISTS idx_collections_owner_parent_order;
ALTER TABLE collections
  DROP COLUMN IF EXISTS archived_at,
  DROP COLUMN IF EXISTS sort_order;

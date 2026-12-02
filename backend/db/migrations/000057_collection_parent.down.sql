-- Flattening the tree keeps every collection, so descendants come back to the
-- root level. Names that only differed by parent would collide there, and the
-- old UNIQUE(owner_id, name) cannot be restored over a collision, so it is only
-- re-created when the data still admits it.
DROP INDEX IF EXISTS collections_owner_parent_name;
DROP INDEX IF EXISTS idx_collections_parent;
ALTER TABLE collections DROP COLUMN IF EXISTS parent_id;

DO $$
BEGIN
  ALTER TABLE collections ADD CONSTRAINT collections_owner_id_name_key UNIQUE (owner_id, name);
EXCEPTION WHEN unique_violation OR duplicate_table THEN
  RAISE NOTICE 'collections: duplicate (owner_id, name) rows remain from nesting; leaving the constraint off';
END $$;

-- Collections keep their own order among siblings and can be archived without
-- losing their documents or tree position. Archiving a collection is applied
-- to its whole subtree so its nested papers disappear from discovery and chat
-- suggestions together with the collection itself.
ALTER TABLE collections
  ADD COLUMN IF NOT EXISTS sort_order INTEGER NOT NULL DEFAULT 0,
  ADD COLUMN IF NOT EXISTS archived_at TIMESTAMP;

-- Give existing rows a stable sibling order before the UI starts persisting
-- drag-and-drop changes. The id is only a deterministic tie-breaker for rows
-- created at the same instant.
WITH ranked AS (
  SELECT id, ROW_NUMBER() OVER (
    PARTITION BY owner_id, parent_id ORDER BY created_at, id
  ) - 1 AS position
  FROM collections
)
UPDATE collections c
SET sort_order = ranked.position
FROM ranked
WHERE c.id = ranked.id;

CREATE INDEX IF NOT EXISTS idx_collections_owner_parent_order
  ON collections (owner_id, parent_id, sort_order, name);

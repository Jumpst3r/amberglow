-- Nested collections: a collection may sit inside another one, and a share on
-- a parent grants the same permission on everything below it.
--
-- The tree is stored as a single parent pointer rather than a path string so a
-- move is one UPDATE and never has to rewrite descendants. Cycle prevention and
-- the depth cap live in db.MoveCollection, not in a trigger, so an illegal move
-- comes back as a clean 400 instead of a database error the API has to parse.
ALTER TABLE collections ADD COLUMN IF NOT EXISTS parent_id UUID REFERENCES collections(id) ON DELETE CASCADE;
CREATE INDEX IF NOT EXISTS idx_collections_parent ON collections(parent_id);

-- A name is only unique among its siblings now: two different parents may each
-- hold a "Drafts". The old table-level UNIQUE(owner_id, name) cannot express
-- that, and NULL parent_id would defeat a plain unique index (every NULL is
-- distinct), so the root level is folded onto a sentinel UUID instead.
ALTER TABLE collections DROP CONSTRAINT IF EXISTS collections_owner_id_name_key;
CREATE UNIQUE INDEX IF NOT EXISTS collections_owner_parent_name
  ON collections (owner_id, COALESCE(parent_id, '00000000-0000-0000-0000-000000000000'::uuid), name);

-- Some rows carry a collection only as text: imports that wrote the name but
-- never resolved the id, and anything that predates documents.collection_id.
-- That was survivable while retrieval filtered on the name; it is not once the
-- id is what a collection-scoped read matches on, so give them one. Every
-- collection is still flat at this point, which is why matching a name at the
-- root level is exact.
INSERT INTO collections (owner_id, name)
SELECT DISTINCT d.user_id, d.collection
FROM documents d
WHERE d.collection <> '' AND d.collection_id IS NULL AND d.user_id <> ''
ON CONFLICT (owner_id, COALESCE(parent_id, '00000000-0000-0000-0000-000000000000'::uuid), name) DO NOTHING;

UPDATE documents d
SET collection_id = c.id
FROM collections c
WHERE d.collection_id IS NULL AND d.collection <> ''
  AND c.owner_id = d.user_id AND c.parent_id IS NULL AND c.name = d.collection;

-- Retrieval scoped to a collection used to filter Qdrant on the collection
-- *name*, which stops being unique once collections nest. The filter moves to
-- collection_id over a subtree's ids, so every point that predates this needs
-- the id in its payload: enqueue the backfill on the existing payload-sync
-- queue, which the ingestion worker drains in the background.
INSERT INTO document_payload_queue (doc_id, field, value)
SELECT d.id::text, 'collection_id', d.collection_id::text
FROM documents d
WHERE d.collection_id IS NOT NULL
ON CONFLICT (doc_id, field) DO NOTHING;

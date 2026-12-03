DELETE FROM bib_feeds WHERE tag_id IS NOT NULL;
DROP INDEX IF EXISTS idx_bib_feeds_scope;
ALTER TABLE bib_feeds DROP CONSTRAINT IF EXISTS bib_feeds_one_scope;
ALTER TABLE bib_feeds DROP COLUMN IF EXISTS tag_id;
CREATE UNIQUE INDEX IF NOT EXISTS idx_bib_feeds_scope
    ON bib_feeds (user_id, COALESCE(collection_id, '00000000-0000-0000-0000-000000000000'::uuid));

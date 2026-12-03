-- A bibliography feed can also cover a tag: the papers carrying it, wherever
-- they are filed. Tags are how a reader groups papers across collections (a
-- thesis chapter, a reading-group week), and a .bib per chapter is exactly
-- what an Overleaf project wants.
--
-- A feed covers a collection, a tag, or (neither) the whole library. Deleting
-- the tag deletes its feed, as deleting a collection does.
ALTER TABLE bib_feeds ADD COLUMN IF NOT EXISTS tag_id UUID REFERENCES tags (id) ON DELETE CASCADE;

ALTER TABLE bib_feeds DROP CONSTRAINT IF EXISTS bib_feeds_one_scope;
ALTER TABLE bib_feeds ADD CONSTRAINT bib_feeds_one_scope
    CHECK (collection_id IS NULL OR tag_id IS NULL);

DROP INDEX IF EXISTS idx_bib_feeds_scope;
CREATE UNIQUE INDEX IF NOT EXISTS idx_bib_feeds_scope
    ON bib_feeds (user_id,
                  COALESCE(collection_id, '00000000-0000-0000-0000-000000000000'::uuid),
                  COALESCE(tag_id, '00000000-0000-0000-0000-000000000000'::uuid));

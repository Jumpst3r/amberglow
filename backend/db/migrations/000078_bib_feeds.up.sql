-- A bibliography feed is a secret URL serving one collection's (or the whole
-- library's) BibTeX without a session, for tools that can only fetch a plain
-- URL — Overleaf's "New file → From external URL" first among them.
--
-- collection_id NULL means the whole library. Each scope has at most one live
-- feed; making a new one replaces the old, which is how a leaked link is
-- rotated. Deleting the owner or the collection deletes the feed with it.
CREATE TABLE IF NOT EXISTS bib_feeds (
    id            UUID PRIMARY KEY,
    user_id       TEXT NOT NULL REFERENCES users (user_id) ON DELETE CASCADE,
    collection_id UUID REFERENCES collections (id) ON DELETE CASCADE,
    token         TEXT NOT NULL UNIQUE,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_used_at  TIMESTAMPTZ
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_bib_feeds_scope
    ON bib_feeds (user_id, COALESCE(collection_id, '00000000-0000-0000-0000-000000000000'::uuid));

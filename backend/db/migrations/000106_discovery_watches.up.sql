-- Saved topic watches: a reader can watch a topic ("open-vocabulary 3D
-- segmentation") for one collection without owning a paper on it, and recent
-- work matching it reaches that collection's feed as the "watch" lane.
--
-- A watch belongs to a collection ("" is the unfiled bucket): every
-- recommendation stays relative to a collection, and the collection's vectors
-- are what keep a query from the wrong field out.
CREATE TABLE IF NOT EXISTS discovery_watches (
    id         BIGSERIAL PRIMARY KEY,
    user_id    TEXT NOT NULL,
    collection TEXT NOT NULL DEFAULT '',
    query      TEXT NOT NULL CHECK (length(query) BETWEEN 3 AND 200),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    checked_at TIMESTAMPTZ,
    paused     BOOLEAN NOT NULL DEFAULT FALSE,
    last_error TEXT NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX IF NOT EXISTS discovery_watches_unique
    ON discovery_watches (user_id, collection, lower(query));
CREATE INDEX IF NOT EXISTS discovery_watches_due
    ON discovery_watches (checked_at NULLS FIRST) WHERE NOT paused;

-- A watch's current matches, replaced by each lookup. first_seen_at survives
-- a refresh, and drives both "new since your last visit" and the
-- notification. rank is the match's position after filtering (1 is best).
CREATE TABLE IF NOT EXISTS discovery_watch_items (
    watch_id      BIGINT NOT NULL REFERENCES discovery_watches (id) ON DELETE CASCADE,
    doi           TEXT NOT NULL,
    title         TEXT NOT NULL DEFAULT '',
    authors       TEXT NOT NULL DEFAULT '',
    pub_year      TEXT NOT NULL DEFAULT '',
    pub_date      TEXT NOT NULL DEFAULT '',
    venue         TEXT NOT NULL DEFAULT '',
    venue_type    TEXT NOT NULL DEFAULT '',
    cited_by      INTEGER,
    rank          INTEGER NOT NULL DEFAULT 1,
    first_seen_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (watch_id, doi)
);

-- Queries the light model suggested for a collection, cached for a week.
-- Nothing is watched until the reader accepts one.
CREATE TABLE IF NOT EXISTS discovery_watch_suggestions (
    user_id    TEXT NOT NULL,
    collection TEXT NOT NULL DEFAULT '',
    queries    JSONB NOT NULL DEFAULT '[]',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, collection)
);

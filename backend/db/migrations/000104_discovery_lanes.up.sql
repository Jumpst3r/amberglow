-- More ways into a collection's discovery feed than "cites it".
--
-- The feed was built only from papers citing the collection, so parallel work
-- that had not found the collection's papers yet, and the classics the
-- collection itself keeps citing, could never appear in it. Each source is a
-- "lane", and every feed row says which lane brought it:
--
--   cites       papers citing the collection (citing_papers, unchanged)
--   foundation  references several of the collection's papers cite that the
--               reader does not own (document_citations, computed live)
--   coupling    recent papers sharing several references with the collection
--   related     papers OpenAlex lists as related to the collection's papers
--   author      new papers by authors the reader follows
--
-- coupling and related are looked up from OpenAlex per collection, by the
-- ranking worker, and kept here until the next refresh replaces them.
-- strength is the lane's own measure (references shared, collection papers
-- related to), seeds are the collection's papers each row is tied to.
CREATE TABLE IF NOT EXISTS discovery_lane_items (
    user_id       TEXT NOT NULL,
    collection    TEXT NOT NULL DEFAULT '',
    lane          TEXT NOT NULL CHECK (lane IN ('coupling', 'related')),
    doi           TEXT NOT NULL,
    title         TEXT NOT NULL DEFAULT '',
    authors       TEXT NOT NULL DEFAULT '',
    pub_year      TEXT NOT NULL DEFAULT '',
    venue         TEXT NOT NULL DEFAULT '',
    venue_type    TEXT NOT NULL DEFAULT '',
    cited_by      INTEGER,
    strength      INTEGER NOT NULL DEFAULT 1,
    seeds         JSONB NOT NULL DEFAULT '[]',
    first_seen_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, collection, lane, doi)
);

-- When each collection's looked-up lanes were last refreshed.
CREATE TABLE IF NOT EXISTS discovery_lane_refresh (
    user_id      TEXT NOT NULL,
    collection   TEXT NOT NULL DEFAULT '',
    refreshed_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, collection)
);

-- Authors a reader follows, as OpenAlex identifies them. collection is the
-- collection the follow was made from, so the author's new work is offered
-- there even when none of the collection's papers name them.
CREATE TABLE IF NOT EXISTS followed_authors (
    user_id     TEXT NOT NULL,
    author_id   TEXT NOT NULL,
    name        TEXT NOT NULL DEFAULT '',
    affiliation TEXT NOT NULL DEFAULT '',
    collection  TEXT,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    checked_at  TIMESTAMPTZ,
    PRIMARY KEY (user_id, author_id)
);

-- Recent works by followed authors, refreshed daily. first_seen_at drives
-- both the "new since your last visit" marker and the notification.
CREATE TABLE IF NOT EXISTS followed_author_works (
    user_id       TEXT NOT NULL,
    author_id     TEXT NOT NULL,
    doi           TEXT NOT NULL,
    title         TEXT NOT NULL DEFAULT '',
    authors       TEXT NOT NULL DEFAULT '',
    pub_year      TEXT NOT NULL DEFAULT '',
    pub_date      TEXT NOT NULL DEFAULT '',
    venue         TEXT NOT NULL DEFAULT '',
    venue_type    TEXT NOT NULL DEFAULT '',
    cited_by      INTEGER,
    first_seen_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, author_id, doi),
    FOREIGN KEY (user_id, author_id) REFERENCES followed_authors (user_id, author_id) ON DELETE CASCADE
);

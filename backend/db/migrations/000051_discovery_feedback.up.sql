-- What the reader has already done with a discovery.
--
-- A discovery feed without this table can only ever grow stale: the same
-- papers, in the same order, every visit, with no way to say "not this one"
-- and no memory that a paper was already sent to the library. Both verdicts
-- are recorded here, so a paper the reader has dealt with leaves the feed and
-- stays gone.
--
-- The row is scoped to a collection because the question is: a paper that is
-- noise beside the robotics reading list can be exactly right beside the
-- vision one, and hiding it in the first must not hide it in the second.
--
-- doi is stored lower-cased, matching how discovery groups citing papers.
-- title is a copy taken when the verdict was recorded, so the "handled" list
-- can still name a paper that has since left the candidate set entirely.
CREATE TABLE IF NOT EXISTS discovery_feedback (
    user_id    TEXT NOT NULL,
    collection TEXT NOT NULL DEFAULT '',
    doi        TEXT NOT NULL,
    state      TEXT NOT NULL CHECK (state IN ('hidden', 'saved')),
    title      TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, collection, doi)
);

-- Every read is "everything this user has handled in this collection", either
-- to subtract it from the feed or to list it back for undoing.
CREATE INDEX IF NOT EXISTS idx_discovery_feedback_scope
    ON discovery_feedback(user_id, collection, created_at DESC);

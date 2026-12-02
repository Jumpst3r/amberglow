-- Discovery ranking becomes a background job.
--
-- The LLM pass that reranks a collection's feed and writes the one-line case
-- for each recommendation used to run inside the request that opened the
-- discovery page: the reader waited up to 45 seconds for a page they had
-- already been shown, and a collection nobody visited was never ranked at all.
-- Ranking is now scheduled — once a collection is big enough to be worth a
-- pass, again whenever it grows, and once a week regardless — so by the time
-- the page is opened the answer is already cached.
--
-- The queue is keyed by (user, collection) because that is the unit a ranking
-- speaks for. Enqueueing an already-queued collection is a no-op rather than a
-- second row: two library changes a minute apart are one pending question.
CREATE TABLE IF NOT EXISTS discovery_ranking_queue (
    user_id     TEXT        NOT NULL,
    collection  TEXT        NOT NULL,
    -- Why this pass was scheduled ("first", "grown", "weekly", "visit",
    -- "refresh"), carried through to the logs so a surprising bill can be
    -- traced back to what asked for it.
    reason      TEXT        NOT NULL DEFAULT '',
    -- forced passes skip the cache-still-covers check: the reader pressed the
    -- button and is watching for a different answer.
    forced      BOOLEAN     NOT NULL DEFAULT FALSE,
    enqueued_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    -- run_after holds a failed pass out of the queue for its backoff. It is
    -- also what keeps a permanently failing collection from being re-enqueued
    -- by the sweeper on every pass: the row stays, and the row is the lock.
    run_after   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    attempts    INT         NOT NULL DEFAULT 0,
    last_error  TEXT        NOT NULL DEFAULT '',
    claimed_at  TIMESTAMPTZ,
    claimed_by  TEXT        NOT NULL DEFAULT '',
    PRIMARY KEY (user_id, collection)
);

-- The claim query and the KEDA scaler both ask the same question: what is
-- unclaimed and due?
CREATE INDEX IF NOT EXISTS idx_discovery_ranking_queue_due
    ON discovery_ranking_queue (run_after)
    WHERE claimed_at IS NULL;

-- checked_at is when the scheduler last concluded a pass over this collection,
-- whether or not the model was called: a collection that gained a paper the
-- cached ranking has already judged needs no new pass, but it does need to
-- stop looking due.
--
-- It is separate from created_at, which stays "when this ranking was
-- generated" — the weekly refresh and the age the page displays are both about
-- the ranking, not about the last time anyone looked at it.
ALTER TABLE discovery_insights
    ADD COLUMN IF NOT EXISTS checked_at TIMESTAMPTZ NOT NULL DEFAULT NOW();

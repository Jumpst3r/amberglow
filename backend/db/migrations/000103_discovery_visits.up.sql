-- When a reader last opened each collection's discovery feed.
--
-- previous_seen_at is the visit before the current one, and is what "new since
-- your last visit" compares a paper's first sighting against: a session of
-- several page loads counts as one visit (see RecordDiscoveryVisit), so the
-- papers that were new when it began stay marked new until it ends.
CREATE TABLE IF NOT EXISTS discovery_visits (
    user_id          TEXT NOT NULL,
    collection       TEXT NOT NULL DEFAULT '',
    seen_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    previous_seen_at TIMESTAMPTZ,
    PRIMARY KEY (user_id, collection)
);

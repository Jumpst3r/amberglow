-- When a reader last opened the watching page (their topic watches and
-- followed authors in one place).
--
-- Same shape as discovery_visits, without the collection: previous_seen_at is
-- the visit before the current one and is the line "new since your last
-- visit" is drawn at, and seen_at is what the navigation's unseen count
-- compares a paper's first sighting against.
CREATE TABLE IF NOT EXISTS watchlist_visits (
    user_id          TEXT PRIMARY KEY,
    seen_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    previous_seen_at TIMESTAMPTZ
);

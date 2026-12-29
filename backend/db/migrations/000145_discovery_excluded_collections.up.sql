-- Collections a reader has taken out of discovery ("Do not show discovery picks
-- for this collection"). A row covers the collection and everything nested in
-- it, never what it is nested in. Keyed by id, not path, so the choice survives
-- a rename or a move. No rows: every collection is in discovery, as before.
CREATE TABLE IF NOT EXISTS discovery_excluded_collections (
    user_id       TEXT NOT NULL,
    collection_id UUID NOT NULL REFERENCES collections(id) ON DELETE CASCADE,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, collection_id)
);
CREATE INDEX IF NOT EXISTS idx_discovery_excluded_collections_collection
    ON discovery_excluded_collections (collection_id);

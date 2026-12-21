-- An owner's removal of a collection member. A share link made before the
-- removal no longer admits that account: without this, the removed member
-- could rejoin at once with the link they came in through.
CREATE TABLE IF NOT EXISTS collection_member_removals (
    collection_id UUID NOT NULL REFERENCES collections(id) ON DELETE CASCADE,
    user_id       TEXT NOT NULL,
    removed_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (collection_id, user_id)
);
CREATE INDEX IF NOT EXISTS idx_collection_member_removals_user ON collection_member_removals(user_id);

-- Per-user Read Later membership for documents a user does not own but can
-- access through a shared collection. The documents.read_later column stays the
-- owner's flag; this table holds each collaborator's own read-later set.
CREATE TABLE IF NOT EXISTS shared_read_later (
    user_id     TEXT NOT NULL,
    document_id UUID NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
    added_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, document_id)
);
CREATE INDEX IF NOT EXISTS idx_shared_read_later_user
    ON shared_read_later(user_id, added_at DESC);

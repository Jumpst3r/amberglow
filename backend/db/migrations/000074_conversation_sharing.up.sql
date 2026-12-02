-- Public, read-only links for individual conversations.
CREATE TABLE IF NOT EXISTS conversation_share_links (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    conversation_id  UUID NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
    token           TEXT NOT NULL UNIQUE,
    created_by      TEXT NOT NULL,
    revoked         BOOLEAN NOT NULL DEFAULT FALSE,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    expires_at      TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_conversation_share_links_conversation
    ON conversation_share_links(conversation_id);
CREATE INDEX IF NOT EXISTS idx_conversation_share_links_token
    ON conversation_share_links(token);

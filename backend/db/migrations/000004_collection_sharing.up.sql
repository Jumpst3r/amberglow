-- Phase 1a: Formalize collections as a first-class entity.
CREATE TABLE IF NOT EXISTS collections (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    owner_id   TEXT NOT NULL,
    name       TEXT NOT NULL,
    created_at TIMESTAMPTZ DEFAULT NOW(),
    updated_at TIMESTAMPTZ DEFAULT NOW(),
    UNIQUE(owner_id, name)
);
CREATE INDEX IF NOT EXISTS idx_collections_owner ON collections(owner_id);

-- Back-fill from existing documents.collection values.
INSERT INTO collections (owner_id, name)
SELECT DISTINCT user_id, collection FROM documents
WHERE collection != '' AND user_id != ''
ON CONFLICT (owner_id, name) DO NOTHING;

-- Add collection_id FK on documents.
ALTER TABLE documents ADD COLUMN IF NOT EXISTS collection_id UUID;
CREATE INDEX IF NOT EXISTS idx_documents_collection_id ON documents(collection_id);

-- Populate collection_id from back-filled data.
UPDATE documents d
SET collection_id = c.id
FROM collections c
WHERE d.user_id = c.owner_id AND d.collection = c.name AND d.collection != '';

-- Phase 1b: Share links (reusable — one link, many collaborators).
CREATE TABLE IF NOT EXISTS collection_share_links (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    collection_id UUID NOT NULL REFERENCES collections(id) ON DELETE CASCADE,
    token         TEXT NOT NULL UNIQUE,
    permission    TEXT NOT NULL DEFAULT 'read',
    created_by    TEXT NOT NULL,
    revoked       BOOLEAN NOT NULL DEFAULT FALSE,
    created_at    TIMESTAMPTZ DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_share_links_token ON collection_share_links(token);
CREATE INDEX IF NOT EXISTS idx_share_links_collection ON collection_share_links(collection_id);

-- Phase 1b-2: Collection members (one row per collaborator).
CREATE TABLE IF NOT EXISTS collection_members (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    collection_id UUID NOT NULL REFERENCES collections(id) ON DELETE CASCADE,
    user_id       TEXT NOT NULL,
    permission    TEXT NOT NULL DEFAULT 'read',
    share_link_id UUID REFERENCES collection_share_links(id) ON DELETE SET NULL,
    joined_at     TIMESTAMPTZ DEFAULT NOW(),
    UNIQUE(collection_id, user_id)
);
CREATE INDEX IF NOT EXISTS idx_members_user ON collection_members(user_id);
CREATE INDEX IF NOT EXISTS idx_members_collection ON collection_members(collection_id);

-- Phase 1c: Activity log for shared collections.
CREATE TABLE IF NOT EXISTS collection_activity (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    collection_id UUID NOT NULL REFERENCES collections(id) ON DELETE CASCADE,
    user_id       TEXT NOT NULL,
    user_name     TEXT NOT NULL DEFAULT '',
    user_avatar   TEXT NOT NULL DEFAULT '',
    action        TEXT NOT NULL,
    detail        JSONB DEFAULT '{}',
    created_at    TIMESTAMPTZ DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_activity_collection ON collection_activity(collection_id, created_at DESC);

-- Phase 1d: Highlight attribution columns.
ALTER TABLE highlights ADD COLUMN IF NOT EXISTS user_name TEXT NOT NULL DEFAULT '';
ALTER TABLE highlights ADD COLUMN IF NOT EXISTS user_avatar TEXT NOT NULL DEFAULT '';

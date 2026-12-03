-- Recreate the Views tables as migrations 000002 and 000041 left them. The
-- rows themselves are gone; this only restores the shape of the schema.
CREATE TABLE IF NOT EXISTS views (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id    TEXT NOT NULL,
    collection TEXT DEFAULT '',
    name       TEXT NOT NULL,
    created_at TIMESTAMP DEFAULT NOW(),
    updated_at TIMESTAMP DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_views_user ON views(user_id);

CREATE TABLE IF NOT EXISTS view_tags (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    view_id     UUID NOT NULL REFERENCES views(id) ON DELETE CASCADE,
    name        TEXT NOT NULL,
    position    INTEGER DEFAULT 0,
    created_at  TIMESTAMP DEFAULT NOW(),
    source      TEXT NOT NULL DEFAULT 'user',
    is_catchall BOOLEAN NOT NULL DEFAULT FALSE
);

CREATE INDEX IF NOT EXISTS idx_view_tags_view ON view_tags(view_id);

CREATE TABLE IF NOT EXISTS view_document_tags (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    view_tag_id UUID NOT NULL REFERENCES view_tags(id) ON DELETE CASCADE,
    document_id UUID NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
    created_at  TIMESTAMP DEFAULT NOW(),
    reasoning   TEXT DEFAULT '',
    confidence  TEXT DEFAULT '',
    UNIQUE(view_tag_id, document_id)
);

CREATE INDEX IF NOT EXISTS idx_view_doc_tags_tag ON view_document_tags(view_tag_id);

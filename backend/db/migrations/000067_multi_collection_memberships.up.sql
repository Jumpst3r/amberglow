-- A paper may belong to more than one collection. Keep documents.collection_id
-- as the legacy/primary membership for older integrations, while this table
-- is the authoritative set used by new library reads and writes.
CREATE TABLE IF NOT EXISTS document_collections (
    document_id   UUID NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
    collection_id UUID NOT NULL REFERENCES collections(id) ON DELETE CASCADE,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (document_id, collection_id)
);

CREATE INDEX IF NOT EXISTS idx_document_collections_collection
    ON document_collections(collection_id, document_id);

CREATE INDEX IF NOT EXISTS idx_document_collections_document
    ON document_collections(document_id, collection_id);

-- documents.collection_id predates a real foreign-key constraint. A deleted
-- collection can therefore leave a dangling legacy id behind. Clear those
-- references before copying the legacy membership into this FK-backed table;
-- such papers are already unfiled from the formal collection's perspective.
UPDATE documents d
SET collection_id = NULL
WHERE d.collection_id IS NOT NULL
  AND NOT EXISTS (
      SELECT 1 FROM collections c
      WHERE c.id = d.collection_id
  );

INSERT INTO document_collections (document_id, collection_id)
SELECT id, collection_id
FROM documents
WHERE collection_id IS NOT NULL
ON CONFLICT DO NOTHING;

-- Folders are deliberately owned by a user and are never shared. A collection
-- can be placed in one folder; leaving folder_id NULL keeps it at the root of
-- the visual organizer. This has no effect on collection membership or access.
CREATE TABLE IF NOT EXISTS collection_folders (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    owner_id   TEXT NOT NULL,
    name       TEXT NOT NULL,
    sort_order INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE(owner_id, name)
);

CREATE INDEX IF NOT EXISTS idx_collection_folders_owner_order
    ON collection_folders(owner_id, sort_order, name);

ALTER TABLE collections
    ADD COLUMN IF NOT EXISTS folder_id UUID REFERENCES collection_folders(id) ON DELETE SET NULL;

CREATE INDEX IF NOT EXISTS idx_collections_folder ON collections(folder_id);

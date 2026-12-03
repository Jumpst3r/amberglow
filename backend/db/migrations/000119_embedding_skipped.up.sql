-- Why a document's PDF was stored but not split into chunks and embedded, so
-- it cannot be searched or chatted with: 'too_large' when it has more chunks
-- than one document may hold. Empty for a normally indexed document.
ALTER TABLE documents ADD COLUMN IF NOT EXISTS embedding_skipped TEXT NOT NULL DEFAULT '';

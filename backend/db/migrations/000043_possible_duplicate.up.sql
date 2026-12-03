-- Post-ingestion duplicate detection.
--
-- Upload, URL import and the browser extension have only the PDF bytes at the
-- moment a document is staged, so they can match on content hash alone. Once
-- the worker has extracted the title and resolved the DOI, the same document
-- can be matched against the rest of the library on the work rather than on
-- the bytes — catching the case where the publisher PDF and the preprint of
-- one paper both landed.
--
-- The result is advisory: the document is kept and flagged, never deleted, and
-- the owner can dismiss the flag.
-- ON DELETE SET NULL so deleting the paper a flag points at clears the flag
-- rather than leaving it dangling at a document that no longer exists.
ALTER TABLE documents ADD COLUMN IF NOT EXISTS possible_duplicate_of UUID
    REFERENCES documents(id) ON DELETE SET NULL;
ALTER TABLE documents ADD COLUMN IF NOT EXISTS possible_duplicate_signal TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_documents_possible_duplicate_of
    ON documents(possible_duplicate_of) WHERE possible_duplicate_of IS NOT NULL;

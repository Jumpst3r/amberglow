-- A paper's cite key, fixed the first time it is cited or exported. Until now
-- the key was recomputed on every export from the author, year and title, so
-- correcting any of them (or a DBLP refetch replacing the cached entry) broke
-- every \cite a user had already written. Empty means "not yet assigned".
ALTER TABLE documents ADD COLUMN IF NOT EXISTS citation_key TEXT NOT NULL DEFAULT '';

-- Keys are unique within one owner's library, which is the scope a .bib export
-- covers. Trashed papers keep theirs, so restoring one cannot collide.
CREATE UNIQUE INDEX IF NOT EXISTS idx_documents_owner_citation_key
    ON documents (user_id, citation_key) WHERE citation_key <> '';

-- The upstream bibliographic record for the paper's DOI, as CSL-JSON (from
-- Crossref). Like raw_bibtex it is a cache: the row stays the source of truth,
-- and this only fills what the row leaves empty. '{}' records a lookup that
-- found nothing, so it is not retried on every citation.
ALTER TABLE documents ADD COLUMN IF NOT EXISTS raw_csl TEXT NOT NULL DEFAULT '';

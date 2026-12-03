-- The citation facts of a work that is not a paper, which no column holds:
-- a book's ISBN, edition and place of publication, a report's type, a talk's
-- event, a series. Keyed by CSL variable name ("ISBN", "edition",
-- "publisher-place", "genre", "event-title", "event-place",
-- "collection-title"), so every format reads them in one vocabulary. Written
-- by the owner and by imports; it wins over what a cached upstream record
-- says, so a correction survives a refetch. The API accepts only the keys in
-- db.WorkFieldKeys.
ALTER TABLE documents ADD COLUMN IF NOT EXISTS csl_fields JSONB NOT NULL DEFAULT '{}'::jsonb;

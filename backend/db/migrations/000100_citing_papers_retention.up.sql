-- Citing papers kept across refreshes.
--
-- A citer fetch is a bounded sample (newest plus most cited), so a refresh no
-- longer replaces a document's whole citer cache: rows the new sample does not
-- mention are kept, up to a cap. for_doi records which DOI of the document a
-- row was fetched for, so a row is only ever kept while the document still
-- has that DOI. Rows cached before this migration have '' and are replaced on
-- their next refresh, exactly as before.
--
-- first_seen_at is when a citer was first cached for the document. It survives
-- refreshes, and is what discovery's "new since your last visit" reads.
ALTER TABLE citing_papers
    ADD COLUMN IF NOT EXISTS for_doi TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS first_seen_at TIMESTAMPTZ NOT NULL DEFAULT NOW();
UPDATE citing_papers SET first_seen_at = fetched_at WHERE fetched_at IS NOT NULL;

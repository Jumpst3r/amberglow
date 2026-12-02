-- When the cited-by list was last fetched for a paper, and for which DOI. A
-- paper with no citing papers caches no rows, so without this marker every
-- open of its detail pane went back to OpenCitations and OpenAlex.
ALTER TABLE documents ADD COLUMN IF NOT EXISTS cited_by_checked_at TIMESTAMPTZ;
ALTER TABLE documents ADD COLUMN IF NOT EXISTS cited_by_checked_doi TEXT;

-- One-off: lift every stored cited-by count to its cached citing list, which
-- the cited-by read used to do per paper on every pane open. From here on the
-- writers keep the two in step (UpsertCitingPapers, SetDocumentCitationCount).
UPDATE documents d
SET citation_count = c.n, updated_at = NOW()
FROM (SELECT document_id, COUNT(*)::int AS n FROM citing_papers GROUP BY document_id) c
WHERE d.id = c.document_id
  AND d.deleted_at IS NULL
  AND d.citation_count_fetched_at IS NOT NULL
  AND COALESCE(d.citation_count, 0) < c.n;

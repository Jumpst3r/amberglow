-- Re-run the artifact detector once across the existing corpus after fixing
-- URL extraction. The backfill sets this marker again as each paper succeeds,
-- so later runs remain incremental.
UPDATE documents
SET artifact_scanned_at = NULL
WHERE is_research_paper
  AND deleted_at IS NULL
  AND pdf_blob_name <> '';

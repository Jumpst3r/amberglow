-- Recoverable deletion.
--
-- Deleting a paper was a bare DELETE, and the ingestion worker then dropped its
-- Qdrant chunks and its PDF blob; highlights, notes, tags and reading progress
-- went with the row through ON DELETE CASCADE. There was no undo, so a mis-click
-- on a bulk selection lost annotated papers for good.
--
-- deleted_at NULL is the live library — every read path filters on it — and a
-- timestamp is a paper in the trash, still whole, waiting for either a restore
-- or the reaper. deleted_by records who put it there, which matters for a paper
-- in a shared collection.
ALTER TABLE documents
  ADD COLUMN IF NOT EXISTS deleted_at TIMESTAMPTZ,
  ADD COLUMN IF NOT EXISTS deleted_by TEXT NOT NULL DEFAULT '';

-- Partial: the index is for the trash view and the reaper, and the live library
-- is the overwhelming majority of rows, which have nothing to store here.
CREATE INDEX IF NOT EXISTS idx_documents_deleted_at
  ON documents(deleted_at) WHERE deleted_at IS NOT NULL;

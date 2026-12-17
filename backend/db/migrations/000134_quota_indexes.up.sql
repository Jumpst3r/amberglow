-- The storage quota now counts every document row (live and trashed) and the
-- notes, conversations and highlights an account keeps. These indexes keep
-- the reads behind it cheap:
--
-- * documents by owner, covering the id (to reach the notes), the PDF size
--   and the trash mark, so the per-account totals are an index-only scan.
-- * highlights by their author, who is charged for them.
--
-- Built inside the migration's transaction, not CONCURRENTLY: golang-migrate
-- runs a file as one implicit transaction, which CREATE INDEX CONCURRENTLY
-- cannot run in, and a concurrent build that fails leaves an invalid index
-- that IF NOT EXISTS would then keep for good (see repairDirtyVersion). Each
-- build holds a SHARE lock on its table, blocking writes (not reads) for the
-- seconds it takes at this table size, once, at startup.
CREATE INDEX IF NOT EXISTS idx_documents_user_quota ON documents (user_id) INCLUDE (id, file_size_bytes, deleted_at);
CREATE INDEX IF NOT EXISTS idx_highlights_user ON highlights (user_id);

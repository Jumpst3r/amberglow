-- Provenance for view tags and document assignments: 'user' for manual
-- edits, 'llm' for AI-generated content. Refinement only replaces
-- llm-sourced rows, preserving manual curation. Existing rows default to
-- 'user' so nothing created before this migration can be auto-deleted.
ALTER TABLE view_tags ADD COLUMN IF NOT EXISTS source TEXT NOT NULL DEFAULT 'user';
ALTER TABLE view_tags ADD COLUMN IF NOT EXISTS is_catchall BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE view_document_tags ADD COLUMN IF NOT EXISTS source TEXT NOT NULL DEFAULT 'user';

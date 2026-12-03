-- Per-share-link landing page customization:
--   note            — optional message the owner writes for the recipients.
--   preview_doc_ids — owner-curated subset of documents shown as preview
--                     thumbnails on the landing page. Empty array means
--                     "fall back to the most recent documents".
ALTER TABLE collection_share_links ADD COLUMN IF NOT EXISTS note TEXT NOT NULL DEFAULT '';
ALTER TABLE collection_share_links ADD COLUMN IF NOT EXISTS preview_doc_ids JSONB NOT NULL DEFAULT '[]';

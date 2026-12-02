-- Auto-filing: where the import-time classifier put (or proposed to put) a
-- paper, so the library can offer Undo or a one-click "File it". One row per
-- document; a later decision replaces the earlier one.
--
-- status is one of:
--   filed      the paper was put in collection_id automatically
--   suggested  collection_id was proposed but the paper was left where it was
--              (medium confidence, a shared collection, or "suggest only")
--   accepted   the reader filed a suggestion
--   reverted   the reader undid an automatic filing
--   dismissed  the reader turned a suggestion down
--
-- No rationale is stored: the model is not asked for one, and nothing about
-- the decision is shown beyond where the paper went.
CREATE TABLE IF NOT EXISTS document_autofile (
    document_id   UUID PRIMARY KEY REFERENCES documents(id) ON DELETE CASCADE,
    collection_id UUID REFERENCES collections(id) ON DELETE SET NULL,
    confidence    TEXT NOT NULL,
    shared        BOOLEAN NOT NULL DEFAULT FALSE,
    status        TEXT NOT NULL,
    route         TEXT NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- off | suggest | on. "suggest" pre-fills the destination where someone is
-- choosing one and never files a paper nobody looked at.
ALTER TABLE user_preferences
  ADD COLUMN IF NOT EXISTS auto_file_mode TEXT NOT NULL DEFAULT 'suggest';

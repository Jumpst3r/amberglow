ALTER TABLE documents
    ADD COLUMN IF NOT EXISTS read_later BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS read_later_added_at TIMESTAMP;

CREATE INDEX IF NOT EXISTS idx_documents_read_later
    ON documents(user_id, read_later_added_at DESC)
    WHERE read_later = TRUE;

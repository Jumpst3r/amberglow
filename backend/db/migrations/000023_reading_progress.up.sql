ALTER TABLE documents
    ADD COLUMN IF NOT EXISTS read_pages_max INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS reading_progress_updated_at TIMESTAMP;

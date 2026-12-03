ALTER TABLE documents
    DROP COLUMN IF EXISTS read_pages_max,
    DROP COLUMN IF EXISTS reading_progress_updated_at;

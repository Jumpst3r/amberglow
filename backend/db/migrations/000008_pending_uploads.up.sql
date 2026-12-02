-- Replaces the in-memory pendingUploads map so multiple backend replicas can
-- share upload state. blob_name is empty when blob storage is not configured
-- and the PDF resides on the local filesystem (file_path).
CREATE TABLE IF NOT EXISTS pending_uploads (
    token        TEXT PRIMARY KEY,
    user_id      TEXT NOT NULL,
    file_name    TEXT NOT NULL,
    content_hash TEXT NOT NULL DEFAULT '',
    blob_name    TEXT NOT NULL DEFAULT '',
    file_path    TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_pending_uploads_user ON pending_uploads(user_id, created_at);

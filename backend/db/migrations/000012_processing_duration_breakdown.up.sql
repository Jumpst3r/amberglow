-- Add per-phase duration breakdown columns so the dashboard can show where
-- PDF processing time is actually spent (queue wait vs extraction vs post-extraction).
ALTER TABLE documents ADD COLUMN IF NOT EXISTS queue_duration_ms INTEGER DEFAULT 0;
ALTER TABLE documents ADD COLUMN IF NOT EXISTS extraction_duration_ms INTEGER DEFAULT 0;

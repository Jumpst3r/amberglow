ALTER TABLE documents ADD COLUMN IF NOT EXISTS retraction_acknowledged_at TIMESTAMPTZ;

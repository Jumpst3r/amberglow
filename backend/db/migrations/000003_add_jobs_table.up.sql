-- Persistent job tracking table.
CREATE TABLE IF NOT EXISTS jobs (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id          TEXT NOT NULL DEFAULT '',
    type             TEXT NOT NULL,
    status           TEXT NOT NULL DEFAULT 'running',
    progress_current INTEGER DEFAULT 0,
    progress_total   INTEGER DEFAULT 0,
    message          TEXT DEFAULT '',
    error_message    TEXT DEFAULT '',
    extra            JSONB DEFAULT '{}',
    started_at       TIMESTAMPTZ DEFAULT NOW(),
    updated_at       TIMESTAMPTZ DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_jobs_user_type ON jobs(user_id, type, started_at DESC);
CREATE INDEX IF NOT EXISTS idx_jobs_status ON jobs(status);

-- Admin maintenance jobs (metadata backfill, metadata refresh) record each run
-- here, so every API replica reports the same status, a run started on one
-- replica can be cancelled from another, and only one run of a kind is live.
CREATE TABLE IF NOT EXISTS admin_job_runs (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    kind             TEXT NOT NULL,
    status           TEXT NOT NULL DEFAULT 'running'
                     CHECK (status IN ('running', 'finished', 'cancelled', 'interrupted')),
    trigger          TEXT NOT NULL DEFAULT 'manual' CHECK (trigger IN ('manual', 'scheduled')),
    started_by       TEXT NOT NULL DEFAULT '',
    options          JSONB NOT NULL DEFAULT '{}',
    snapshot         JSONB NOT NULL DEFAULT '{}',
    cancel_requested BOOLEAN NOT NULL DEFAULT FALSE,
    started_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    heartbeat_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    finished_at      TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_admin_job_runs_kind ON admin_job_runs (kind, started_at DESC);
-- At most one live run per kind, across replicas.
CREATE UNIQUE INDEX IF NOT EXISTS idx_admin_job_runs_one_running
    ON admin_job_runs (kind) WHERE status = 'running';

-- When each job runs on its own: a schedule is due when no run of its kind
-- started within interval_days.
CREATE TABLE IF NOT EXISTS admin_job_schedules (
    kind          TEXT PRIMARY KEY,
    enabled       BOOLEAN NOT NULL DEFAULT TRUE,
    interval_days INTEGER NOT NULL DEFAULT 7 CHECK (interval_days BETWEEN 1 AND 90),
    updated_by    TEXT NOT NULL DEFAULT '',
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
INSERT INTO admin_job_schedules (kind) VALUES ('backfill-metadata'), ('refresh-metadata')
    ON CONFLICT (kind) DO NOTHING;

-- An admin can dismiss a failed job they have looked at, so it stops counting
-- towards the console's attention badge.
ALTER TABLE jobs ADD COLUMN IF NOT EXISTS dismissed_at TIMESTAMPTZ;

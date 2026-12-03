-- The admin citation backfill (fix cite keys, fetch Crossref records) changes
-- what users' citations say. Each run, and every citation it changed, field by
-- field, is recorded here so an operator can review exactly what moved.
CREATE TABLE IF NOT EXISTS citation_backfill_runs (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    started_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- NULL while running, or for a run whose replica stopped before finishing.
    finished_at TIMESTAMPTZ,
    started_by  TEXT NOT NULL DEFAULT '',
    counters    JSONB NOT NULL DEFAULT '{}'
);

CREATE TABLE IF NOT EXISTS citation_backfill_changes (
    id          BIGSERIAL PRIMARY KEY,
    run_id      UUID NOT NULL REFERENCES citation_backfill_runs(id) ON DELETE CASCADE,
    stage       TEXT NOT NULL CHECK (stage IN ('keys', 'crossref')),
    -- Deleting a paper (or an account) deletes its change history with it.
    document_id UUID NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
    user_id     TEXT NOT NULL DEFAULT '',
    -- The title when the change was made, so the log reads without a join.
    title       TEXT NOT NULL DEFAULT '',
    -- [{"field": "issued", "before": "2015", "after": "2015-05"}, …]
    fields      JSONB NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_citation_backfill_changes_run ON citation_backfill_changes (run_id, id);

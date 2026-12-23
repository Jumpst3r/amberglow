-- The figures and tables found in a document's PDF. key names one inside its
-- document ("figure-2") and stays the same when the PDF is read again; the
-- image is stored as figures/<document>/<key>.
CREATE TABLE IF NOT EXISTS document_figures (
    document_id  UUID NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
    key          TEXT NOT NULL,
    position     INTEGER NOT NULL,
    kind         TEXT NOT NULL CHECK (kind IN ('figure', 'table')),
    label        TEXT NOT NULL,
    caption      TEXT NOT NULL,
    page         INTEGER NOT NULL,
    body         TEXT NOT NULL DEFAULT '',
    mentions     JSONB NOT NULL DEFAULT '[]',
    width        INTEGER NOT NULL,
    height       INTEGER NOT NULL,
    content_type TEXT NOT NULL,
    PRIMARY KEY (document_id, key)
);

-- One row per document whose figures are read or waiting to be. version is the
-- extractor's; an older one makes the document eligible for the backfill.
-- run_id is the backfill run that queued it, NULL for a new upload.
CREATE TABLE IF NOT EXISTS document_figure_jobs (
    document_id UUID PRIMARY KEY REFERENCES documents(id) ON DELETE CASCADE,
    pdf_blob    TEXT NOT NULL,
    version     INTEGER NOT NULL,
    status      TEXT NOT NULL DEFAULT 'pending'
                CHECK (status IN ('pending', 'running', 'done', 'failed', 'cancelled')),
    run_id      UUID,
    attempts    INTEGER NOT NULL DEFAULT 0,
    error       TEXT NOT NULL DEFAULT '',
    figures     INTEGER NOT NULL DEFAULT 0,
    tables      INTEGER NOT NULL DEFAULT 0,
    claimed_at  TIMESTAMPTZ,
    claimed_by  TEXT NOT NULL DEFAULT '',
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_document_figure_jobs_open
    ON document_figure_jobs (updated_at) WHERE status IN ('pending', 'running');
CREATE INDEX IF NOT EXISTS idx_document_figure_jobs_run
    ON document_figure_jobs (run_id) WHERE run_id IS NOT NULL;

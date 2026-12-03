-- Async enrichment queue. Drained by ingestion-worker after the document is
-- already searchable in Qdrant and present in Postgres. Carries page1_text so
-- DOI extraction does not need to re-run pdftotext. See stage #2 of the
-- ingestion-pipeline latency plan.
CREATE TABLE IF NOT EXISTS enrichment_queue (
    job_id            TEXT PRIMARY KEY,
    doc_id            TEXT NOT NULL,
    user_id           TEXT NOT NULL DEFAULT '',
    is_research_paper BOOLEAN NOT NULL DEFAULT FALSE,
    page1_text        TEXT NOT NULL DEFAULT '',
    claimed_at        TIMESTAMPTZ,
    claimed_by        TEXT NOT NULL DEFAULT ''
);

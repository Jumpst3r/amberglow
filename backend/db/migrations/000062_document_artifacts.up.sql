-- Open-source artifacts found in an ingested research paper.  Candidates are
-- retained for the asynchronous classifier so detection can be audited and
-- retried without re-reading the PDF; only accepted rows are exposed to users.
CREATE TABLE IF NOT EXISTS document_artifacts (
    id              BIGSERIAL PRIMARY KEY,
    document_id     UUID NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
    original_url    TEXT NOT NULL,
    canonical_url   TEXT NOT NULL,
    provider        TEXT NOT NULL DEFAULT '',
    artifact_type   TEXT NOT NULL DEFAULT '',
    page            INTEGER NOT NULL DEFAULT 0,
    section_heading TEXT NOT NULL DEFAULT '',
    evidence_text   TEXT NOT NULL DEFAULT '',
    heuristic_score INTEGER NOT NULL DEFAULT 0,
    status          TEXT NOT NULL DEFAULT 'pending',
    confidence      REAL NOT NULL DEFAULT 0,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT document_artifacts_status_check
        CHECK (status IN ('pending', 'accepted', 'rejected', 'failed')),
    CONSTRAINT document_artifacts_type_check
        CHECK (artifact_type IN ('', 'code', 'data', 'model', 'other')),
    CONSTRAINT document_artifacts_page_check CHECK (page >= 0),
    CONSTRAINT document_artifacts_unique_url UNIQUE (document_id, canonical_url)
);

CREATE INDEX IF NOT EXISTS idx_document_artifacts_pending
    ON document_artifacts (status) WHERE status = 'pending';

CREATE INDEX IF NOT EXISTS idx_document_artifacts_document
    ON document_artifacts (document_id) WHERE status = 'accepted';

-- A paper with no candidate URLs still needs a durable completion marker, or
-- every admin backfill run would repeatedly extract it from blob storage.
ALTER TABLE documents
    ADD COLUMN IF NOT EXISTS artifact_scanned_at TIMESTAMPTZ;

CREATE INDEX IF NOT EXISTS idx_documents_artifact_scan_pending
    ON documents (created_at) WHERE is_research_paper AND deleted_at IS NULL AND artifact_scanned_at IS NULL;

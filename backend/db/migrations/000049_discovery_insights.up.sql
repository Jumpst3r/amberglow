-- Cache for LLM-generated discovery recommendations.
--
-- Ranking the discovery candidate set with the light model costs one upstream
-- call per user, so the result is cached against a fingerprint of the candidate
-- set it was produced from. A visit whose candidates hash the same reuses the
-- row; a library change (new paper, new citing data) changes the fingerprint
-- and the next visit regenerates.
CREATE TABLE IF NOT EXISTS discovery_insights (
    user_id      TEXT PRIMARY KEY,
    fingerprint  TEXT NOT NULL,
    payload      JSONB NOT NULL DEFAULT '{}',
    model        TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_discovery_insights_created ON discovery_insights(created_at);

-- Discovery aggregates citing_papers by DOI across every accessible document,
-- so the lookup is by citing_doi rather than by document. The existing index
-- only covers document_id.
CREATE INDEX IF NOT EXISTS idx_citing_papers_doi ON citing_papers(LOWER(citing_doi));

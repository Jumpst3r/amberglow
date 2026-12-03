-- Papers DBLP does not cover and whose first page prints no DOI are now looked
-- up by title on Crossref and OpenAlex. doi_lookup_at records when that search
-- last got an answer, matched or not, so the metadata backfill does not repeat
-- it on every run.
ALTER TABLE documents ADD COLUMN IF NOT EXISTS doi_lookup_at TIMESTAMPTZ;

-- The metadata backfill now logs the citations it changes in the same tables as
-- the citation backfill. kind tells the two jobs' runs apart; note carries how a
-- change came about (which record a paper was matched to, and on what evidence).
ALTER TABLE citation_backfill_runs
    ADD COLUMN IF NOT EXISTS kind TEXT NOT NULL DEFAULT 'citations';
ALTER TABLE citation_backfill_runs DROP CONSTRAINT IF EXISTS citation_backfill_runs_kind_check;
ALTER TABLE citation_backfill_runs
    ADD CONSTRAINT citation_backfill_runs_kind_check CHECK (kind IN ('citations', 'metadata'));
CREATE INDEX IF NOT EXISTS idx_citation_backfill_runs_kind ON citation_backfill_runs (kind, started_at DESC);

ALTER TABLE citation_backfill_changes ADD COLUMN IF NOT EXISTS note TEXT NOT NULL DEFAULT '';
ALTER TABLE citation_backfill_changes DROP CONSTRAINT IF EXISTS citation_backfill_changes_stage_check;
ALTER TABLE citation_backfill_changes
    ADD CONSTRAINT citation_backfill_changes_stage_check
    CHECK (stage IN ('names', 'keys', 'crossref', 'dblp', 'title', 'creators'));

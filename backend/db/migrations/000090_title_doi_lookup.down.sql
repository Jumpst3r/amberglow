DELETE FROM citation_backfill_runs WHERE kind = 'metadata';
ALTER TABLE citation_backfill_changes DROP CONSTRAINT IF EXISTS citation_backfill_changes_stage_check;
ALTER TABLE citation_backfill_changes
    ADD CONSTRAINT citation_backfill_changes_stage_check CHECK (stage IN ('names', 'keys', 'crossref'));
ALTER TABLE citation_backfill_changes DROP COLUMN IF EXISTS note;

DROP INDEX IF EXISTS idx_citation_backfill_runs_kind;
ALTER TABLE citation_backfill_runs DROP CONSTRAINT IF EXISTS citation_backfill_runs_kind_check;
ALTER TABLE citation_backfill_runs DROP COLUMN IF EXISTS kind;

ALTER TABLE documents DROP COLUMN IF EXISTS doi_lookup_at;

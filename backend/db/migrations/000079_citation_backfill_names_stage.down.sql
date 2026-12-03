DELETE FROM citation_backfill_changes WHERE stage = 'names';
ALTER TABLE citation_backfill_changes DROP CONSTRAINT IF EXISTS citation_backfill_changes_stage_check;
ALTER TABLE citation_backfill_changes
    ADD CONSTRAINT citation_backfill_changes_stage_check CHECK (stage IN ('keys', 'crossref'));

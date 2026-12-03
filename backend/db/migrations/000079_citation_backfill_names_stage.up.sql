-- The citation backfill gained a first stage that repairs author names an
-- affiliation had been parsed into, and logs those changes like the others.
ALTER TABLE citation_backfill_changes DROP CONSTRAINT IF EXISTS citation_backfill_changes_stage_check;
ALTER TABLE citation_backfill_changes
    ADD CONSTRAINT citation_backfill_changes_stage_check CHECK (stage IN ('names', 'keys', 'crossref'));

ALTER TABLE citing_papers
    DROP COLUMN IF EXISTS first_seen_at,
    DROP COLUMN IF EXISTS for_doi;

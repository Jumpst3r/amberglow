ALTER TABLE citing_papers
    DROP COLUMN IF EXISTS citation_count_fetched_at,
    DROP COLUMN IF EXISTS venue_type,
    DROP COLUMN IF EXISTS cited_by_count;

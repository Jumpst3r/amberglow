-- Impact signals for discovery candidates.
--
-- cited_by_count is the citing paper's own global citation count (OpenAlex),
-- NULL when it has never been looked up, so "unknown" stays distinct from a
-- genuine 0. venue_type is the OpenAlex source type of the paper's primary
-- location ("journal", "conference", "repository", ...), which separates
-- peer-reviewed venues from preprint servers. citation_count_fetched_at
-- throttles refreshes: counts drift, but not fast enough to re-ask weekly.
ALTER TABLE citing_papers
    ADD COLUMN IF NOT EXISTS cited_by_count INTEGER,
    ADD COLUMN IF NOT EXISTS venue_type TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS citation_count_fetched_at TIMESTAMPTZ;

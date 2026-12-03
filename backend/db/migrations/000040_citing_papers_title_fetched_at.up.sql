-- Records the last time we attempted to resolve a citing paper's title from
-- OpenAlex. OpenCitations supplies citation edges but frequently no title, so
-- those rows would otherwise render as "Untitled paper" on the discovery page.
-- A background pass fills the missing titles from OpenAlex; this column throttles
-- retries so DOIs OpenAlex genuinely cannot resolve are not re-queried on every
-- discovery visit. NULL means "never attempted" (all pre-existing rows), so they
-- are picked up on the next pass.
ALTER TABLE citing_papers ADD COLUMN IF NOT EXISTS title_fetched_at TIMESTAMP DEFAULT NULL;

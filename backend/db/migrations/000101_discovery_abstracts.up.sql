-- Abstracts of discovery candidates, as OpenAlex reports them.
--
-- The ranking pass judges topical fit, which a title alone barely shows, so
-- the papers it is about to rank have their abstracts looked up first. They
-- are public bibliographic data, keyed by DOI and shared across readers: the
-- same paper cites many libraries. An empty abstract is a real answer ("OpenAlex
-- has none"), and fetched_at keeps it from being asked again every pass.
CREATE TABLE IF NOT EXISTS discovery_abstracts (
    doi        TEXT PRIMARY KEY,
    abstract   TEXT NOT NULL DEFAULT '',
    fetched_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

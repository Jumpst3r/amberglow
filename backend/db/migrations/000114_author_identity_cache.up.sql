-- Which OpenAlex author profile a name on a paper belongs to, with the ORCID
-- and the affiliation given on that paper. Public bibliographic data keyed by
-- (DOI, normalised name), so it is shared across readers and holds nothing of
-- any one of them. author_id '' records a lookup that found no one, so a name
-- OpenAlex cannot place is not asked about on every search.
CREATE TABLE IF NOT EXISTS author_identity_cache (
    doi          TEXT NOT NULL,
    name_key     TEXT NOT NULL,
    author_id    TEXT NOT NULL DEFAULT '',
    display_name TEXT NOT NULL DEFAULT '',
    orcid        TEXT NOT NULL DEFAULT '',
    affiliation  TEXT NOT NULL DEFAULT '',
    resolved_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (doi, name_key)
);

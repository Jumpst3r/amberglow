-- Structured creators, replacing the heuristic re-parse of documents.authors.
--
-- documents.authors is one TEXT column, and every consumer used to re-parse it
-- at read time with a heuristic that could not tell "Smith, J., Doe, A." from a
-- single "Last, First"; that read "World Health Organization" as a personal
-- name; and that had no notion of a role, so an edited volume's editors were
-- emitted as its authors in every export format.
--
-- The upstream records we already fetch carry the split names: DBLP holds an
-- exact author and editor list per record, and Crossref returns given/family
-- separately. This table is where that structure now lands instead of being
-- flattened away.
--
-- documents.authors stays, as a derived display and search column: it feeds the
-- generated search_vector (000044) and the Qdrant point payload. It is rewritten
-- from these rows whenever they change, so nothing downstream has to move.
CREATE TABLE IF NOT EXISTS document_creators (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    document_id UUID NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
    position    INTEGER NOT NULL,
    role        TEXT NOT NULL DEFAULT 'author',  -- author|editor|translator|contributor
    family      TEXT NOT NULL DEFAULT '',
    given       TEXT NOT NULL DEFAULT '',
    -- An institutional or mononymous name, kept whole: family and given are
    -- empty when this is set, so no formatter tries to initialise it.
    literal     TEXT NOT NULL DEFAULT '',
    -- Which record the name came from: dblp|crossref|openalex|parsed|user.
    -- 'user' is never overwritten by a refetch, so a correction survives.
    source      TEXT NOT NULL DEFAULT '',
    UNIQUE (document_id, role, position)
);

CREATE INDEX IF NOT EXISTS idx_document_creators_doc ON document_creators(document_id);
CREATE INDEX IF NOT EXISTS idx_document_creators_family ON document_creators(lower(family));

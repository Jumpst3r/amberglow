-- Semantic matching for discovery: a measure of what a candidate is about,
-- next to the citation ties that say how it is connected.
--
-- Vectors come from the same embedding deployment as the RAG chunks, stored as
-- little-endian float32 (BYTEA, 4 bytes per dimension). model records which
-- deployment made a vector: one from another model is not comparable, and is
-- re-embedded rather than read.

-- Candidate vectors, by DOI. "title + abstract" of public bibliographic
-- records, shared across readers like discovery_abstracts.
CREATE TABLE IF NOT EXISTS discovery_embeddings (
    doi         TEXT PRIMARY KEY,
    model       TEXT NOT NULL,
    vector      BYTEA NOT NULL,
    embedded_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- One vector per library document. source is "abstract" (title + abstract,
-- embedded exactly as candidates are, so the two are on one scale) or
-- "chunks" (the length-weighted mean of the document's chunk vectors, for a
-- document with no abstract). content_hash is the hash of the text embedded,
-- so a corrected abstract is re-embedded.
CREATE TABLE IF NOT EXISTS document_embeddings (
    doc_id       UUID PRIMARY KEY REFERENCES documents (id) ON DELETE CASCADE,
    model        TEXT NOT NULL,
    source       TEXT NOT NULL CHECK (source IN ('abstract', 'chunks')),
    content_hash TEXT NOT NULL DEFAULT '',
    vector       BYTEA NOT NULL,
    embedded_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- A collection's centres: its centroid first, then up to five medoids (the
-- most central documents of k-means clusters over its document vectors), so
-- a collection about two things has more than one centre. fingerprint hashes
-- the document vectors they were computed from.
CREATE TABLE IF NOT EXISTS discovery_collection_centres (
    user_id     TEXT NOT NULL,
    collection  TEXT NOT NULL DEFAULT '',
    model       TEXT NOT NULL,
    dims        INTEGER NOT NULL,
    centres     BYTEA NOT NULL,
    documents   INTEGER NOT NULL DEFAULT 0,
    fingerprint TEXT NOT NULL DEFAULT '',
    computed_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, collection)
);

-- Each candidate's similarity to its collection: the best cosine against the
-- collection's centres. Computed by the ranking worker (and the topic-watch
-- sweep), read by feed builds, which never call the embeddings API.
CREATE TABLE IF NOT EXISTS discovery_similarity (
    user_id     TEXT NOT NULL,
    collection  TEXT NOT NULL DEFAULT '',
    doi         TEXT NOT NULL,
    similarity  REAL NOT NULL,
    computed_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, collection, doi)
);

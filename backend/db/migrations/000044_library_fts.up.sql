-- Full-text search over the library.
--
-- Library search was a client-side substring match over title, authors,
-- filename, DOI, venue and year. Abstracts were stored and not searched;
-- notes, highlights and tag names were not searched at all. Finding "the
-- paper with that phrase in it" meant going through the LLM answer pipeline
-- and reading prose, rather than getting the document back.
--
-- The vector is generated rather than trigger-maintained so it can never
-- drift from the row. Weights follow Postgres convention: A is the title,
-- B the authors, C the venue and publisher, D the abstract — so a title hit
-- outranks a passing mention in an abstract.
ALTER TABLE documents ADD COLUMN IF NOT EXISTS search_vector tsvector
    GENERATED ALWAYS AS (
        setweight(to_tsvector('english', coalesce(description, '')), 'A') ||
        setweight(to_tsvector('simple',  coalesce(file_name, '')),   'A') ||
        setweight(to_tsvector('simple',  coalesce(authors, '')),     'B') ||
        setweight(to_tsvector('simple',  coalesce(venue, '')),       'C') ||
        setweight(to_tsvector('simple',  coalesce(publisher, '')),   'C') ||
        setweight(to_tsvector('english', coalesce(abstract, '')),    'D')
    ) STORED;

CREATE INDEX IF NOT EXISTS idx_documents_search_vector
    ON documents USING GIN (search_vector);

-- Trigram index on the title for prefix and misspelling tolerance, which
-- to_tsquery alone does not give. Strictly optional: nothing in the search
-- path requires it, so the extension is best-effort.
--
-- The handler catches OTHERS rather than a list of SQLSTATEs on purpose.
-- Managed Postgres refuses extensions in ways that are neither
-- insufficient_privilege nor undefined_file — Azure Flexible Server, which
-- is what production runs on, raises feature_not_supported ("extension
-- pg_trgm is not allow-listed for the azure.extensions server parameter")
-- unless the extension has been added to that allow-list. An uncaught error
-- there aborts the whole migration and leaves the schema version dirty, so
-- an optional index takes the backend down. Anything we cannot create, we
-- skip.
DO $$
BEGIN
    CREATE EXTENSION IF NOT EXISTS pg_trgm;
EXCEPTION WHEN OTHERS THEN
    RAISE NOTICE 'pg_trgm unavailable (%); falling back to tsvector search only', SQLERRM;
END
$$;

-- Separate block: the index is attempted only once the extension is known to
-- be installed, so a missing gin_trgm_ops operator class is never an error.
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'pg_trgm') THEN
        CREATE INDEX IF NOT EXISTS idx_documents_description_trgm
            ON documents USING GIN (description gin_trgm_ops);
    END IF;
END
$$;

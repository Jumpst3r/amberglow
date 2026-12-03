-- Recreate rag_config in the shape migrations 000006, 000010, 000014, 000021
-- and 000030 left it. The rows themselves are gone; this only restores the
-- shape of the schema.
CREATE TABLE IF NOT EXISTS rag_config (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    version    INTEGER NOT NULL,
    label      TEXT NOT NULL DEFAULT '',
    is_active  BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    -- RAG retrieval constants
    rerank_top_k        INTEGER NOT NULL DEFAULT 8,
    max_chunks_per_doc  INTEGER NOT NULL DEFAULT 3,
    rerank_candidates   INTEGER NOT NULL DEFAULT 50,
    num_query_variants  INTEGER NOT NULL DEFAULT 3,
    single_doc_top_k    INTEGER NOT NULL DEFAULT 20,
    relevance_threshold DOUBLE PRECISION NOT NULL DEFAULT 0.3,
    -- LLM prompts
    metadata_extraction_prompt TEXT NOT NULL DEFAULT '',
    rewrite_query_prompt       TEXT NOT NULL DEFAULT '',
    contextualize_query_prompt TEXT NOT NULL DEFAULT '',
    answer_prompt              TEXT NOT NULL DEFAULT '',
    single_doc_answer_prompt   TEXT NOT NULL DEFAULT '',
    -- Per-step model selection ("light" or "heavy")
    metadata_extraction_model TEXT NOT NULL DEFAULT 'heavy',
    rewrite_query_model       TEXT NOT NULL DEFAULT 'light',
    contextualize_query_model TEXT NOT NULL DEFAULT 'light',
    answer_model              TEXT NOT NULL DEFAULT 'heavy',
    single_doc_answer_model   TEXT NOT NULL DEFAULT 'heavy'
);

-- Only one config can be active at a time.
CREATE UNIQUE INDEX IF NOT EXISTS rag_config_one_active ON rag_config (is_active) WHERE is_active = TRUE;

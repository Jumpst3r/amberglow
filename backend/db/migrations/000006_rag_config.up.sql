CREATE TABLE rag_config (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    version INTEGER NOT NULL,
    label TEXT NOT NULL DEFAULT '',
    is_active BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    -- RAG retrieval constants
    rerank_top_k INTEGER NOT NULL DEFAULT 8,
    max_chunks_per_doc INTEGER NOT NULL DEFAULT 3,
    rerank_candidates INTEGER NOT NULL DEFAULT 50,
    num_query_variants INTEGER NOT NULL DEFAULT 3,
    single_doc_top_k INTEGER NOT NULL DEFAULT 20,
    -- LLM prompts
    classify_query_prompt TEXT NOT NULL DEFAULT '',
    suitability_prompt TEXT NOT NULL DEFAULT '',
    rewrite_query_prompt TEXT NOT NULL DEFAULT '',
    contextualize_query_prompt TEXT NOT NULL DEFAULT '',
    answer_prompt TEXT NOT NULL DEFAULT '',
    single_doc_answer_prompt TEXT NOT NULL DEFAULT ''
);
-- Only one config can be active at a time
CREATE UNIQUE INDEX rag_config_one_active ON rag_config (is_active) WHERE is_active = TRUE;

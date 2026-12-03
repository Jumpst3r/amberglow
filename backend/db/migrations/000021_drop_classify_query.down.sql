ALTER TABLE rag_config
    ADD COLUMN IF NOT EXISTS classify_query_prompt TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS classify_query_model  TEXT NOT NULL DEFAULT 'light';

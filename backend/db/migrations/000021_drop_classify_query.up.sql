ALTER TABLE rag_config
    DROP COLUMN IF EXISTS classify_query_prompt,
    DROP COLUMN IF EXISTS classify_query_model;

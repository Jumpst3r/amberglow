ALTER TABLE rag_config
    DROP COLUMN IF EXISTS metadata_extraction_prompt,
    DROP COLUMN IF EXISTS metadata_extraction_model,
    DROP COLUMN IF EXISTS classify_query_model,
    DROP COLUMN IF EXISTS suitability_model,
    DROP COLUMN IF EXISTS rewrite_query_model,
    DROP COLUMN IF EXISTS contextualize_query_model,
    DROP COLUMN IF EXISTS answer_model,
    DROP COLUMN IF EXISTS single_doc_answer_model;

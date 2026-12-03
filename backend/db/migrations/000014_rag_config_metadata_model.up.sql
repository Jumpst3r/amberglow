ALTER TABLE rag_config
    ADD COLUMN IF NOT EXISTS metadata_extraction_prompt TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS metadata_extraction_model  TEXT NOT NULL DEFAULT 'heavy',
    ADD COLUMN IF NOT EXISTS classify_query_model       TEXT NOT NULL DEFAULT 'light',
    ADD COLUMN IF NOT EXISTS suitability_model          TEXT NOT NULL DEFAULT 'light',
    ADD COLUMN IF NOT EXISTS rewrite_query_model        TEXT NOT NULL DEFAULT 'light',
    ADD COLUMN IF NOT EXISTS contextualize_query_model  TEXT NOT NULL DEFAULT 'light',
    ADD COLUMN IF NOT EXISTS answer_model               TEXT NOT NULL DEFAULT 'heavy',
    ADD COLUMN IF NOT EXISTS single_doc_answer_model    TEXT NOT NULL DEFAULT 'heavy';

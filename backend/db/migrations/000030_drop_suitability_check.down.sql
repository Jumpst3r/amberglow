ALTER TABLE rag_config
    ADD COLUMN IF NOT EXISTS suitability_prompt TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS suitability_model  TEXT NOT NULL DEFAULT 'light';

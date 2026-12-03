ALTER TABLE rag_config
    DROP COLUMN IF EXISTS suitability_prompt,
    DROP COLUMN IF EXISTS suitability_model;

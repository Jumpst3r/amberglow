-- Per-user opt-out for the OpenAlex enrichment service (abstracts, citation
-- counts and topics shown in author discovery). Default FALSE keeps it enabled.
ALTER TABLE user_preferences
    ADD COLUMN IF NOT EXISTS disable_openalex BOOLEAN NOT NULL DEFAULT FALSE;

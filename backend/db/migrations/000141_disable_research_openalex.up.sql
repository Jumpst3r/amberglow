-- Per-user opt-out for answers searching OpenAlex while researching a
-- question (search terms written from the question, and the citations of
-- papers it follows). Separate from disable_openalex, which also covers
-- metadata lookups. Default FALSE keeps research as it was for every account.
ALTER TABLE user_preferences
    ADD COLUMN IF NOT EXISTS disable_research_openalex BOOLEAN NOT NULL DEFAULT FALSE;

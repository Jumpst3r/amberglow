ALTER TABLE user_preferences
    DROP COLUMN IF EXISTS disable_opencitations,
    DROP COLUMN IF EXISTS disable_dblp,
    DROP COLUMN IF EXISTS disable_crossref;

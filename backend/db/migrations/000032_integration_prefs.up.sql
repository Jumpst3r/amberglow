-- Per-user opt-outs for third-party metadata enrichment services. Default
-- FALSE preserves existing behavior (all integrations enabled).
ALTER TABLE user_preferences
    ADD COLUMN IF NOT EXISTS disable_opencitations BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS disable_dblp          BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS disable_crossref      BOOLEAN NOT NULL DEFAULT FALSE;

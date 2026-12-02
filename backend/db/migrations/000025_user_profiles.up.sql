ALTER TABLE user_preferences ADD COLUMN IF NOT EXISTS display_name          TEXT    NOT NULL DEFAULT '';
ALTER TABLE user_preferences ADD COLUMN IF NOT EXISTS institution            TEXT    NOT NULL DEFAULT '';
ALTER TABLE user_preferences ADD COLUMN IF NOT EXISTS academic_field_id      INTEGER DEFAULT NULL;
ALTER TABLE user_preferences ADD COLUMN IF NOT EXISTS field_subcategory_id   INTEGER DEFAULT NULL;
ALTER TABLE user_preferences ADD COLUMN IF NOT EXISTS followed_venue_ids     INTEGER[] NOT NULL DEFAULT '{}';
ALTER TABLE user_preferences ADD COLUMN IF NOT EXISTS onboarding_completed   BOOLEAN NOT NULL DEFAULT FALSE;

-- When the user last cleared their notification inbox. Entries at or before
-- this instant are no longer listed. Collection activity is shared with the
-- collection's other members, so clearing hides it for this reader rather
-- than deleting it.
ALTER TABLE user_preferences
    ADD COLUMN IF NOT EXISTS notifications_cleared_at TIMESTAMPTZ;

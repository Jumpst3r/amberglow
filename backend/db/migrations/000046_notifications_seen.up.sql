-- Tracks when the user last opened their notification inbox, so the unread
-- badge survives a reload and stays consistent across devices.
ALTER TABLE user_preferences
    ADD COLUMN IF NOT EXISTS notifications_seen_at TIMESTAMPTZ;

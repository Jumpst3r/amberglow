-- Appearance and reading preferences, held per account rather than per browser.
--
-- Theme, answer typography, highlight colour and library density were all
-- localStorage-only, so signing in on a second machine meant setting the
-- reading experience up again from scratch. The column is an opaque JSON blob:
-- the client owns the schema (it is the only thing that can render it), and the
-- server's job is to hand the same bytes back on the next device.
ALTER TABLE user_preferences
  ADD COLUMN IF NOT EXISTS ui_prefs JSONB NOT NULL DEFAULT '{}'::jsonb;

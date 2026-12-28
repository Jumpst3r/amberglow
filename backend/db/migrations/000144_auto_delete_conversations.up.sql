-- The reader's switch for deleting conversations nobody has added to for three
-- months (db.PurgeOldConversations). Default FALSE keeps every conversation,
-- as before, until an account asks for this.
ALTER TABLE user_preferences
    ADD COLUMN IF NOT EXISTS auto_delete_conversations BOOLEAN NOT NULL DEFAULT FALSE;

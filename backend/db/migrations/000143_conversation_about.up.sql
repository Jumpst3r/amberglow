-- What a follow-up was asked about, when the reader pointed at it: a passage
-- selected in an earlier answer, or a figure or table (conversation.About).
-- NULL for any other question.
ALTER TABLE conversations ADD COLUMN IF NOT EXISTS about JSONB;

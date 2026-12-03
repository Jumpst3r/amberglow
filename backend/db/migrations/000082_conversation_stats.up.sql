-- The "stats for nerds" behind an answer: the retrieval funnel, citation
-- verification counts, model usage and stage timings
-- (conversation.AnswerStats). NULL for answers saved before it existed.
ALTER TABLE conversations ADD COLUMN IF NOT EXISTS stats JSONB;

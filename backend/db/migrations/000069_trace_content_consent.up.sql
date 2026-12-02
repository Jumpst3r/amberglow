-- Per-account consent to export LLM content to the external tracing service.
--
-- Tracing has so far been governed only by deployment-wide switches: an env
-- var for prompt/completion capture and an admin toggle for tracing as a
-- whole. Neither is held by the people whose data is exported — a reader's
-- questions, the answers generated for them, and the text of papers they have
-- not published. This column is that consent, held by the account itself.
--
-- FALSE by default, and a missing row counts as FALSE: consent is affirmative
-- or it is absent, never inferred.
ALTER TABLE user_preferences
  ADD COLUMN IF NOT EXISTS trace_content_consent BOOLEAN NOT NULL DEFAULT FALSE;

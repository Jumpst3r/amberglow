-- The retraction banner and its "Got it" are gone: a retraction is now stated
-- in the paper's facts line, which there is nothing to dismiss from.
ALTER TABLE documents DROP COLUMN IF EXISTS retraction_acknowledged_at;

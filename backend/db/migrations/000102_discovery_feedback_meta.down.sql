ALTER TABLE discovery_feedback
    DROP COLUMN IF EXISTS venue,
    DROP COLUMN IF EXISTS authors;

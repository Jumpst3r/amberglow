-- The full error behind a failed job (a parser's stderr, an upstream API's
-- response). error_message holds what the job's owner is shown; this is for
-- the admin console and is never sent to them.
ALTER TABLE jobs ADD COLUMN IF NOT EXISTS error_detail TEXT NOT NULL DEFAULT '';

-- Jobs that already failed with a tool's or an upstream's raw output as their
-- message: keep that output for the admin console and give the owner the
-- sentence a failure says now.
UPDATE jobs
SET error_detail = error_message,
    error_message = CASE
        WHEN type = 'pdf' AND (error_message LIKE 'pdftotext:%' OR error_message LIKE 'pdfinfo:%' OR error_message LIKE 'qpdf:%' OR error_message LIKE 'mutool:%')
            THEN 'this PDF couldn''t be read; the file may be damaged or not a real PDF'
        ELSE 'Something went wrong on our side. Try again in a moment.'
    END
WHERE status IN ('failed', 'error')
  AND error_detail = ''
  AND (error_message LIKE '%stderr%'
    OR error_message LIKE '%exit status%'
    OR error_message LIKE '%Azure OpenAI%'
    OR error_message LIKE '%/tmp/%'
    OR error_message LIKE '%no blob_name%'
    OR error_message LIKE 'embed %'
    OR error_message LIKE 'upsert:%'
    OR error_message LIKE 'attach PDF to document:%');

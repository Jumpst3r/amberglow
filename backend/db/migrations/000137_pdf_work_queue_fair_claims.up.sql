-- PDF ingestion is shared fairly between accounts: a pipeline claims the
-- oldest queued PDF of the account with the fewest PDFs in progress, so one
-- account's thousands of uploads no longer hold up everyone queued behind
-- them. The queue carries the account so the claim need not read jobs.
--
-- The column's constant default makes adding it a catalogue change. The
-- backfill touches only rows still queued, a few at most.
ALTER TABLE pdf_work_queue ADD COLUMN IF NOT EXISTS user_id TEXT NOT NULL DEFAULT '';

UPDATE pdf_work_queue q
SET user_id = j.user_id
FROM jobs j
WHERE j.id = q.job_id AND q.user_id = '' AND j.user_id <> '';

-- The claim walks the accounts with queued PDFs and takes each one's oldest,
-- and counts each account's claimed rows.
CREATE INDEX IF NOT EXISTS idx_pdf_work_queue_queued_by_user
    ON pdf_work_queue (user_id, enqueued_at, job_id) WHERE claimed_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_pdf_work_queue_claimed_by_user
    ON pdf_work_queue (user_id) WHERE claimed_at IS NOT NULL;

ALTER TABLE jobs DROP COLUMN IF EXISTS dismissed_at;
DROP TABLE IF EXISTS admin_job_schedules;
DROP TABLE IF EXISTS admin_job_runs;

ALTER TABLE documents DROP COLUMN IF EXISTS retraction_acknowledged_at;
ALTER TABLE documents DROP COLUMN IF EXISTS retraction_checked_doi;
ALTER TABLE documents DROP COLUMN IF EXISTS retraction_checked_at;
ALTER TABLE documents DROP COLUMN IF EXISTS retraction_source;
ALTER TABLE documents DROP COLUMN IF EXISTS retraction_date;
ALTER TABLE documents DROP COLUMN IF EXISTS retraction_notice_doi;
ALTER TABLE documents DROP COLUMN IF EXISTS retraction_status;

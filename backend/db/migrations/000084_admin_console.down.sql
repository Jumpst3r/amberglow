ALTER TABLE enrichment_queue DROP COLUMN IF EXISTS enqueued_at;
ALTER TABLE refimport_queue DROP COLUMN IF EXISTS enqueued_at;
ALTER TABLE zotero_import_queue DROP COLUMN IF EXISTS enqueued_at;
ALTER TABLE pdf_work_queue DROP COLUMN IF EXISTS enqueued_at;
DROP TABLE IF EXISTS system_snapshots;
DROP TABLE IF EXISTS api_request_metrics;
ALTER TABLE conversations DROP COLUMN IF EXISTS feedback_at;
ALTER TABLE conversations DROP COLUMN IF EXISTS feedback_score;
DROP TABLE IF EXISTS user_notifications;
DROP TABLE IF EXISTS admin_audit;
DROP TABLE IF EXISTS invite_links;
DROP TABLE IF EXISTS user_activity_days;
ALTER TABLE users
    DROP COLUMN IF EXISTS overdue_alerted_at,
    DROP COLUMN IF EXISTS monthly_token_limit,
    DROP COLUMN IF EXISTS storage_limit_bytes,
    DROP COLUMN IF EXISTS signup_invite_label,
    DROP COLUMN IF EXISTS signup_source,
    DROP COLUMN IF EXISTS provider_created_at,
    DROP COLUMN IF EXISTS avatar_url,
    DROP COLUMN IF EXISTS email,
    DROP COLUMN IF EXISTS display_name,
    DROP COLUMN IF EXISTS deny_reason,
    DROP COLUMN IF EXISTS suspended_at,
    DROP COLUMN IF EXISTS rejected_at,
    DROP COLUMN IF EXISTS last_seen_at;
ALTER TABLE users ALTER COLUMN approved_at TYPE TIMESTAMP;
ALTER TABLE users ALTER COLUMN created_at TYPE TIMESTAMP;

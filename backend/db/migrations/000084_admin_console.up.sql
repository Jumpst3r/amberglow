-- Admin console: account lifecycle, activity, invites, limits, operational
-- metrics. One migration for the whole feature set.

-- ── Users ────────────────────────────────────────────────────────────────
-- Timestamps were TIMESTAMP (no zone), written with NOW() in the session's
-- zone. The implicit cast reads them back in that same zone, so this keeps
-- every instant and makes the JSON carry an unambiguous offset.
ALTER TABLE users ALTER COLUMN created_at TYPE TIMESTAMPTZ;
ALTER TABLE users ALTER COLUMN approved_at TYPE TIMESTAMPTZ;

ALTER TABLE users ADD COLUMN IF NOT EXISTS last_seen_at TIMESTAMPTZ;
ALTER TABLE users ADD COLUMN IF NOT EXISTS rejected_at TIMESTAMPTZ;
ALTER TABLE users ADD COLUMN IF NOT EXISTS suspended_at TIMESTAMPTZ;
-- Shown on the "not approved" screen when set.
ALTER TABLE users ADD COLUMN IF NOT EXISTS deny_reason TEXT NOT NULL DEFAULT '';
-- Identity-provider profile, refreshed at each sign-in, so the approval
-- queue shows more than a login.
ALTER TABLE users ADD COLUMN IF NOT EXISTS display_name TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN IF NOT EXISTS email TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN IF NOT EXISTS avatar_url TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN IF NOT EXISTS provider_created_at TIMESTAMPTZ;
-- How the account arrived: 'queue', 'invite', 'share', 'admin', or '' for
-- accounts that predate this column.
ALTER TABLE users ADD COLUMN IF NOT EXISTS signup_source TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN IF NOT EXISTS signup_invite_label TEXT NOT NULL DEFAULT '';
-- Per-account overrides; NULL means the deployment default.
ALTER TABLE users ADD COLUMN IF NOT EXISTS storage_limit_bytes BIGINT;
ALTER TABLE users ADD COLUMN IF NOT EXISTS monthly_token_limit BIGINT;
-- Set when the admin was alerted that this request is overdue, so the alert
-- goes out once.
ALTER TABLE users ADD COLUMN IF NOT EXISTS overdue_alerted_at TIMESTAMPTZ;

-- One row per account per day it was used. Backs DAU/WAU/MAU, the funnel's
-- "came back" step and the retention cohorts.
CREATE TABLE IF NOT EXISTS user_activity_days (
    user_id TEXT NOT NULL,
    day     DATE NOT NULL,
    PRIMARY KEY (user_id, day)
);
CREATE INDEX IF NOT EXISTS idx_user_activity_days_day ON user_activity_days (day);

-- Seed history from what already records a user doing something.
INSERT INTO user_activity_days (user_id, day)
SELECT DISTINCT user_email, created_at::date FROM conversations
WHERE user_email <> '' AND created_at IS NOT NULL
ON CONFLICT DO NOTHING;
INSERT INTO user_activity_days (user_id, day)
SELECT DISTINCT user_id, created_at::date FROM documents
WHERE COALESCE(user_id, '') <> '' AND created_at IS NOT NULL
ON CONFLICT DO NOTHING;

UPDATE users u
SET last_seen_at = s.seen
FROM (SELECT user_id, MAX(day)::timestamptz AS seen FROM user_activity_days GROUP BY user_id) s
WHERE s.user_id = u.user_id AND u.last_seen_at IS NULL;

-- ── Invite links ─────────────────────────────────────────────────────────
-- Several links instead of the single signup_invites row, each optionally
-- expiring or capped. The old row becomes the first link.
CREATE TABLE IF NOT EXISTS invite_links (
    id           BIGSERIAL PRIMARY KEY,
    token        TEXT NOT NULL UNIQUE,
    label        TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    expires_at   TIMESTAMPTZ,
    max_uses     INTEGER CHECK (max_uses IS NULL OR max_uses > 0),
    use_count    INTEGER NOT NULL DEFAULT 0,
    last_used_at TIMESTAMPTZ,
    revoked_at   TIMESTAMPTZ
);
INSERT INTO invite_links (token, label, created_at)
SELECT token, 'Default link', created_at FROM signup_invites WHERE id = 1
ON CONFLICT (token) DO NOTHING;

-- ── Admin action log ─────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS admin_audit (
    id         BIGSERIAL PRIMARY KEY,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    action     TEXT NOT NULL,
    target     TEXT NOT NULL DEFAULT '',
    detail     JSONB NOT NULL DEFAULT '{}'
);
CREATE INDEX IF NOT EXISTS idx_admin_audit_created ON admin_audit (created_at DESC);

-- ── Direct notifications ─────────────────────────────────────────────────
-- Notifications addressed to one account rather than derived from shared
-- collection activity: "you were approved", "someone is waiting".
CREATE TABLE IF NOT EXISTS user_notifications (
    id         BIGSERIAL PRIMARY KEY,
    user_id    TEXT NOT NULL,
    kind       TEXT NOT NULL,
    detail     JSONB NOT NULL DEFAULT '{}',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_user_notifications_user ON user_notifications (user_id, created_at DESC);

-- ── Answer feedback ──────────────────────────────────────────────────────
-- Ratings went only to LangSmith; keep them here so the console can show them.
ALTER TABLE conversations ADD COLUMN IF NOT EXISTS feedback_score TEXT NOT NULL DEFAULT '';
ALTER TABLE conversations ADD COLUMN IF NOT EXISTS feedback_at TIMESTAMPTZ;

-- ── API request metrics ──────────────────────────────────────────────────
-- Each replica flushes its in-memory tallies every few minutes as one row per
-- (hour, route, method); readers sum the rows. latency_hist counts requests
-- per bucket of reqstats.LatencyEdgesMs.
CREATE TABLE IF NOT EXISTS api_request_metrics (
    id           BIGSERIAL PRIMARY KEY,
    bucket       TIMESTAMPTZ NOT NULL,
    route        TEXT NOT NULL,
    method       TEXT NOT NULL,
    requests     INTEGER NOT NULL,
    errors_4xx   INTEGER NOT NULL,
    errors_5xx   INTEGER NOT NULL,
    rate_limited INTEGER NOT NULL DEFAULT 0,
    total_ms     BIGINT NOT NULL,
    latency_hist INTEGER[] NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_api_request_metrics_bucket ON api_request_metrics (bucket DESC);

-- ── Daily system snapshot ────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS system_snapshots (
    day             DATE PRIMARY KEY,
    taken_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    db_bytes        BIGINT NOT NULL DEFAULT 0,
    stored_pdf_bytes BIGINT NOT NULL DEFAULT 0,
    chunk_count     BIGINT NOT NULL DEFAULT 0,
    document_count  BIGINT NOT NULL DEFAULT 0,
    user_count      BIGINT NOT NULL DEFAULT 0
);

-- ── Queue ages ───────────────────────────────────────────────────────────
-- Queues without an enqueue time could report depth but not how long the
-- oldest item has waited. Rows already queued get the migration time.
ALTER TABLE pdf_work_queue ADD COLUMN IF NOT EXISTS enqueued_at TIMESTAMPTZ NOT NULL DEFAULT NOW();
ALTER TABLE zotero_import_queue ADD COLUMN IF NOT EXISTS enqueued_at TIMESTAMPTZ NOT NULL DEFAULT NOW();
ALTER TABLE refimport_queue ADD COLUMN IF NOT EXISTS enqueued_at TIMESTAMPTZ NOT NULL DEFAULT NOW();
ALTER TABLE enrichment_queue ADD COLUMN IF NOT EXISTS enqueued_at TIMESTAMPTZ NOT NULL DEFAULT NOW();

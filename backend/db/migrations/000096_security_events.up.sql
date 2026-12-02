-- ── Security events ──────────────────────────────────────────────────────
-- Long-lived record of sign-ins, sign-outs, credential changes, account
-- closures and sharing grants (backend/secevent). The application log carries
-- the same events, but Log Analytics keeps it for days; this table is what
-- answers "when did this account sign in, and from where?" months later.
--
-- Accounts are recorded only by their logsafe.User reference, never by key,
-- and addresses only by network prefix. Rows are kept after the account is
-- closed (the closure is itself an event) and pruned by age instead.
CREATE TABLE IF NOT EXISTS security_events (
    id          BIGSERIAL PRIMARY KEY,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    event       TEXT NOT NULL,
    outcome     TEXT NOT NULL,
    subject_ref TEXT NOT NULL DEFAULT '',
    actor_ref   TEXT NOT NULL DEFAULT '',
    provider    TEXT NOT NULL DEFAULT '',
    target      TEXT NOT NULL DEFAULT '',
    reason      TEXT NOT NULL DEFAULT '',
    ip_prefix   TEXT NOT NULL DEFAULT '',
    user_agent  TEXT NOT NULL DEFAULT '',
    request_id  TEXT NOT NULL DEFAULT '',
    detail      JSONB NOT NULL DEFAULT '{}'
);
CREATE INDEX IF NOT EXISTS idx_security_events_created ON security_events (created_at DESC);
CREATE INDEX IF NOT EXISTS idx_security_events_subject ON security_events (subject_ref, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_security_events_actor ON security_events (actor_ref, created_at DESC);

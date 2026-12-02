-- Emails waiting to be sent. A row is written in the same transaction as the
-- in-app notification it mirrors (db.NotifyUser), so an email is never lost
-- because the process died between the two, and never sent for a
-- notification that rolled back. A background loop on the API replicas
-- claims due rows and sends them through Azure Communication Services.
--
-- The recipient address is copied in at queue time: changing the account
-- address afterwards does not redirect a message already on its way.
CREATE TABLE IF NOT EXISTS email_outbox (
    id              BIGSERIAL   PRIMARY KEY,
    user_id         TEXT        NOT NULL REFERENCES users (user_id) ON DELETE CASCADE,
    to_address      TEXT        NOT NULL,
    kind            TEXT        NOT NULL,
    detail          JSONB       NOT NULL DEFAULT '{}'::jsonb,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    -- Claiming a row pushes this forward by the lease, so a sender that dies
    -- mid-send leaves the row to be picked up again once the lease runs out.
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    attempts        INTEGER     NOT NULL DEFAULT 0,
    last_error      TEXT        NOT NULL DEFAULT '',
    sent_at         TIMESTAMPTZ,
    -- Set when the provider refused the message outright or retries ran out.
    failed_at       TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_email_outbox_due
    ON email_outbox (next_attempt_at)
    WHERE sent_at IS NULL AND failed_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_email_outbox_user ON email_outbox (user_id);

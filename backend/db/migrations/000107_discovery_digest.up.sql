-- The weekly discovery digest: one email a week, for readers who opt in, with
-- the few papers worth their time across their collections.
--
-- discovery_digest needs the account's notification opt-in as well
-- (notify_email_opt_in): the digest is one kind of notification email, and
-- turning those off turns it off. digest_day is the local weekday it is sent
-- on (0 Sunday … 6 Saturday), in timezone (an IANA name; "" sends on UTC).
ALTER TABLE users ADD COLUMN IF NOT EXISTS discovery_digest TEXT NOT NULL DEFAULT 'off'
    CHECK (discovery_digest IN ('off', 'weekly'));
ALTER TABLE users ADD COLUMN IF NOT EXISTS digest_day SMALLINT NOT NULL DEFAULT 1
    CHECK (digest_day BETWEEN 0 AND 6);
ALTER TABLE users ADD COLUMN IF NOT EXISTS digest_sent_at TIMESTAMPTZ;
ALTER TABLE users ADD COLUMN IF NOT EXISTS timezone TEXT NOT NULL DEFAULT '';

-- Papers a digest has named, so none is sent twice within 90 days. The inbox's
-- top-pick announcements read this too: a paper the digest already named is
-- not announced again.
CREATE TABLE IF NOT EXISTS discovery_digest_items (
    user_id TEXT NOT NULL,
    doi     TEXT NOT NULL,
    sent_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, doi)
);

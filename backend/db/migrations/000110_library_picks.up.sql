-- Discovery's top picks, surfaced as rows at the top of the library.
--
-- library_picks is the reader's switch for the strip (on by default).
-- library_pick_impressions is how the strip rotates: a pick counts one
-- "shown day" for each calendar day it was actually on screen, and retires
-- from the library (not from the Discover feed) after a few of them, or once
-- it has been around long enough, so an ignored paper does not hold the top
-- of the library for good.
ALTER TABLE user_preferences ADD COLUMN IF NOT EXISTS library_picks BOOLEAN NOT NULL DEFAULT TRUE;

CREATE TABLE IF NOT EXISTS library_pick_impressions (
    user_id        TEXT NOT NULL,
    doi            TEXT NOT NULL,
    first_shown_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_shown_on  DATE NOT NULL DEFAULT CURRENT_DATE,
    shown_days     INTEGER NOT NULL DEFAULT 1,
    PRIMARY KEY (user_id, doi)
);

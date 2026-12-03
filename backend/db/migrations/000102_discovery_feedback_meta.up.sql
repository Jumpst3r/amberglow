-- What a discovery verdict was about, beyond its title.
--
-- Hiding or saving a paper used to only take it off the feed. Keeping the
-- paper's authors and venue with the verdict lets the ranking learn from it:
-- a collection whose reader keeps hiding one venue's papers, or keeps saving
-- one author's, ranks the next of them accordingly. Verdicts recorded before
-- this migration have neither and simply teach nothing.
ALTER TABLE discovery_feedback
    ADD COLUMN IF NOT EXISTS authors TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS venue   TEXT NOT NULL DEFAULT '';

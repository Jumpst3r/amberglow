-- Which collections the reader has collapsed in the library's tree.
--
-- Per user rather than per browser: the shape of someone's library is the same
-- wherever they open it, and a tree that arrives fully expanded on a second
-- device is a tree they have to fold up again every time.
--
-- Collapsed collections are recorded by path. A rename or a move therefore
-- forgets the state for that one collection, which is the cheap failure: the
-- tree opens a level it was hiding, and nothing is lost.
ALTER TABLE user_preferences
  ADD COLUMN IF NOT EXISTS collapsed_collections TEXT[] NOT NULL DEFAULT '{}';

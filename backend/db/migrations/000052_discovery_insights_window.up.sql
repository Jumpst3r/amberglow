-- A cached ranking is now reused on what the model has seen, not on the
-- candidate set being byte-identical.
--
-- The fingerprint was an exact hash of the candidate window, so any departure
-- from it — a paper hidden, imported, or filed into the library by a
-- collaborator — threw the whole ranking away and paid for a fresh pass to say
-- the same thing about the papers that remained. The payload now carries the
-- window the model was shown, and reuse is decided by how much of the current
-- window that covers, which a departure cannot lower.
--
-- Payloads written before this migration have no window and would read as
-- covering nothing, so they are dropped rather than kept as rows that can only
-- ever miss.
DELETE FROM discovery_insights;

ALTER TABLE discovery_insights DROP COLUMN IF EXISTS fingerprint;

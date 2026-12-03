-- A followed author is no longer tied to a collection: their new work reaches
-- the watching page and the feeds of whichever collections hold their papers.
-- Clear the collection old follows were made from, so none of them is still
-- filed somewhere the reader can no longer see or change.
UPDATE followed_authors SET collection = NULL WHERE collection IS NOT NULL;

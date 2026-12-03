-- A paper added while it was only a preprint stays recorded as the preprint
-- after it appears at a venue, and citing the arXiv version when a published
-- one exists is a common reviewer complaint. A background pass looks each
-- preprint up again in the DBLP index and records the published version it
-- finds here, for the owner to accept or dismiss.
--
-- published_version_rec is the DBLP key found ('' when none); _venue and
-- _year say where, for display. _checked_at paces the pass. A dismissed key
-- is remembered so the same suggestion is not made again; a different
-- version found later still is.
ALTER TABLE documents ADD COLUMN IF NOT EXISTS published_version_rec TEXT NOT NULL DEFAULT '';
ALTER TABLE documents ADD COLUMN IF NOT EXISTS published_version_venue TEXT NOT NULL DEFAULT '';
ALTER TABLE documents ADD COLUMN IF NOT EXISTS published_version_year TEXT NOT NULL DEFAULT '';
ALTER TABLE documents ADD COLUMN IF NOT EXISTS published_version_checked_at TIMESTAMPTZ;
ALTER TABLE documents ADD COLUMN IF NOT EXISTS published_version_dismissed TEXT NOT NULL DEFAULT '';

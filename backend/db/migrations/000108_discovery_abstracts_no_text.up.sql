-- Discovery no longer keeps the text of third-party abstracts.
--
-- Abstracts are the authors' or publishers' text, which OpenAlex passes on
-- without a licence to keep it. Discovery only needs the text for a moment:
-- to embed a paper once, and to show the ranking model the top of a feed.
-- So it is fetched each time it is needed and never stored. What is kept is
-- a fact about each paper: whether it has an abstract at all, and when that
-- was last asked, so a paper without one is not asked about every pass.
ALTER TABLE discovery_abstracts ADD COLUMN IF NOT EXISTS has_abstract BOOLEAN NOT NULL DEFAULT FALSE;
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM information_schema.columns
               WHERE table_name = 'discovery_abstracts' AND column_name = 'abstract') THEN
        UPDATE discovery_abstracts SET has_abstract = (abstract <> '');
        ALTER TABLE discovery_abstracts DROP COLUMN abstract;
    END IF;
END $$;

-- What a web page's citation needs that a paper's does not.
--
-- access_date: when the page was read ("2021-12-07"), which every citation
-- style prints for a page that can change under its URL. Zotero's accessDate.
-- pub_date: the publication date as precisely as it is known ("2015",
-- "2015-04", "2015-04-08"). pub_year stays the year everything else reads;
-- this only adds the month and day a dated web page or news story carries,
-- and is ignored once its year no longer matches pub_year.
ALTER TABLE documents ADD COLUMN IF NOT EXISTS access_date TEXT NOT NULL DEFAULT '';
ALTER TABLE documents ADD COLUMN IF NOT EXISTS pub_date TEXT NOT NULL DEFAULT '';

-- A web page that names its site was classed as a research paper by the
-- Zotero import (it looked like a paper with a venue), which sent it to DBLP
-- and the citation indexes. A web page is never one.
UPDATE documents SET is_research_paper = FALSE
WHERE item_type IN ('webpage', 'blogPost', 'forumPost') AND is_research_paper;

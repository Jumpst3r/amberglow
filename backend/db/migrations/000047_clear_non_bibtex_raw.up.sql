-- Clear documents.raw_bibtex rows that never held a bibtex entry.
--
-- The DBLP fetcher handed whatever a .bib request returned straight to the
-- parser, which answers an HTML page with an empty result and no error. A bot
-- challenge or a maintenance page served in place of a record was therefore
-- stored as the document's cached upstream record, and bibgen then mined it
-- for the cite key and for the fields the document row leaves empty.
--
-- Clearing the column loses nothing: an empty raw_bibtex is exactly the state
-- of a document that never matched an upstream record, and the citation route
-- re-fetches it — now with the response validated — on the next request.
--
-- btrim so an entry that merely arrived with leading whitespace is kept.
-- updated_at is deliberately left alone: this is a repair, not an edit, and it
-- should not reorder anybody's library.
UPDATE documents
   SET raw_bibtex = ''
 WHERE raw_bibtex <> ''
   AND btrim(raw_bibtex) NOT LIKE '@%';

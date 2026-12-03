-- Where each of a document's citation facts came from, keyed as the Details
-- tab names them (a column such as "publisher", or a work field such as
-- "ISBN"): 'pdf' (read off its pages by the model), 'crossref' (the record
-- for an identifier it carries), 'user' (entered or confirmed by its owner).
-- A fact with no entry came from an import or predates this column. A later
-- source may replace a 'pdf' value; nothing replaces a 'user' one.
ALTER TABLE documents ADD COLUMN IF NOT EXISTS field_sources JSONB NOT NULL DEFAULT '{}'::jsonb;

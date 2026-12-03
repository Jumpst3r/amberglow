-- What kind of work a paper is, as the source library typed it (Zotero's
-- itemType: "webpage", "computerProgram", "journalArticle", …). Empty for
-- rows from sources that do not say. The library uses it to show a web page
-- or a piece of software as what it is rather than as a paper missing its PDF.
ALTER TABLE documents ADD COLUMN IF NOT EXISTS item_type TEXT NOT NULL DEFAULT '';

-- Where the stored PDF came from when it is not a file someone supplied:
-- 'web_snapshot' for one made from a web page Zotero saved. Empty otherwise.
ALTER TABLE documents ADD COLUMN IF NOT EXISTS pdf_origin TEXT NOT NULL DEFAULT '';

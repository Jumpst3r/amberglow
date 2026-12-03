-- A paper can be retracted, withdrawn or put under an expression of concern
-- years after it was added, and nothing about the stored PDF changes when it
-- happens. A weekly background pass asks Crossref (which carries the Retraction
-- Watch database as well as publishers' own notices) for each paper's DOI and
-- records the most serious editorial notice it finds here.
--
-- retraction_status is '' (none found), 'retraction', 'withdrawal', 'removal'
-- or 'expression_of_concern'. _notice_doi names the notice, _date is when it
-- was issued (as Crossref reports it, YYYY[-MM[-DD]]), _source is where the
-- notice came from ('retraction-watch' or 'publisher'). _checked_at paces the
-- pass, and _checked_doi records which DOI it asked about: a paper whose DOI
-- has since been corrected is checked again, and the old notice, which was
-- about another work, is not shown meanwhile. _acknowledged_at is set when the owner has seen the notice: the banner
-- folds away, but the marker and the warning when citing stay, since the paper
-- is still retracted.
ALTER TABLE documents ADD COLUMN IF NOT EXISTS retraction_status TEXT NOT NULL DEFAULT '';
ALTER TABLE documents ADD COLUMN IF NOT EXISTS retraction_notice_doi TEXT NOT NULL DEFAULT '';
ALTER TABLE documents ADD COLUMN IF NOT EXISTS retraction_date TEXT NOT NULL DEFAULT '';
ALTER TABLE documents ADD COLUMN IF NOT EXISTS retraction_source TEXT NOT NULL DEFAULT '';
ALTER TABLE documents ADD COLUMN IF NOT EXISTS retraction_checked_at TIMESTAMPTZ;
ALTER TABLE documents ADD COLUMN IF NOT EXISTS retraction_checked_doi TEXT NOT NULL DEFAULT '';
ALTER TABLE documents ADD COLUMN IF NOT EXISTS retraction_acknowledged_at TIMESTAMPTZ;

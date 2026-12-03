-- The licence of a paper's open-access copy, where one could be found
-- (oafetch.WorkLicense): a canonical id such as 'cc-by' or
-- 'arxiv-nonexclusive', the licence URL as the source gave it, and where it
-- was read ('arxiv', 'biorxiv', 'medrxiv', 'unpaywall').
--
-- license_checked_at is NULL until the worker's licence sweep has looked the
-- paper up; changing the DOI or the source URL clears it (the trigger below),
-- so the paper is looked up again under its new identity. A public
-- conversation link may only draw on papers with a permissive licence.
ALTER TABLE documents ADD COLUMN IF NOT EXISTS license TEXT NOT NULL DEFAULT '';
ALTER TABLE documents ADD COLUMN IF NOT EXISTS license_url TEXT NOT NULL DEFAULT '';
ALTER TABLE documents ADD COLUMN IF NOT EXISTS license_source TEXT NOT NULL DEFAULT '';
ALTER TABLE documents ADD COLUMN IF NOT EXISTS license_checked_at TIMESTAMPTZ;

CREATE INDEX IF NOT EXISTS idx_documents_license_unchecked
    ON documents (created_at)
    WHERE license_checked_at IS NULL AND deleted_at IS NULL;

CREATE OR REPLACE FUNCTION documents_license_recheck() RETURNS trigger AS $$
BEGIN
    IF NEW.doi IS DISTINCT FROM OLD.doi OR NEW.source_url IS DISTINCT FROM OLD.source_url THEN
        NEW.license := '';
        NEW.license_url := '';
        NEW.license_source := '';
        NEW.license_checked_at := NULL;
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS documents_license_recheck ON documents;
CREATE TRIGGER documents_license_recheck
    BEFORE UPDATE OF doi, source_url ON documents
    FOR EACH ROW EXECUTE FUNCTION documents_license_recheck();

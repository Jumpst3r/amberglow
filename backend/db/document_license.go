package db

import (
	"github.com/google/uuid"
	"github.com/lib/pq"
)

// LicenseTarget names a document whose licence the worker's sweep has not
// looked up yet, with what it can be looked up by.
type LicenseTarget struct {
	DocID     string
	DOI       string
	SourceURL string
}

// DocumentsNeedingLicense lists live documents not yet checked for a licence
// that have something to check it by (a DOI or the URL they were imported
// from). Papers cited by a live public conversation link come first: until
// their licence is on record the link does not open. Then newest first, so a
// paper just added is covered before the backlog. minAge leaves a
// just-ingested paper to its enrichment, which may still be finding its DOI.
func DocumentsNeedingLicense(limit int, minAgeSeconds int) ([]LicenseTarget, error) {
	rows, err := DB.Query(`
		WITH shared AS (
			SELECT DISTINCT s->>'doc_id' AS doc_id
			FROM conversation_share_links l
			JOIN conversations c ON c.id = l.conversation_id
			CROSS JOIN LATERAL jsonb_array_elements(
				CASE WHEN jsonb_typeof(c.sources) = 'array' THEN c.sources ELSE '[]'::jsonb END) s
			WHERE NOT l.revoked AND (l.expires_at IS NULL OR l.expires_at > NOW())
		)
		SELECT d.id, COALESCE(d.doi, ''), COALESCE(d.source_url, '')
		FROM documents d
		WHERE d.license_checked_at IS NULL AND d.deleted_at IS NULL
		  AND (COALESCE(d.doi, '') <> '' OR COALESCE(d.source_url, '') <> '')
		  AND d.created_at < NOW() - make_interval(secs => $2)
		ORDER BY (d.id::text IN (SELECT doc_id FROM shared)) DESC, d.created_at DESC
		LIMIT $1
	`, limit, minAgeSeconds)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LicenseTarget
	for rows.Next() {
		var t LicenseTarget
		if err := rows.Scan(&t.DocID, &t.DOI, &t.SourceURL); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// SetDocumentLicense records the licence found for a document's open-access
// copy (license "" when there is none to be found) and marks it checked.
func SetDocumentLicense(docID, license, licenseURL, source string) error {
	_, err := DB.Exec(`
		UPDATE documents
		SET license = $2, license_url = $3, license_source = $4, license_checked_at = NOW()
		WHERE id = $1 AND deleted_at IS NULL
	`, docID, license, licenseURL, source)
	return err
}

// DocumentLicense is one document's recorded licence, with its title for a
// message that has to name it.
type DocumentLicense struct {
	DocID   string `json:"doc_id"`
	Title   string `json:"title"`
	License string `json:"license"`
	Checked bool   `json:"checked"`
	// Lookupable is true when the paper has something its licence can be
	// looked up by (a DOI or the address it was imported from). The sweep
	// (DocumentsNeedingLicense) never checks one without: its licence stays
	// unchecked until one is added.
	Lookupable bool `json:"lookupable"`
	// Missing is true for an id with no live document row.
	Missing bool `json:"-"`
}

// DocumentLicenses returns the recorded licence of each of ids, in the order
// given. An id with no live row (purged, or in the trash, where nothing of it
// is served) comes back with Missing set.
func DocumentLicenses(ids []string) ([]DocumentLicense, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	// Only well-formed ids reach the query: the cast would fail on anything
	// else, and an id that is not a UUID names no document anyway.
	valid := make([]string, 0, len(ids))
	for _, id := range ids {
		if _, err := uuid.Parse(id); err == nil {
			valid = append(valid, id)
		}
	}
	found := map[string]DocumentLicense{}
	rows, err := DB.Query(`
		SELECT id::text, COALESCE(NULLIF(description, ''), file_name), license, license_checked_at IS NOT NULL,
		       (COALESCE(doi, '') <> '' OR COALESCE(source_url, '') <> '')
		FROM documents WHERE id = ANY($1::uuid[]) AND deleted_at IS NULL
	`, pq.Array(valid))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var d DocumentLicense
		if err := rows.Scan(&d.DocID, &d.Title, &d.License, &d.Checked, &d.Lookupable); err != nil {
			return nil, err
		}
		found[d.DocID] = d
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]DocumentLicense, 0, len(ids))
	for _, id := range ids {
		d, ok := found[id]
		if !ok {
			d = DocumentLicense{DocID: id, Missing: true}
		}
		out = append(out, d)
	}
	return out, nil
}

// SetDocumentLicenseByAdmin records a licence an operator established by hand,
// for a paper the lookups cannot settle (no DOI, or a licence the sources do
// not report). It is marked checked, so the sweep leaves it alone until the
// paper's DOI or source URL changes. Reports false when no live document has
// that id.
func SetDocumentLicenseByAdmin(docID, license, licenseURL string) (bool, error) {
	if _, err := uuid.Parse(docID); err != nil {
		return false, nil
	}
	res, err := DB.Exec(`
		UPDATE documents
		SET license = $2, license_url = $3, license_source = 'admin', license_checked_at = NOW()
		WHERE id = $1 AND deleted_at IS NULL
	`, docID, license, licenseURL)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

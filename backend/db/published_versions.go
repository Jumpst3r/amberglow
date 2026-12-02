package db

import (
	"time"
)

// PreprintCandidate is a document the published-version pass looks up again.
type PreprintCandidate struct {
	ID           string
	UserID       string
	Title        string
	Authors      string
	DblpRec      string
	DismissedRec string
}

// PublishedVersion is the published record found for a preprint.
type PublishedVersion struct {
	DblpRec string `json:"dblp_rec"`
	Venue   string `json:"venue"`
	Year    string `json:"year"`
}

// preprintCondition selects rows recorded as a preprint: matched to a DBLP
// CoRR record, filed under an arXiv-style venue, or carrying an arXiv DOI.
const preprintCondition = `(
	dblp_rec LIKE 'journals/corr/%'
	OR LOWER(TRIM(venue)) IN ('corr', 'arxiv', 'arxiv.org', 'arxiv preprint', 'biorxiv', 'medrxiv')
	OR LOWER(doi) LIKE '10.48550/arxiv.%'
)`

// ClaimPreprintsForVersionCheck stamps and returns up to limit preprints that
// have not been looked at within the interval, oldest first. Stamping as it
// claims (with SKIP LOCKED) lets every replica run the pass without two of
// them checking the same paper.
func ClaimPreprintsForVersionCheck(limit int, interval time.Duration) ([]PreprintCandidate, error) {
	rows, err := DB.Query(`
		UPDATE documents SET published_version_checked_at = NOW()
		WHERE id IN (
			SELECT id FROM documents
			WHERE deleted_at IS NULL AND is_research_paper = TRUE
			  AND `+preprintCondition+`
			  AND (published_version_checked_at IS NULL OR published_version_checked_at < NOW() - $2::interval)
			ORDER BY published_version_checked_at NULLS FIRST
			LIMIT $1
			FOR UPDATE SKIP LOCKED
		)
		RETURNING id::text, user_id, description, authors, COALESCE(dblp_rec, ''), published_version_dismissed`,
		limit, interval.String())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PreprintCandidate
	for rows.Next() {
		var c PreprintCandidate
		if err := rows.Scan(&c.ID, &c.UserID, &c.Title, &c.Authors, &c.DblpRec, &c.DismissedRec); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// SetPublishedVersion records the published version found for a preprint, or
// clears it when v is nil.
func SetPublishedVersion(docID string, v *PublishedVersion) error {
	if v == nil {
		v = &PublishedVersion{}
	}
	_, err := DB.Exec(`
		UPDATE documents
		SET published_version_rec = $2, published_version_venue = $3, published_version_year = $4
		WHERE id = $1 AND deleted_at IS NULL`, docID, v.DblpRec, v.Venue, v.Year)
	return err
}

// GetPublishedVersion returns the published version recorded for a document,
// or nil when there is none.
func GetPublishedVersion(docID string) (*PublishedVersion, error) {
	var v PublishedVersion
	err := DB.QueryRow(`
		SELECT published_version_rec, published_version_venue, published_version_year
		FROM documents WHERE id = $1 AND deleted_at IS NULL`, docID).Scan(&v.DblpRec, &v.Venue, &v.Year)
	if err != nil {
		return nil, err
	}
	if v.DblpRec == "" {
		return nil, nil
	}
	return &v, nil
}

// DismissPublishedVersion clears the suggestion and remembers its key, so the
// pass does not make the same one again.
func DismissPublishedVersion(docID string) error {
	_, err := DB.Exec(`
		UPDATE documents
		SET published_version_dismissed = published_version_rec,
		    published_version_rec = '', published_version_venue = '', published_version_year = ''
		WHERE id = $1 AND deleted_at IS NULL AND published_version_rec <> ''`, docID)
	return err
}

// ClearCitationCachesForNewDOI drops what was cached against a document's old
// DOI when it moves to another one: the Crossref record and the citation
// refresh stamp, so the next pass fetches for the new DOI instead of serving
// the preprint's data under the published version's name.
func ClearCitationCachesForNewDOI(docID string) error {
	_, err := DB.Exec(`
		UPDATE documents SET raw_csl = '', citations_refreshed_at = NULL
		WHERE id = $1 AND deleted_at IS NULL`, docID)
	return err
}

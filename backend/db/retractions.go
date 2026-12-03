package db

import (
	"database/sql"
	"errors"
	"time"
)

// NotifyPaperRetracted tells a user that a paper in their library has been
// retracted, withdrawn or put under an expression of concern.
const NotifyPaperRetracted = "paper_retracted"

// RetractionCandidate is a document the retraction pass looks up again.
type RetractionCandidate struct {
	ID     string
	UserID string
	Title  string
	DOI    string
	// Status is what the previous pass recorded, so a change can be told
	// apart from the same notice found again.
	Status string
}

// retractionCurrent is true when the notice on record was found for the DOI
// the paper carries now. After a DOI correction it is about another work until
// the pass has looked again, so it is not shown.
const retractionCurrent = `(retraction_status <> '' AND retraction_checked_doi = LOWER(TRIM(COALESCE(doi, ''))))`

// Retraction is the editorial notice recorded on a paper.
type Retraction struct {
	Status    string     `json:"status"`
	NoticeDOI string     `json:"notice_doi,omitempty"`
	Date      string     `json:"date,omitempty"`
	Source    string     `json:"source,omitempty"`
	CheckedAt *time.Time `json:"-"`
}

// retractionCondition selects rows the pass can ask Crossref about: any with
// a DOI, except arXiv's, which are DataCite's and never carry Crossref notices.
const retractionCondition = `(
	TRIM(COALESCE(doi, '')) <> ''
	AND LOWER(doi) NOT LIKE '10.48550/arxiv.%'
)`

// ClaimDocumentsForRetractionCheck stamps and returns up to limit documents
// not looked at within the interval, never-checked first. Stamping as it
// claims (with SKIP LOCKED) lets every replica run the pass without two of
// them checking the same paper.
func ClaimDocumentsForRetractionCheck(limit int, interval time.Duration) ([]RetractionCandidate, error) {
	rows, err := DB.Query(`
		UPDATE documents SET retraction_checked_at = NOW(), retraction_checked_doi = LOWER(TRIM(doi))
		WHERE id IN (
			SELECT id FROM documents
			WHERE deleted_at IS NULL
			  AND `+retractionCondition+`
			  AND (retraction_checked_at IS NULL OR retraction_checked_at < NOW() - $2::interval
			       OR retraction_checked_doi <> LOWER(TRIM(doi)))
			ORDER BY (retraction_checked_doi <> LOWER(TRIM(doi))) DESC, retraction_checked_at NULLS FIRST
			LIMIT $1
			FOR UPDATE SKIP LOCKED
		)
		RETURNING id::text, user_id, description, doi, retraction_status`,
		limit, interval.String())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RetractionCandidate
	for rows.Next() {
		var c RetractionCandidate
		if err := rows.Scan(&c.ID, &c.UserID, &c.Title, &c.DOI, &c.Status); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// SetRetraction records the notice found for a document, or clears it when r
// is nil.
func SetRetraction(docID string, r *Retraction) error {
	if r == nil {
		r = &Retraction{}
	}
	_, err := DB.Exec(`
		UPDATE documents
		SET retraction_status = $2, retraction_notice_doi = $3, retraction_date = $4, retraction_source = $5
		WHERE id = $1 AND deleted_at IS NULL`, docID, r.Status, r.NoticeDOI, r.Date, r.Source)
	return err
}

// GetRetraction returns the notice recorded on a document, or nil when there
// is none.
func GetRetraction(docID string) (*Retraction, error) {
	var r Retraction
	var checked sql.NullTime
	err := DB.QueryRow(`
		SELECT retraction_status, retraction_notice_doi, retraction_date, retraction_source,
		       retraction_checked_at
		FROM documents WHERE id = $1 AND deleted_at IS NULL AND `+retractionCurrent, docID).
		Scan(&r.Status, &r.NoticeDOI, &r.Date, &r.Source, &checked)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if r.Status == "" {
		return nil, nil
	}
	if checked.Valid {
		t := checked.Time
		r.CheckedAt = &t
	}
	return &r, nil
}

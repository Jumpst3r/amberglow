package db

// Lookup helpers used by the refimport package's duplicate detector.
// Kept separate from documents.go so the dedup queries are easy to find
// and so adding new signals doesn't churn the main document accessor.

// DocSlim is a thin projection of documents — just enough for the dedup
// UI to render an "existing" card. Returned by the lookups in this file.
type DocSlim struct {
	ID          string
	FileName    string
	Description string
	Authors     string
	PubYear     string
	Venue       string
	DOI         string
	ContentHash string
}

func scanSlim(rows interface {
	Scan(...any) error
}) (DocSlim, error) {
	var d DocSlim
	err := rows.Scan(&d.ID, &d.FileName, &d.Description, &d.Authors, &d.PubYear, &d.Venue, &d.DOI, &d.ContentHash)
	return d, err
}

const slimCols = `id, file_name, description, authors, pub_year, venue, doi, COALESCE(content_hash, '')`

// FindDocumentsByDOIAndUser returns every doc the user owns with a matching
// DOI (case-insensitive). DOIs are normalised to lower-case for storage in
// most paths but legacy rows may carry mixed case, so we compare lower.
func FindDocumentsByDOIAndUser(doi, userID string) ([]DocSlim, error) {
	if doi == "" {
		return nil, nil
	}
	rows, err := DB.Query(`SELECT `+slimCols+` FROM documents
		WHERE LOWER(doi) = LOWER($1) AND user_id = $2 AND deleted_at IS NULL`, doi, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DocSlim
	for rows.Next() {
		d, err := scanSlim(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// ListDocumentsForTitleMatch returns the title + author projection for every
// doc the user owns. Title-fuzzy matching runs in Go because Postgres'
// pg_trgm extension is not assumed to be installed; libraries are bounded
// (typical user library is hundreds, not millions of rows) so the
// in-process scan is acceptable. If this becomes a hot path, swap in a
// pg_trgm GIN index and a similarity() filter.
func ListDocumentsForTitleMatch(userID string) ([]DocSlim, error) {
	rows, err := DB.Query(`SELECT `+slimCols+` FROM documents WHERE user_id = $1 AND deleted_at IS NULL`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DocSlim
	for rows.Next() {
		d, err := scanSlim(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

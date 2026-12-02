package db

import (
	"encoding/json"
	"time"
)

// ── Run and change log ────────────────────────────────────────

// CitationFieldChange is one field of one citation, before and after a
// backfill touched it. Values are display strings ("LeCun, Yann; Bengio,
// Yoshua", "2015-05"); an empty string means the field was absent.
type CitationFieldChange struct {
	Field  string `json:"field"`
	Before string `json:"before"`
	After  string `json:"after"`
}

// CitationChange is every field one backfill stage changed on one document.
type CitationChange struct {
	ID         int64                 `json:"id"`
	RunID      string                `json:"run_id"`
	Stage      string                `json:"stage"`
	DocumentID string                `json:"document_id"`
	UserID     string                `json:"user_id"`
	Title      string                `json:"title"`
	Fields     []CitationFieldChange `json:"fields"`
	// Note says how the change came about, e.g. which record a paper was
	// matched to and on what evidence. Empty for the citation backfill.
	Note      string    `json:"note,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// CitationBackfillRun is one run of the backfill, with how many citations it
// changed.
type CitationBackfillRun struct {
	ID         string          `json:"id"`
	StartedAt  time.Time       `json:"started_at"`
	FinishedAt *time.Time      `json:"finished_at,omitempty"`
	StartedBy  string          `json:"started_by"`
	Counters   json.RawMessage `json:"counters"`
	Changes    int             `json:"changes"`
}

// BackfillKindMetadata is the run kind the metadata backfill logs under. Rows
// of the retired "citations" kind stay in the tables but are no longer listed.
const BackfillKindMetadata = "metadata"

// CreateCitationBackfillRun records the start of a run of the given kind and
// returns its id.
func CreateCitationBackfillRun(kind, startedBy string) (string, error) {
	var id string
	err := DB.QueryRow(`INSERT INTO citation_backfill_runs (kind, started_by) VALUES ($1, $2) RETURNING id`, kind, startedBy).Scan(&id)
	return id, err
}

// FinishCitationBackfillRun records a run's end and its final counters.
func FinishCitationBackfillRun(runID string, counters any) error {
	b, err := json.Marshal(counters)
	if err != nil {
		return err
	}
	_, err = DB.Exec(`UPDATE citation_backfill_runs SET finished_at = now(), counters = $1 WHERE id = $2`, b, runID)
	return err
}

// RecordCitationChangeNote logs how a backfill changed one citation, with a
// note on how the change came about. A change with a note is recorded even when no citation
// field moved, so a match that only confirmed what the paper already said
// still shows up in the log.
func RecordCitationChangeNote(runID, stage, documentID, userID, title, note string, fields []CitationFieldChange) error {
	if fields == nil {
		fields = []CitationFieldChange{}
	}
	b, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	_, err = DB.Exec(`INSERT INTO citation_backfill_changes (run_id, stage, document_id, user_id, title, fields, note)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`, runID, stage, documentID, userID, title, b, note)
	return err
}

// ListCitationBackfillRuns returns the most recent runs of a kind, newest
// first.
func ListCitationBackfillRuns(kind string, limit int) ([]CitationBackfillRun, error) {
	rows, err := DB.Query(`
		SELECT r.id, r.started_at, r.finished_at, r.started_by, r.counters,
			(SELECT COUNT(*) FROM citation_backfill_changes c WHERE c.run_id = r.id)
		FROM citation_backfill_runs r
		WHERE r.kind = $2
		ORDER BY r.started_at DESC
		LIMIT $1`, limit, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CitationBackfillRun
	for rows.Next() {
		var r CitationBackfillRun
		var counters []byte
		if err := rows.Scan(&r.ID, &r.StartedAt, &r.FinishedAt, &r.StartedBy, &counters, &r.Changes); err != nil {
			return nil, err
		}
		r.Counters = counters
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListCitationChanges returns one page of a run's changes, oldest first, and
// how many there are in all. An empty stage means both stages.
func ListCitationChanges(runID, stage string, offset, limit int) ([]CitationChange, int, error) {
	var total int
	if err := DB.QueryRow(`SELECT COUNT(*) FROM citation_backfill_changes
		WHERE run_id = $1 AND ($2 = '' OR stage = $2)`, runID, stage).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := DB.Query(`
		SELECT id, run_id, stage, document_id, user_id, title, fields, note, created_at
		FROM citation_backfill_changes
		WHERE run_id = $1 AND ($2 = '' OR stage = $2)
		ORDER BY id
		OFFSET $3 LIMIT $4`, runID, stage, offset, limit)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []CitationChange
	for rows.Next() {
		var c CitationChange
		var fields []byte
		if err := rows.Scan(&c.ID, &c.RunID, &c.Stage, &c.DocumentID, &c.UserID, &c.Title, &fields, &c.Note, &c.CreatedAt); err != nil {
			return nil, 0, err
		}
		if err := json.Unmarshal(fields, &c.Fields); err != nil {
			return nil, 0, err
		}
		out = append(out, c)
	}
	return out, total, rows.Err()
}

// TitleMatchToRevert is a paper the title search gave a DOI although it is
// matched to a DBLP record (or carries a typed BibTeX entry): the latest such
// change, and the paper's current DOI and title to compare it with.
type TitleMatchToRevert struct {
	Change CitationChange
	DOI    string
	Title  string
}

// titleMatchesToRevertSQL selects, per document, the latest title-stage change
// on a paper whose metadata comes from an authoritative record. Whether the
// change still stands (the DOI is still the adopted one) is decided by the
// caller, from the change's fields.
const titleMatchesToRevertSQL = `
	SELECT DISTINCT ON (c.document_id)
		c.id, c.run_id, c.stage, c.document_id, c.user_id, c.title, c.fields, c.note, c.created_at,
		COALESCE(d.doi, ''), COALESCE(d.description, '')
	FROM citation_backfill_changes c
	JOIN documents d ON d.id = c.document_id
	WHERE c.stage = 'title'
	  AND d.deleted_at IS NULL
	  AND COALESCE(d.doi, '') <> ''
	  AND (COALESCE(d.dblp_rec, '') <> ''
	       OR (COALESCE(d.raw_bibtex, '') <> '' AND d.raw_bibtex !~* '^\s*@misc\s*\{'))
	ORDER BY c.document_id, c.id DESC`

// ListTitleMatchesToRevert returns the title matches made on papers that should
// never have been searched, newest change per paper.
func ListTitleMatchesToRevert() ([]TitleMatchToRevert, error) {
	rows, err := DB.Query(titleMatchesToRevertSQL)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TitleMatchToRevert
	for rows.Next() {
		var r TitleMatchToRevert
		var fields []byte
		c := &r.Change
		if err := rows.Scan(&c.ID, &c.RunID, &c.Stage, &c.DocumentID, &c.UserID, &c.Title, &fields, &c.Note, &c.CreatedAt,
			&r.DOI, &r.Title); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(fields, &c.Fields); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ClearCitationIndexData drops everything fetched against a document's DOI
// from the citation indexes: the Crossref record, the reference list, the
// cited-by count and the citing papers. Used when that DOI turns out to have
// been someone else's — the preprint's rather than the paper's.
func ClearCitationIndexData(docID string) error {
	tx, err := DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	if _, err := tx.Exec(`UPDATE documents
		SET raw_csl = '', citations_refreshed_at = NULL,
		    citation_count = NULL, citation_count_fetched_at = NULL, updated_at = NOW()
		WHERE id = $1 AND deleted_at IS NULL`, docID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM document_citations WHERE document_id = $1`, docID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM citing_papers WHERE document_id = $1`, docID); err != nil {
		return err
	}
	return tx.Commit()
}

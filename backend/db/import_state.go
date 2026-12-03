package db

import "time"

// Import states of a document row; see migration 000122.
const (
	// ImportStateWriting marks a row an importer is still filling in. The
	// library list leaves it out, so the reader never sees a paper with its
	// title but not yet its year, venue, collections or tags.
	ImportStateWriting = "writing"
	// ImportStatePDFPending marks a whole row whose PDF is queued for
	// ingestion: the library shows the PDF as on its way rather than missing.
	ImportStatePDFPending = "pdf_pending"
)

// SetDocumentImportState records where an imported row is in its import.
// Bumps updated_at, so the library's change fingerprint moves and a row
// revealed by this reaches the list.
func SetDocumentImportState(id, state string) error {
	_, err := DB.Exec(`UPDATE documents SET import_state = $2, updated_at = NOW() WHERE id = $1 AND deleted_at IS NULL`, id, state)
	return err
}

// ClearDocumentPDFPending settles a row whose PDF ingest has ended without
// attaching (a failed or cancelled job). A row in any other state is left
// alone.
func ClearDocumentPDFPending(id string) error {
	_, err := DB.Exec(`
		UPDATE documents SET import_state = '', updated_at = NOW()
		WHERE id = $1 AND import_state = $2 AND deleted_at IS NULL`, id, ImportStatePDFPending)
	return err
}

// SweepStaleImportStates settles rows an importer or worker left behind:
// rows still being written after writingAfter (the importer died midway;
// what was written is kept and shown), and rows still waiting on a PDF after
// pendingAfter with no running PDF job for them (the job failed or was
// cancelled without clearing the mark). Returns how many rows it settled.
func SweepStaleImportStates(writingAfter, pendingAfter time.Duration) (int64, error) {
	res, err := DB.Exec(`
		UPDATE documents d SET import_state = '', updated_at = NOW()
		WHERE d.deleted_at IS NULL AND (
		      (d.import_state = $1 AND d.created_at < NOW() - make_interval(secs => $3))
		   OR (d.import_state = $2 AND d.updated_at < NOW() - make_interval(secs => $4)
		       AND NOT EXISTS (
		           SELECT 1 FROM jobs j
		           WHERE j.type = 'pdf' AND j.status = 'running' AND j.extra->>'doc_id' = d.id::text)))`,
		ImportStateWriting, ImportStatePDFPending, writingAfter.Seconds(), pendingAfter.Seconds())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

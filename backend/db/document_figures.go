package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/lib/pq"
)

// DocumentFigure is a figure or table found in a document's PDF.
type DocumentFigure struct {
	DocumentID  string
	Key         string // names it inside its document, "figure-2"
	Kind        string // "figure" or "table"
	Label       string // as printed, "Figure 2"
	Caption     string
	Page        int      // 1-based
	Body        string   // a table's text, columns aligned; "" for a figure
	Mentions    []string // the document's own sentences naming it
	Width       int
	Height      int
	ContentType string
}

// MaxFigureAttempts is how often a document's figures are tried before the
// document counts as failed.
const MaxFigureAttempts = 3

// FigureJob is a claimed row of document_figure_jobs.
type FigureJob struct {
	DocumentID string
	PDFBlob    string
	Version    int
}

// ErrDocumentGone is returned when the document was deleted meanwhile.
var ErrDocumentGone = errors.New("the document no longer exists")

// EnqueueDocumentFigures queues a document for reading its figures with the
// given extractor version. A document already read, or queued, at that version
// is left alone.
func EnqueueDocumentFigures(docID, pdfBlob string, version int) error {
	_, err := DB.Exec(`
		INSERT INTO document_figure_jobs (document_id, pdf_blob, version)
		VALUES ($1, $2, $3)
		ON CONFLICT (document_id) DO UPDATE
		SET pdf_blob = EXCLUDED.pdf_blob, version = EXCLUDED.version, status = 'pending', run_id = NULL,
		    attempts = 0, error = '', claimed_at = NULL, claimed_by = '', updated_at = NOW()
		WHERE document_figure_jobs.version < EXCLUDED.version
		   OR document_figure_jobs.status IN ('failed', 'cancelled')
	`, docID, pdfBlob, version)
	return err
}

// figureBackfillEligible selects the documents a backfill to version $1 has
// work for: those with a PDF whose figures were not read by that version. It
// expects documents as d and document_figure_jobs left-joined as j; papers in
// the trash are the query's to leave out.
const figureBackfillEligible = `COALESCE(d.pdf_blob_name, '') <> ''
	AND (j.document_id IS NULL OR j.version < $1 OR j.status IN ('failed', 'cancelled'))`

// CountFigureBackfillEligible counts the documents a backfill would queue.
func CountFigureBackfillEligible(version int) (int, error) {
	var n int
	err := DB.QueryRow(`SELECT COUNT(*) FROM documents d
		LEFT JOIN document_figure_jobs j ON j.document_id = d.id
		WHERE d.deleted_at IS NULL AND `+figureBackfillEligible, version).Scan(&n)
	return n, err
}

// EnqueueFigureBackfill queues every eligible document under runID and
// returns how many.
func EnqueueFigureBackfill(runID string, version int) (int, error) {
	res, err := DB.Exec(`
		INSERT INTO document_figure_jobs (document_id, pdf_blob, version, run_id)
		SELECT d.id, d.pdf_blob_name, $1, $2::uuid FROM documents d
		LEFT JOIN document_figure_jobs j ON j.document_id = d.id
		WHERE d.deleted_at IS NULL AND `+figureBackfillEligible+`
		ON CONFLICT (document_id) DO UPDATE
		SET pdf_blob = EXCLUDED.pdf_blob, version = EXCLUDED.version, status = 'pending', run_id = EXCLUDED.run_id,
		    attempts = 0, error = '', claimed_at = NULL, claimed_by = '', updated_at = NOW()
		WHERE document_figure_jobs.status <> 'running'
	`, version, runID)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// AdoptFigureBackfill moves the documents still queued by an interrupted run
// to a new one, with those the old run already finished, so the new run's
// progress carries on where the old one stopped. It returns how many
// documents are still queued.
func AdoptFigureBackfill(fromRun, toRun string) (int, error) {
	if _, err := DB.Exec(`UPDATE document_figure_jobs SET run_id = $2::uuid WHERE run_id = $1::uuid`, fromRun, toRun); err != nil {
		return 0, err
	}
	p, err := FigureBackfillProgressOf(toRun)
	return p.Pending + p.Running, err
}

// FigureBackfillProgress is how far a backfill run has come.
type FigureBackfillProgress struct {
	Pending, Running, Done, Failed, Cancelled int
	Figures, Tables                           int
	WithNone                                  int // done, with nothing found
}

// FigureBackfillProgressOf counts a run's documents by state.
func FigureBackfillProgressOf(runID string) (FigureBackfillProgress, error) {
	var p FigureBackfillProgress
	err := DB.QueryRow(`
		SELECT COUNT(*) FILTER (WHERE status = 'pending'), COUNT(*) FILTER (WHERE status = 'running'),
		       COUNT(*) FILTER (WHERE status = 'done'), COUNT(*) FILTER (WHERE status = 'failed'),
		       COUNT(*) FILTER (WHERE status = 'cancelled'),
		       COALESCE(SUM(figures) FILTER (WHERE status = 'done'), 0),
		       COALESCE(SUM(tables) FILTER (WHERE status = 'done'), 0),
		       COUNT(*) FILTER (WHERE status = 'done' AND figures + tables = 0)
		FROM document_figure_jobs WHERE run_id = $1::uuid
	`, runID).Scan(&p.Pending, &p.Running, &p.Done, &p.Failed, &p.Cancelled, &p.Figures, &p.Tables, &p.WithNone)
	return p, err
}

// CancelFigureBackfill takes a run's documents that no worker has started out
// of the queue. The next backfill picks them up again.
func CancelFigureBackfill(runID string) error {
	_, err := DB.Exec(`UPDATE document_figure_jobs SET status = 'cancelled', updated_at = NOW()
		WHERE run_id = $1::uuid AND status = 'pending'`, runID)
	return err
}

// ClaimFigureJob claims the next queued document, new uploads before a
// backfill's. It returns nil when none waits.
func ClaimFigureJob(claimedBy string) (*FigureJob, error) {
	var j FigureJob
	err := DB.QueryRow(`
		UPDATE document_figure_jobs
		SET status = 'running', attempts = attempts + 1, claimed_at = NOW(), claimed_by = $1, updated_at = NOW()
		WHERE document_id = (
			SELECT document_id FROM document_figure_jobs
			WHERE status = 'pending'
			ORDER BY run_id IS NOT NULL, updated_at, document_id
			LIMIT 1
			FOR UPDATE SKIP LOCKED
		)
		RETURNING document_id, pdf_blob, version
	`, claimedBy).Scan(&j.DocumentID, &j.PDFBlob, &j.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &j, nil
}

// FinishFigureJob stores what was found in a document, replacing what an
// earlier reading found, and closes its job. It returns the keys that no
// longer exist, whose images can go. It returns ErrDocumentGone when the
// document was deleted meanwhile.
func FinishFigureJob(docID, claimedBy string, figures []DocumentFigure) (stale []string, err error) {
	tx, err := DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	nFigures, nTables := 0, 0
	keys := make([]string, 0, len(figures))
	for _, f := range figures {
		keys = append(keys, f.Key)
		if f.Kind == "table" {
			nTables++
		} else {
			nFigures++
		}
	}
	res, err := tx.Exec(`UPDATE document_figure_jobs
		SET status = 'done', error = '', figures = $3, tables = $4, claimed_at = NULL, claimed_by = '', updated_at = NOW()
		WHERE document_id = $1 AND claimed_by = $2 AND status = 'running'`, docID, claimedBy, nFigures, nTables)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		var exists bool
		if err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM document_figure_jobs WHERE document_id = $1)`, docID).Scan(&exists); err != nil {
			return nil, err
		}
		if !exists {
			return nil, ErrDocumentGone
		}
		return nil, errors.New("the claim on this document's figures was lost")
	}
	rows, err := tx.Query(`DELETE FROM document_figures WHERE document_id = $1 RETURNING key, key = ANY($2)`, docID, pq.Array(keys))
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var key string
		var kept bool
		if err := rows.Scan(&key, &kept); err != nil {
			rows.Close()
			return nil, err
		}
		if !kept {
			stale = append(stale, key)
		}
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := insertDocumentFigures(tx, docID, figures); err != nil {
		return nil, err
	}
	return stale, tx.Commit()
}

func insertDocumentFigures(tx *sql.Tx, docID string, figures []DocumentFigure) error {
	for i, f := range figures {
		mentions := f.Mentions
		if mentions == nil {
			mentions = []string{}
		}
		m, err := json.Marshal(mentions)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO document_figures
			(document_id, key, position, kind, label, caption, page, body, mentions, width, height, content_type)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`,
			docID, f.Key, i, f.Kind, f.Label, f.Caption, f.Page, f.Body, m, f.Width, f.Height, f.ContentType); err != nil {
			return err
		}
	}
	return nil
}

// FailFigureJob records a failed reading: the document is tried again until
// MaxFigureAttempts.
func FailFigureJob(docID, claimedBy, reason string) error {
	_, err := DB.Exec(`UPDATE document_figure_jobs
		SET status = CASE WHEN attempts >= $4 THEN 'failed' ELSE 'pending' END,
		    error = $3, claimed_at = NULL, claimed_by = '', updated_at = NOW()
		WHERE document_id = $1 AND claimed_by = $2 AND status = 'running'`, docID, claimedBy, reason, MaxFigureAttempts)
	return err
}

// ReleaseFigureClaims hands the claims of a stopping worker back to the queue,
// without counting the interrupted attempt.
func ReleaseFigureClaims(claimedByPrefix string) error {
	_, err := DB.Exec(`UPDATE document_figure_jobs
		SET status = 'pending', attempts = GREATEST(attempts - 1, 0), claimed_at = NULL, claimed_by = ''
		WHERE status = 'running' AND starts_with(claimed_by, $1)`, claimedByPrefix)
	return err
}

// ReclaimStaleFigureJobs returns documents claimed by a worker that died to
// the queue, or fails those that have used up their attempts.
func ReclaimStaleFigureJobs(staleAfter time.Duration) (int, error) {
	res, err := DB.Exec(`UPDATE document_figure_jobs
		SET status = CASE WHEN attempts >= $2 THEN 'failed' ELSE 'pending' END,
		    error = CASE WHEN attempts >= $2 THEN 'the worker stopped while reading this document' ELSE error END,
		    claimed_at = NULL, claimed_by = '', updated_at = NOW()
		WHERE status = 'running' AND claimed_at < NOW() - $1::interval`, staleAfter.String(), MaxFigureAttempts)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

const documentFigureColumns = `document_id, key, kind, label, caption, page, body, mentions, width, height, content_type`

func scanDocumentFigure(row interface{ Scan(...any) error }) (DocumentFigure, error) {
	var f DocumentFigure
	var mentions []byte
	if err := row.Scan(&f.DocumentID, &f.Key, &f.Kind, &f.Label, &f.Caption, &f.Page, &f.Body, &mentions,
		&f.Width, &f.Height, &f.ContentType); err != nil {
		return f, err
	}
	return f, json.Unmarshal(mentions, &f.Mentions)
}

// ListDocumentFigures returns the figures and tables of the given documents,
// each document's in the order of its pages. The caller has checked that the
// documents may be read.
func ListDocumentFigures(docIDs []string) ([]DocumentFigure, error) {
	if len(docIDs) == 0 {
		return nil, nil
	}
	rows, err := DB.Query(`SELECT `+documentFigureColumns+` FROM document_figures
		WHERE document_id = ANY($1::uuid[]) ORDER BY document_id, position`, pq.Array(docIDs))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DocumentFigure
	for rows.Next() {
		f, err := scanDocumentFigure(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// GetDocumentFigure returns one figure or table, nil when there is none.
func GetDocumentFigure(docID, key string) (*DocumentFigure, error) {
	f, err := scanDocumentFigure(DB.QueryRow(`SELECT `+documentFigureColumns+` FROM document_figures
		WHERE document_id = $1 AND key = $2`, docID, key))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &f, nil
}

// CopyDocumentFigures gives a copied document the rows of the one it was
// copied from, and marks it as read. The images are the caller's to copy.
func CopyDocumentFigures(srcID, dstID string) error {
	tx, err := DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO document_figures
		(document_id, key, position, kind, label, caption, page, body, mentions, width, height, content_type)
		SELECT $2::uuid, key, position, kind, label, caption, page, body, mentions, width, height, content_type
		FROM document_figures WHERE document_id = $1::uuid
		ON CONFLICT DO NOTHING`, srcID, dstID); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO document_figure_jobs (document_id, pdf_blob, version, status, figures, tables)
		SELECT $2::uuid, pdf_blob, version, status, figures, tables
		FROM document_figure_jobs WHERE document_id = $1::uuid AND status = 'done'
		ON CONFLICT DO NOTHING`, srcID, dstID); err != nil {
		return err
	}
	return tx.Commit()
}

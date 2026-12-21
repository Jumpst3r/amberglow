package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/lib/pq"
)

type Document struct {
	ID                   string  `json:"id"`
	FileName             string  `json:"file_name"`
	Description          string  `json:"description"`
	Authors              string  `json:"authors"`
	Version              string  `json:"version"`
	UserName             string  `json:"user_name"`
	UserID               string  `json:"user_id"`
	ChunkCount           int     `json:"chunk_count"`
	PageCount            int     `json:"page_count"`
	ProcessingDurationMs int     `json:"processing_duration_ms"`
	QueueDurationMs      int     `json:"queue_duration_ms"`
	ExtractionDurationMs int     `json:"extraction_duration_ms"`
	FetchDurationMs      int     `json:"-"`
	ParserWaitMs         int     `json:"-"`
	MetadataDurationMs   int     `json:"-"`
	EmbeddingDurationMs  int     `json:"-"`
	IndexingDurationMs   int     `json:"-"`
	IsResearchPaper      bool    `json:"is_research_paper"`
	Summary              string  `json:"summary,omitempty"`
	SampleQuestions      string  `json:"sample_questions,omitempty"`
	Collection           string  `json:"collection"`
	CollectionID         *string `json:"collection_id,omitempty"`
	// Collections is the complete set of collection paths containing this
	// paper. Collection remains the legacy primary path for older clients.
	Collections   []string   `json:"collections"`
	CollectionIDs []string   `json:"collection_ids"`
	ContentHash   string     `json:"content_hash,omitempty"`
	DblpRec       string     `json:"dblp_rec"`
	DblpCheckedAt *time.Time `json:"dblp_checked_at"`
	// Bibtex metadata (populated from DBLP bibtex entry).
	Venue     string `json:"venue"`
	VenueType string `json:"venue_type"` // "journal" or "conference"
	PubYear   string `json:"pub_year"`
	Pages     string `json:"pages"`
	Volume    string `json:"volume"`
	Number    string `json:"number"`
	Publisher string `json:"publisher"`
	DOI       string `json:"doi"`
	BibtexURL string `json:"bibtex_url"`
	RawBibtex string `json:"-"`
	// CitationKey is the paper's stable cite key; empty until it is first
	// cited or exported (see AssignCitationKey).
	CitationKey string `json:"citation_key,omitempty"`
	// RawCSL is the upstream record for the DOI as CSL-JSON: "" when never
	// looked up, "{}" when the lookup found nothing.
	RawCSL   string `json:"-"`
	Abstract string `json:"abstract"`
	// Citation count fetched from the citation sources (nil means not yet fetched).
	CitationCount          *int       `json:"citation_count"`
	CitationCountFetchedAt *time.Time `json:"citation_count_fetched_at,omitempty"`
	// Last time the document's citation metadata (references, cited-by count,
	// citing papers) was refreshed from the upstream APIs. nil means never.
	// Drives the per-paper 24h refresh throttle.
	CitationsRefreshedAt *time.Time `json:"citations_refreshed_at,omitempty"`
	// Highest page number the owner has scrolled to in reading mode (1-indexed).
	// Combined with PageCount this is shown as % read in the library.
	ReadPagesMax             int        `json:"read_pages_max"`
	ReadingProgressUpdatedAt *time.Time `json:"reading_progress_updated_at,omitempty"`
	// OpenedAt is when the owner first opened this paper. nil means they never
	// have, which is what the library's "New" marker keys off — so it is sent
	// even when unset, rather than omitted as an absent field.
	OpenedAt *time.Time `json:"opened_at"`
	// PossibleDuplicateOf names another document in the same library that the
	// post-ingestion duplicate check matched, and PossibleDuplicateSignal says
	// why ("doi", "title_author", "content_hash"). Advisory only: the document
	// is kept, and the owner can dismiss the flag.
	PossibleDuplicateOf     *string `json:"possible_duplicate_of,omitempty"`
	PossibleDuplicateSignal string  `json:"possible_duplicate_signal,omitempty"`
	// ReadLater is true when the user has flagged the doc to read later. It is
	// orthogonal to Collection (a paper can be in any collection AND in the
	// read-later list at the same time). Auto-cleared on read completion.
	ReadLater        bool       `json:"read_later"`
	ReadLaterAddedAt *time.Time `json:"read_later_added_at,omitempty"`
	// DeletedAt marks a document as in the trash: set, it is out of the library,
	// out of search, out of retrieval and out of every export, but whole and
	// restorable until the reaper purges it. NULL is the live library, and every
	// read path filters on that.
	DeletedAt *time.Time `json:"deleted_at,omitempty"`
	// DeletedBy is who put it there, which is worth recording for a paper in a
	// shared collection.
	DeletedBy string `json:"deleted_by,omitempty"`
	// Creators is the document's structured creator list (authors, editors,
	// …) from document_creators. Absent on rows that predate the backfill, in
	// which case bibgen falls back to re-parsing Authors.
	Creators []Creator `json:"creators,omitempty"`
	// PDFBlobName is the blob storage object name (e.g. "{id}.pdf").
	PDFBlobName string `json:"-"`
	// HasPDF reports whether a stored PDF backs this row. False for a
	// reference added without one (a DOI with no open-access copy, a .bib
	// entry with no attachment): it is citeable and exportable, but there is
	// nothing to read, search or chat with until a PDF is attached. Sent
	// only by the list and detail reads that compute it.
	HasPDF *bool `json:"has_pdf,omitempty"`
	// ItemType is the kind of work as the source library typed it (Zotero's
	// itemType, e.g. "webpage", "computerProgram"); empty when unknown.
	ItemType string `json:"item_type,omitempty"`
	// PDFOrigin says where the stored PDF came from when nobody supplied it
	// as a file: PDFOriginWebSnapshot for one made from a saved web page.
	PDFOrigin string `json:"pdf_origin,omitempty"`
	// AccessDate is when a web page was read ("2021-12-07"), which its
	// citation prints; empty for anything else or when unknown.
	AccessDate string `json:"access_date,omitempty"`
	// PubDate is the publication date as precisely as it is known ("2015",
	// "2015-04", "2015-04-08"). PubYear remains the year; this adds the month
	// and day, and only counts while its year matches PubYear.
	PubDate string `json:"pub_date,omitempty"`
	// WorkFields are the citation facts no column holds (a book's ISBN and
	// edition, a report's type, a talk's event), keyed by CSL variable name;
	// see WorkFieldKeys. Sent by the detail and library reads.
	WorkFields map[string]string `json:"work_fields,omitempty"`
	// EmbeddingSkipped says why the stored PDF was not embedded, which leaves
	// the document out of search and chat: EmbeddingSkippedTooLarge, or empty
	// when it was indexed normally.
	EmbeddingSkipped string `json:"embedding_skipped,omitempty"`
	// WorkInference is what came of reading the leading pages for the kind
	// of work (WorkInferenceOK, …). Read only by the metadata backfill.
	WorkInference string `json:"-"`
	// FieldSources says where each citation fact came from (FieldSourcePDF,
	// …), keyed as the Details tab names the facts. A fact with no entry
	// came from an import, or predates the record.
	FieldSources map[string]string `json:"field_sources,omitempty"`
	// PublishedVersion is set on a preprint for which the background pass has
	// found a formally published version the owner has not yet accepted or
	// dismissed. Sent only by the library list.
	PublishedVersion *PublishedVersion `json:"published_version,omitempty"`
	// Retraction is set when the weekly pass has found the paper retracted,
	// withdrawn or under an expression of concern. Sent only by the library
	// list.
	Retraction *Retraction `json:"retraction,omitempty"`
	// FileSizeBytes is how much the stored PDF occupies, recorded at ingestion
	// from the file the worker extracted. It is what the owner's storage usage
	// is summed from; 0 on a metadata-only row, and on documents ingested
	// before sizes were recorded until the worker's backfill measures them.
	FileSizeBytes int64 `json:"file_size_bytes,omitempty"`
	// SourceURL is the page the PDF was imported from when the import flowed
	// through the browser extension. Empty for direct uploads.
	SourceURL string `json:"source_url,omitempty"`
	// ImportedVia identifies the ingestion entry point ("extension" for browser
	// extension imports, "mcp" for MCP-server ingests, "" for the default web upload).
	ImportedVia string `json:"imported_via,omitempty"`
	// ImportState is where an imported paper is in its import: "" settled,
	// ImportStateWriting (left out of the library list until whole), or
	// ImportStatePDFPending (its PDF is queued for ingestion).
	ImportState string `json:"import_state,omitempty"`
	// License is the canonical id of the licence found for the paper's
	// open-access copy ("cc-by", "arxiv-nonexclusive", …; see oafetch), ""
	// when none is known. LicenseURL and LicenseSource say what the source
	// gave and which source it was. Sent only by the detail read.
	License       string    `json:"license,omitempty"`
	LicenseURL    string    `json:"license_url,omitempty"`
	LicenseSource string    `json:"license_source,omitempty"`
	Tags          []Tag     `json:"tags"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// InsertDocument creates a new document row. If doc.ID is set it is used as the
// primary key; otherwise the database generates a UUID.
//
// It enforces the owner's limits as the last line behind the checks the
// ingest routes make first: a row that would take the owner past their
// document cap (MaxDocumentsFor, live and trashed rows counted) is refused
// with a *StorageLimitError, checked and inserted under a per-account lock
// so parallel imports cannot overshoot it; and a row without a PDF (a
// reference: no content hash, blob or size) is refused when the owner has no
// room left for its record (DocumentRecordBytes). A row made by PDF
// ingestion is not checked for bytes: its job's storage reservation holds
// them already.
func InsertDocument(doc *Document) error {
	if doc.UserID != "" && doc.ContentHash == "" && doc.PDFBlobName == "" && doc.FileSizeBytes == 0 {
		if err := CheckStorageHeadroom(doc.UserID, DocumentRecordBytes); err != nil {
			var limitErr *StorageLimitError
			if errors.As(err, &limitErr) {
				return err
			}
			// An unreadable usage does not stop one row; the cap below
			// still applies.
		}
	}
	limit := MaxDocumentsFor(doc.UserID)
	if doc.UserID == "" || limit <= 0 {
		return insertDocumentRow(DB, doc)
	}
	tx, err := DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // a no-op once committed
	if _, err := tx.Exec(`SELECT pg_advisory_xact_lock(hashtext('documents:' || $1))`, doc.UserID); err != nil {
		return err
	}
	n, err := countStoredDocuments(tx, doc.UserID)
	if err != nil {
		return err
	}
	if n >= limit {
		return &StorageLimitError{Usage: UserStorage{DocumentCount: n, DocumentLimit: limit}, Documents: true}
	}
	if err := insertDocumentRow(tx, doc); err != nil {
		return err
	}
	return tx.Commit()
}

// countStoredDocuments counts every document row userID owns, trashed ones
// included: the document cap counts the trash, which still holds its rows.
func countStoredDocuments(q rowQuerier, userID string) (int, error) {
	var n int
	err := q.QueryRow(`SELECT COUNT(*) FROM documents WHERE user_id = $1`, userID).Scan(&n)
	return n, err
}

func insertDocumentRow(q rowQuerier, doc *Document) error {
	if doc.ID != "" {
		return q.QueryRow(`
			INSERT INTO documents (id, file_name, description, authors, version, user_name, user_id, page_count, chunk_count, processing_duration_ms, queue_duration_ms, extraction_duration_ms, fetch_duration_ms, parser_wait_ms, metadata_duration_ms, embedding_duration_ms, indexing_duration_ms, is_research_paper, collection, content_hash, pdf_blob_name, source_url, imported_via, file_size_bytes, import_state)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23, $24, $25)
			RETURNING created_at, updated_at
		`, doc.ID, doc.FileName, doc.Description, doc.Authors, doc.Version, doc.UserName, doc.UserID, doc.PageCount, doc.ChunkCount, doc.ProcessingDurationMs, doc.QueueDurationMs, doc.ExtractionDurationMs, doc.FetchDurationMs, doc.ParserWaitMs, doc.MetadataDurationMs, doc.EmbeddingDurationMs, doc.IndexingDurationMs, doc.IsResearchPaper, doc.Collection, doc.ContentHash, doc.PDFBlobName, doc.SourceURL, doc.ImportedVia, doc.FileSizeBytes, doc.ImportState,
		).Scan(&doc.CreatedAt, &doc.UpdatedAt)
	}
	return q.QueryRow(`
		INSERT INTO documents (file_name, description, authors, version, user_name, user_id, page_count, chunk_count, processing_duration_ms, queue_duration_ms, extraction_duration_ms, fetch_duration_ms, parser_wait_ms, metadata_duration_ms, embedding_duration_ms, indexing_duration_ms, is_research_paper, collection, content_hash, pdf_blob_name, source_url, imported_via, file_size_bytes, import_state)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23, $24)
		RETURNING id, created_at, updated_at
	`, doc.FileName, doc.Description, doc.Authors, doc.Version, doc.UserName, doc.UserID, doc.PageCount, doc.ChunkCount, doc.ProcessingDurationMs, doc.QueueDurationMs, doc.ExtractionDurationMs, doc.FetchDurationMs, doc.ParserWaitMs, doc.MetadataDurationMs, doc.EmbeddingDurationMs, doc.IndexingDurationMs, doc.IsResearchPaper, doc.Collection, doc.ContentHash, doc.PDFBlobName, doc.SourceURL, doc.ImportedVia, doc.FileSizeBytes, doc.ImportState,
	).Scan(&doc.ID, &doc.CreatedAt, &doc.UpdatedAt)
}

// ownLibraryDocIDs selects the ids of every document in $1's own library: the
// ones they uploaded, the ones whose legacy collection_id points into a
// collection they own, and the ones filed into such a collection through
// document_collections. It includes trashed rows; callers filter deleted_at.
//
// Written as a UNION of three index lookups on purpose: the same test as one
// OR-ed WHERE clause (user_id = $1 OR ... OR EXISTS (...)) cannot use any
// index and scans the whole documents table, which makes the library list
// and the polled version check slow on a large table.
const ownLibraryDocIDs = `(
	SELECT id FROM documents WHERE user_id = $1
	UNION
	SELECT id FROM documents WHERE collection_id IN (SELECT id FROM collections WHERE owner_id = $1)
	UNION
	SELECT dc.document_id FROM document_collections dc
	JOIN collections c ON c.id = dc.collection_id
	WHERE c.owner_id = $1
)`

// ListDocumentsByUserID returns the documents the library list renders: those
// owned by the given user, plus documents uploaded by others into collections
// the user owns.
//
// Abstracts are deliberately excluded: they are the largest column on the row
// and only the detail pane shows them, which reads them from the per-document
// metadata endpoint.
func ListDocumentsByUserID(userID string) ([]Document, error) {
	docs, _, err := ListDocumentsWithVersion(userID)
	return docs, err
}

// ListDocumentsWithVersion returns ListDocumentsByUserID's list together with
// its LibraryVersion, computed from the rows themselves. Both select through
// ownLibraryDocIDs, so this is the fingerprint GetLibraryVersion would return
// for the same snapshot, without a second pass over the library; and because
// it is taken from the list itself it can never describe a different state.
// updated_at comes back as the same ::text cast GetLibraryVersion uses, so a
// client comparing the two sees identical strings.
func ListDocumentsWithVersion(userID string) ([]Document, LibraryVersion, error) {
	var version LibraryVersion
	rows, err := DB.Query(`
		SELECT updated_at::text, id, file_name, description, authors, version, user_name, user_id, chunk_count, page_count, is_research_paper, collection, dblp_rec, dblp_checked_at, venue, venue_type, pub_year, pages, volume, number, publisher, doi, bibtex_url, citation_count, citation_count_fetched_at, citations_refreshed_at, read_pages_max, reading_progress_updated_at, opened_at, read_later, read_later_added_at, COALESCE(source_url, ''), COALESCE(imported_via, ''), possible_duplicate_of, possible_duplicate_signal, (COALESCE(pdf_blob_name, '') <> ''), item_type, pdf_origin, embedding_skipped, access_date, pub_date, csl_fields, field_sources, published_version_rec, published_version_venue, published_version_year, CASE WHEN `+retractionCurrent+` THEN retraction_status ELSE '' END, retraction_notice_doi, retraction_date, retraction_source, import_state, created_at, updated_at
		FROM documents
		WHERE deleted_at IS NULL AND import_state <> 'writing' AND id IN `+ownLibraryDocIDs+`
		ORDER BY created_at DESC
	`, userID)
	if err != nil {
		return nil, version, err
	}
	defer rows.Close()

	var docs []Document
	for rows.Next() {
		var d Document
		var hasPDF bool
		var pv PublishedVersion
		var rt Retraction
		var updatedText sql.NullString
		var workFields, fieldSources []byte
		if err := rows.Scan(&updatedText, &d.ID, &d.FileName, &d.Description, &d.Authors, &d.Version, &d.UserName, &d.UserID, &d.ChunkCount, &d.PageCount, &d.IsResearchPaper, &d.Collection, &d.DblpRec, &d.DblpCheckedAt, &d.Venue, &d.VenueType, &d.PubYear, &d.Pages, &d.Volume, &d.Number, &d.Publisher, &d.DOI, &d.BibtexURL, &d.CitationCount, &d.CitationCountFetchedAt, &d.CitationsRefreshedAt, &d.ReadPagesMax, &d.ReadingProgressUpdatedAt, &d.OpenedAt, &d.ReadLater, &d.ReadLaterAddedAt, &d.SourceURL, &d.ImportedVia, &d.PossibleDuplicateOf, &d.PossibleDuplicateSignal, &hasPDF, &d.ItemType, &d.PDFOrigin, &d.EmbeddingSkipped, &d.AccessDate, &d.PubDate, &workFields, &fieldSources, &pv.DblpRec, &pv.Venue, &pv.Year, &rt.Status, &rt.NoticeDOI, &rt.Date, &rt.Source, &d.ImportState, &d.CreatedAt, &d.UpdatedAt); err != nil {
			return nil, version, err
		}
		version.Count++
		// Postgres's timestamp text has fixed-width date and time fields, so
		// the latest one is also the greatest string (MAX(updated_at)::text).
		if updatedText.Valid && updatedText.String > version.UpdatedAt {
			version.UpdatedAt = updatedText.String
		}
		d.HasPDF = boolPtr(hasPDF)
		d.WorkFields = decodeWorkFields(workFields)
		d.FieldSources = decodeFieldSources(fieldSources)
		if pv.DblpRec != "" {
			v := pv
			d.PublishedVersion = &v
		}
		if rt.Status != "" {
			r := rt
			d.Retraction = &r
		}
		docs = append(docs, d)
	}
	if err := rows.Err(); err != nil {
		return nil, version, err
	}
	AttachCreators(docs)
	if err := AttachDocumentCollections(docs); err != nil {
		return nil, version, err
	}
	// Papers others filed into userID's collections keep their own
	// collections private.
	if err := ScopeDocumentCollections(userID, docs); err != nil {
		return nil, version, err
	}
	return docs, version, nil
}

// ListDocumentDOIsByUserID returns a lower-cased DOI → document ID index over
// every document the user can reach: their own, those in collections they own,
// and those in collections shared with them. Reference enrichment uses it to
// link a paper's references to copies already in the library, so it is called
// once per document by the bulk refresh jobs — a narrow projection rather than
// ListDocumentsByUserID's full rows.
//
// When several accessible documents carry the same DOI, the user's own copy
// wins, then the oldest, so the link is stable across runs.
func ListDocumentDOIsByUserID(userID string) (map[string]string, error) {
	rows, err := DB.Query(`
		SELECT id, LOWER(doi) FROM documents
		WHERE deleted_at IS NULL AND doi != ''
		  AND (id IN `+ownLibraryDocIDs+`
		       OR id IN (SELECT dc.document_id FROM document_collections dc WHERE dc.collection_id IN `+memberCollectionIDs+`))
		ORDER BY (user_id = $1) DESC, created_at ASC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	index := make(map[string]string)
	for rows.Next() {
		var id, doi string
		if err := rows.Scan(&id, &doi); err != nil {
			return nil, err
		}
		if doi == "" {
			continue
		}
		if _, ok := index[doi]; !ok {
			index[doi] = id
		}
	}
	return index, rows.Err()
}

// LibraryPaperKey is what tells one paper the user can reach apart from
// another: enough to recognise a paper found elsewhere (on OpenAlex, in a
// reference list) as one the library already holds, by DOI, by arXiv id or
// by title and authors.
type LibraryPaperKey struct {
	ID        string
	DOI       string
	Title     string
	Authors   string
	PubYear   string
	SourceURL string
	FileName  string
}

// ListLibraryPaperKeysByUserID returns LibraryPaperKey for every live
// document the user can reach, over the same documents as
// ListDocumentDOIsByUserID (their own, those in collections they own, and
// those in collections shared with them), in the same order: the user's own
// copy first, then the oldest.
func ListLibraryPaperKeysByUserID(userID string) ([]LibraryPaperKey, error) {
	rows, err := DB.Query(`
		SELECT id, COALESCE(doi, ''), COALESCE(description, ''), COALESCE(authors, ''), COALESCE(pub_year, ''),
		       COALESCE(source_url, ''), file_name
		FROM documents
		WHERE deleted_at IS NULL
		  AND (id IN `+ownLibraryDocIDs+`
		       OR id IN (SELECT dc.document_id FROM document_collections dc WHERE dc.collection_id IN `+memberCollectionIDs+`))
		ORDER BY (user_id = $1) DESC, created_at ASC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LibraryPaperKey
	for rows.Next() {
		var k LibraryPaperKey
		if err := rows.Scan(&k.ID, &k.DOI, &k.Title, &k.Authors, &k.PubYear, &k.SourceURL, &k.FileName); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// UpdateReadingProgress idempotently raises the read_pages_max counter for
// a document (docID, userID). The new value never decreases — concurrent
// writers that arrive out of order won't undo earlier progress.
//
// Recording progress also settles opened_at: a paper being read has plainly
// been opened, whichever surface reported it, so the library's "New" marker
// clears even when the open was never announced separately.
func UpdateReadingProgress(docID, userID string, pages int) error {
	if pages < 0 {
		pages = 0
	}
	_, err := DB.Exec(`
		UPDATE documents
		SET read_pages_max = GREATEST(read_pages_max, $2),
		    reading_progress_updated_at = NOW(),
		    opened_at = COALESCE(opened_at, NOW())
		WHERE id = $1 AND user_id = $3
	`, docID, pages, userID)
	return err
}

// MarkDocumentOpened records the first time a paper was opened, which is what
// takes the library's "New" marker off it.
//
// The first open is the one kept: the marker answers "have I looked at this
// yet?", so a later visit must not rewrite the timestamp that already answered
// it. Writing is therefore idempotent and the call can be fired on every open
// without the client tracking which ones it has already reported.
//
// The row must be one the caller's library actually shows — their own upload,
// or a collaborator's upload into a collection they own — the same rule
// ListDocumentsByUserID uses, so anything carrying the marker can clear it.
// Returns sql.ErrNoRows when no such document exists.
//
// updated_at is deliberately left alone. The library polls a count-and-latest-
// updated_at fingerprint to decide whether to pull the whole list down again,
// and opening a paper is not a change to the shelf — bumping it would make
// every click cost a full refetch of the library for a badge the page has
// already dropped.
func MarkDocumentOpened(docID, userID string) error {
	res, err := DB.Exec(`
		UPDATE documents
		SET opened_at = COALESCE(opened_at, NOW())
		WHERE id = $1
		  AND (user_id = $2
		       OR EXISTS (SELECT 1 FROM document_collections dc JOIN collections c ON c.id = dc.collection_id
		                  WHERE dc.document_id = documents.id AND c.owner_id = $2))
	`, docID, userID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// SetReadLater toggles the read-later flag on a document the user owns.
// Returns sql.ErrNoRows if the document isn't found / not owned.
func SetReadLater(docID, userID string, on bool) error {
	var res sql.Result
	var err error
	if on {
		res, err = DB.Exec(`
			UPDATE documents
			SET read_later = TRUE,
			    read_later_added_at = COALESCE(read_later_added_at, NOW()),
			    updated_at = NOW()
			WHERE id = $1 AND user_id = $2
		`, docID, userID)
	} else {
		res, err = DB.Exec(`
			UPDATE documents
			SET read_later = FALSE,
			    read_later_added_at = NULL,
			    updated_at = NOW()
			WHERE id = $1 AND user_id = $2
		`, docID, userID)
	}
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// SetSharedReadLater toggles a collaborator's own read-later flag for a
// document they don't own but can access through a shared collection. The
// owner's documents.read_later column is left untouched.
func SetSharedReadLater(userID, docID string, on bool) error {
	if on {
		_, err := DB.Exec(`
			INSERT INTO shared_read_later (user_id, document_id)
			VALUES ($1, $2)
			ON CONFLICT (user_id, document_id) DO NOTHING
		`, userID, docID)
		return err
	}
	_, err := DB.Exec(`
		DELETE FROM shared_read_later
		WHERE user_id = $1 AND document_id = $2
	`, userID, docID)
	return err
}

// GetDocumentHeader reads only what an access check and a file download need
// — id, file name, uploader, DOI and trash state — in one query, for hot paths
// (the PDF routes run once per streamed Range chunk) that do not need
// GetDocument's extra round trips for creators and collections.
func GetDocumentHeader(id string) (*Document, error) {
	var d Document
	err := DB.QueryRow(`
		SELECT id, file_name, user_id, doi, deleted_at FROM documents WHERE id = $1
	`, id).Scan(&d.ID, &d.FileName, &d.UserID, &d.DOI, &d.DeletedAt)
	if err != nil {
		return nil, err
	}
	return &d, nil
}

func GetDocument(id string) (*Document, error) {
	var d Document
	var hasPDF bool
	var workFields, fieldSources []byte
	err := DB.QueryRow(`
		SELECT id, file_name, description, authors, version, user_name, user_id, chunk_count, page_count, is_research_paper, collection, dblp_rec, dblp_checked_at, venue, venue_type, pub_year, pages, volume, number, publisher, doi, bibtex_url, raw_bibtex, citation_key, raw_csl, citation_count, citation_count_fetched_at, citations_refreshed_at, abstract, COALESCE(source_url, ''), (COALESCE(pdf_blob_name, '') <> ''), item_type, pdf_origin, embedding_skipped, access_date, pub_date, csl_fields, field_sources, license, license_url, license_source, created_at, updated_at, deleted_at, COALESCE(deleted_by, '')
		FROM documents WHERE id = $1
	`, id).Scan(&d.ID, &d.FileName, &d.Description, &d.Authors, &d.Version, &d.UserName, &d.UserID, &d.ChunkCount, &d.PageCount, &d.IsResearchPaper, &d.Collection, &d.DblpRec, &d.DblpCheckedAt, &d.Venue, &d.VenueType, &d.PubYear, &d.Pages, &d.Volume, &d.Number, &d.Publisher, &d.DOI, &d.BibtexURL, &d.RawBibtex, &d.CitationKey, &d.RawCSL, &d.CitationCount, &d.CitationCountFetchedAt, &d.CitationsRefreshedAt, &d.Abstract, &d.SourceURL, &hasPDF, &d.ItemType, &d.PDFOrigin, &d.EmbeddingSkipped, &d.AccessDate, &d.PubDate, &workFields, &fieldSources, &d.License, &d.LicenseURL, &d.LicenseSource, &d.CreatedAt, &d.UpdatedAt, &d.DeletedAt, &d.DeletedBy)
	if err != nil {
		return nil, err
	}
	d.HasPDF = boolPtr(hasPDF)
	d.WorkFields = decodeWorkFields(workFields)
	d.FieldSources = decodeFieldSources(fieldSources)
	// Best-effort: every consumer of Creators falls back to re-parsing Authors,
	// so a failed lookup costs citation precision rather than the document.
	if creators, cerr := ListCreators(d.ID); cerr == nil {
		d.Creators = creators
	}
	// AttachDocumentCollections works on a slice of values; copy the enriched
	// membership fields back onto this detail row.
	enriched := []Document{d}
	if err := AttachDocumentCollections(enriched); err == nil {
		d.Collections = enriched[0].Collections
		d.CollectionIDs = enriched[0].CollectionIDs
	}
	return &d, nil
}

func boolPtr(b bool) *bool { return &b }

// DocumentPrimaryCollectionID returns the row's legacy collection_id: the
// collection its chunks are filed under for retrieval. "" when unfiled.
func DocumentPrimaryCollectionID(docID string) (string, error) {
	var id sql.NullString
	err := DB.QueryRow(`SELECT collection_id::text FROM documents WHERE id = $1 AND deleted_at IS NULL`, docID).Scan(&id)
	if err != nil {
		return "", err
	}
	return id.String, nil
}

// IngestTimings is where one PDF ingest spent its time, phase by phase, in
// the order the phases run:
//
//   - Queue: submission until a worker pipeline claimed the job.
//   - Fetch: loading the claimed job and its PDF (blob download, page count).
//   - ParserWait: waiting for a parser slot (WORKER_PARSERS) once fetched.
//   - Extraction: the PDF parse itself.
//   - Metadata: first-page text and LLM title/author inference, when run.
//   - Embedding: chunking, dense embeddings and sparse vectors.
//   - Indexing: the auto-filing join, collection lookup and Qdrant upsert.
//
// TotalMs is the wall-clock time from submission to the document row being
// written, so it also covers the few gaps between phases.
type IngestTimings struct {
	TotalMs      int
	QueueMs      int
	FetchMs      int
	ParserWaitMs int
	ExtractionMs int
	MetadataMs   int
	EmbeddingMs  int
	IndexingMs   int
}

// ApplyTo copies the timings onto a document about to be inserted.
func (t IngestTimings) ApplyTo(doc *Document) {
	doc.ProcessingDurationMs = t.TotalMs
	doc.QueueDurationMs = t.QueueMs
	doc.ExtractionDurationMs = t.ExtractionMs
	doc.FetchDurationMs = t.FetchMs
	doc.ParserWaitMs = t.ParserWaitMs
	doc.MetadataDurationMs = t.MetadataMs
	doc.EmbeddingDurationMs = t.EmbeddingMs
	doc.IndexingDurationMs = t.IndexingMs
}

// AttachDocumentPDF records a PDF ingested into an existing row that had none.
// Only a row without a stored PDF is updated, so a second attach racing the
// first (or one aimed at a paper that already has its file) changes nothing
// and reports false. Bibliographic fields, the cite key, tags, notes and
// collection memberships are untouched: attaching the file is not re-adding
// the paper.
func AttachDocumentPDF(id, blobName, fileName, contentHash string, pageCount, chunkCount int, sizeBytes int64, t IngestTimings) (bool, error) {
	res, err := DB.Exec(`
		UPDATE documents
		SET pdf_blob_name = $2, file_name = $3, content_hash = $4, page_count = $5, chunk_count = $6,
		    file_size_bytes = $7, processing_duration_ms = $8, queue_duration_ms = $9,
		    extraction_duration_ms = $10, fetch_duration_ms = $11, parser_wait_ms = $12,
		    metadata_duration_ms = $13, embedding_duration_ms = $14, indexing_duration_ms = $15,
		    import_state = '', updated_at = NOW()
		WHERE id = $1 AND COALESCE(pdf_blob_name, '') = '' AND deleted_at IS NULL
	`, id, blobName, fileName, contentHash, pageCount, chunkCount, sizeBytes, t.TotalMs, t.QueueMs,
		t.ExtractionMs, t.FetchMs, t.ParserWaitMs, t.MetadataMs, t.EmbeddingMs, t.IndexingMs)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// ReplacePlaceholderMetadata stores the title, authors and version read off a
// PDF's first page on a row whose title was only a placeholder (the file
// name). Each field is written only while the row still holds what the
// import put there (the placeholder title, no authors, no version), so an
// edit the owner made while the PDF was being processed is kept. An empty
// value leaves its field alone.
func ReplacePlaceholderMetadata(id, placeholder, title, authors, version string, isResearchPaper bool) error {
	_, err := DB.Exec(`
		UPDATE documents
		SET description = CASE WHEN $3 <> '' AND description = $2 THEN $3 ELSE description END,
		    authors = CASE WHEN $4 <> '' AND COALESCE(authors, '') = '' THEN $4 ELSE authors END,
		    version = CASE WHEN $5 <> '' AND COALESCE(version, '') = '' THEN $5 ELSE version END,
		    is_research_paper = CASE WHEN description = $2 THEN $6 ELSE is_research_paper END,
		    updated_at = NOW()
		WHERE id = $1 AND deleted_at IS NULL
	`, id, placeholder, title, authors, version, isResearchPaper)
	return err
}

// SetDocumentItemType records the kind of work a row is, as the source
// library typed it.
func SetDocumentItemType(id, itemType string) error {
	_, err := DB.Exec(`UPDATE documents SET item_type = $2 WHERE id = $1 AND deleted_at IS NULL`, id, itemType)
	return err
}

// SetDocumentIsResearchPaper records whether the paper indexes (DBLP,
// Crossref, the citation sources) are asked about a document.
func SetDocumentIsResearchPaper(id string, v bool) error {
	_, err := DB.Exec(`UPDATE documents SET is_research_paper = $2 WHERE id = $1 AND deleted_at IS NULL`, id, v)
	return err
}

// WebItemTypes are the kinds of work that are web pages rather than papers: a
// page on a site, a blog post, a post in a forum. They are cited by their URL
// and the day they were read, have no DOI, abstract or citation graph, and are
// never sent to the paper indexes (DBLP, Crossref, OpenAlex).
var WebItemTypes = map[string]bool{"webpage": true, "blogPost": true, "forumPost": true}

// ItemTypeWebpage is the item type of a web page added by its address.
const ItemTypeWebpage = "webpage"

// IsWebItemType reports whether an item type is a web page (see WebItemTypes).
func IsWebItemType(t string) bool { return WebItemTypes[t] }

// IsWebPage reports whether the document is a web page (see WebItemTypes).
func (d Document) IsWebPage() bool { return IsWebItemType(d.ItemType) }

// PDFOriginWebSnapshot marks a PDF made from a web page snapshot.
const PDFOriginWebSnapshot = "web_snapshot"

// EmbeddingSkippedTooLarge marks a document whose PDF has more chunks than
// one document may hold, so it was stored without being embedded.
const EmbeddingSkippedTooLarge = "too_large"

// EmbeddingSkippedAICredits marks a document stored without being embedded
// because its owner's AI credits could not cover it. It is indexed once they
// can (ClaimCreditsReindexTargets).
const EmbeddingSkippedAICredits = "ai_credits"

// SetDocumentEmbeddingSkipped records why a row's PDF was not embedded, or
// clears the reason with "" once it has been.
func SetDocumentEmbeddingSkipped(id, reason string) error {
	_, err := DB.Exec(`UPDATE documents SET embedding_skipped = $2,
		-- Indexed: start counting afresh. Held back for credits again: that
		-- attempt did not fail, it waited, so it does not count either.
		reindex_attempts = CASE WHEN $2 = '' THEN 0
			WHEN $2 = 'ai_credits' THEN GREATEST(reindex_attempts - 1, 0)
			ELSE reindex_attempts END
		WHERE id = $1 AND deleted_at IS NULL`, id, reason)
	return err
}

// creditsReindexRetry is how long a queued re-index waits before another
// sweep may queue it again (it failed, or the worker never got to it), and
// creditsReindexMaxAttempts how many times it is queued at most.
const (
	creditsReindexRetry       = "6 hours"
	creditsReindexMaxAttempts = 5
)

// CreditsReindexOwners lists the accounts with documents waiting to be
// indexed for want of AI credits that a sweep may queue now.
func CreditsReindexOwners(limit int) ([]string, error) {
	rows, err := DB.Query(`
		SELECT DISTINCT user_id FROM documents
		WHERE embedding_skipped = $1 AND deleted_at IS NULL
		  AND COALESCE(pdf_blob_name, '') <> ''
		  AND reindex_attempts < $2
		  AND (reindex_requested_at IS NULL OR reindex_requested_at < NOW() - INTERVAL '`+creditsReindexRetry+`')
		LIMIT $3`, EmbeddingSkippedAICredits, creditsReindexMaxAttempts, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// ClaimCreditsReindexTargets marks up to limit of userID's documents waiting
// for AI credits as queued and returns them to be re-embedded. The claim is
// one UPDATE, so sweeps running at once in several processes queue each
// document once. docID, when set, claims that document only, unless it was
// queued in the last ten minutes (the reader asked for it; the job queued
// then is likely still running). Either way a document is claimed at most
// creditsReindexMaxAttempts times, so one whose re-index keeps failing is not
// parsed again and again at the reader's request.
func ClaimCreditsReindexTargets(userID, docID string, limit int) ([]ReembedTarget, error) {
	rows, err := DB.Query(`
		UPDATE documents SET reindex_requested_at = NOW(), reindex_attempts = reindex_attempts + 1
		WHERE id IN (
			SELECT id FROM documents
			WHERE user_id = $1 AND embedding_skipped = $2 AND deleted_at IS NULL
			  AND COALESCE(pdf_blob_name, '') <> ''
			  AND reindex_attempts < $4
			  AND ($3 <> '' AND id::text = $3
			       AND (reindex_requested_at IS NULL OR reindex_requested_at < NOW() - INTERVAL '10 minutes')
			       OR $3 = ''
			          AND (reindex_requested_at IS NULL OR reindex_requested_at < NOW() - INTERVAL '`+creditsReindexRetry+`'))
			ORDER BY created_at ASC
			LIMIT $5
			FOR UPDATE SKIP LOCKED)
		AND deleted_at IS NULL
		RETURNING id, file_name, description, authors, version, user_name, user_id,
		       page_count, is_research_paper, collection, collection_id,
		       COALESCE(content_hash, ''), COALESCE(pdf_blob_name, '')`,
		userID, EmbeddingSkippedAICredits, docID, creditsReindexMaxAttempts, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ReembedTarget
	for rows.Next() {
		var t ReembedTarget
		if err := rows.Scan(&t.ID, &t.FileName, &t.Description, &t.Authors, &t.Version,
			&t.UserName, &t.UserID, &t.PageCount, &t.IsResearchPaper,
			&t.Collection, &t.CollectionID, &t.ContentHash, &t.PDFBlobName); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// SetDocumentPDFOrigin records where a row's PDF comes from.
func SetDocumentPDFOrigin(id, origin string) error {
	_, err := DB.Exec(`UPDATE documents SET pdf_origin = $2 WHERE id = $1 AND deleted_at IS NULL`, id, origin)
	return err
}

// GetDocumentOwner returns the account a document belongs to. An empty owner
// (or a document that no longer exists) is returned as an empty string, which
// callers weighing consent must treat as "nobody who could have agreed".
func GetDocumentOwner(id string) (string, error) {
	var owner string
	err := DB.QueryRow(`SELECT COALESCE(user_id, '') FROM documents WHERE id = $1`, id).Scan(&owner)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return owner, nil
}

// GetDocumentBlobName returns the blob storage name for a document's PDF.
func GetDocumentBlobName(id string) (blobName string, err error) {
	err = DB.QueryRow(`SELECT COALESCE(pdf_blob_name, '') FROM documents WHERE id = $1`, id).Scan(&blobName)
	return
}

// FindDocumentBySourceURLAndUser finds a live document imported from this URL
// for its owner. It supports the extension's no-bytes duplicate preflight.
func FindDocumentBySourceURLAndUser(sourceURL, userID string) (*Document, error) {
	var d Document
	err := DB.QueryRow(`
		SELECT id, file_name FROM documents
		WHERE user_id = $1 AND source_url = $2 AND deleted_at IS NULL
		ORDER BY created_at DESC LIMIT 1`, userID, sourceURL).Scan(&d.ID, &d.FileName)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &d, nil
}

// UpdateDocumentFields updates any subset of description, authors, version by UUID.
// Column names are resolved from a fixed map — user-supplied keys never appear in SQL.
// documentFieldMaxBytes bounds what an edit may write into each field. Every
// one is far past a real value (an author list of thousands of names fits),
// and short enough that the text processing run over these fields on every
// render and export stays cheap, for the owner and for whoever the paper is
// shared with.
var documentFieldMaxBytes = map[string]int{
	"description":  4 << 10,
	"authors":      256 << 10,
	"abstract":     64 << 10,
	"venue":        1 << 10,
	"publisher":    1 << 10,
	"collection":   4 << 10,
	"source_url":   8 << 10,
	"doi":          256,
	"version":      256,
	"pub_year":     64,
	"volume":       256,
	"number":       256,
	"pages":        256,
	"access_date":  64,
	"pub_date":     64,
	"citation_key": 256,
}

// MaxCreatorsPerDocument and maxCreatorNameBytes bound a hand-edited creator
// list the same way.
const (
	MaxCreatorsPerDocument = 10000
	maxCreatorNameBytes    = 1 << 10
)

// TooLongDocumentField returns a field of fields whose value is past what an
// edit may write into it, or "" when every one fits. Fields it does not know
// are left to the writer, which ignores them.
func TooLongDocumentField(fields map[string]string) string {
	for k, v := range fields {
		if max, ok := documentFieldMaxBytes[k]; ok && len(v) > max {
			return k
		}
	}
	return ""
}

// CreatorsFit reports whether a hand-edited creator list is within bounds.
func CreatorsFit(creators []Creator) bool {
	if len(creators) > MaxCreatorsPerDocument {
		return false
	}
	for _, c := range creators {
		if len(c.Family) > maxCreatorNameBytes || len(c.Given) > maxCreatorNameBytes || len(c.Literal) > maxCreatorNameBytes {
			return false
		}
	}
	return true
}

func UpdateDocumentFields(id string, fields map[string]string) error {
	// Map from request field names to verified SQL column names.
	columnMap := map[string]string{
		"description": "description",
		"authors":     "authors",
		"version":     "version",
		"collection":  "collection",
		"pub_year":    "pub_year",
		"venue":       "venue",
		"doi":         "doi",
		"abstract":    "abstract",
		"publisher":   "publisher",
		"volume":      "volume",
		"number":      "number",
		"pages":       "pages",
		// A web page's address, and when it was read and published. The
		// caller validates and normalises them.
		"source_url":  "source_url",
		"access_date": "access_date",
		"pub_date":    "pub_date",
		// Validated and checked for uniqueness by the caller; a clash with
		// another paper surfaces as IsUniqueViolation.
		"citation_key": "citation_key",
	}

	var setClauses []string
	var args []interface{}
	i := 1
	for k, v := range fields {
		col, ok := columnMap[k]
		if !ok {
			continue
		}
		setClauses = append(setClauses, fmt.Sprintf("%s = $%d", col, i))
		args = append(args, v)
		i++
	}
	if len(setClauses) == 0 {
		return nil
	}

	setClauses = append(setClauses, "updated_at = NOW()")
	args = append(args, id)

	query := fmt.Sprintf("UPDATE documents SET %s WHERE id = $%d", strings.Join(setClauses, ", "), i)
	_, err := DB.Exec(query, args...)
	return err
}

// FillDocumentWork records what a document's first page said about the kind
// of work it is — its item type, issuer, number and publication date — on a
// row that does not already say: each column is written only while empty,
// so neither an import's values nor an owner's edits are replaced.
func FillDocumentWork(id, itemType, publisher, number, pubDate, pubYear string) error {
	_, err := DB.Exec(`
		UPDATE documents SET
		    item_type = CASE WHEN item_type = '' THEN $2 ELSE item_type END,
		    publisher = CASE WHEN COALESCE(publisher, '') = '' THEN $3 ELSE publisher END,
		    number    = CASE WHEN COALESCE(number, '') = '' THEN $4 ELSE number END,
		    pub_date  = CASE WHEN pub_date = '' AND COALESCE(pub_year, '') IN ('', $6) THEN $5 ELSE pub_date END,
		    pub_year  = CASE WHEN COALESCE(pub_year, '') = '' THEN $6 ELSE pub_year END,
		    updated_at = NOW()
		WHERE id = $1 AND deleted_at IS NULL`, id, itemType, publisher, number, pubDate, pubYear)
	return err
}

// UpdateDocumentChunkCount updates only the chunk_count column for a document.
// Used by the re-embed pipeline after Qdrant chunks are rewritten.
func UpdateDocumentChunkCount(id string, n int) error {
	_, err := DB.Exec(
		`UPDATE documents SET chunk_count = $1, updated_at = NOW() WHERE id = $2`,
		n, id,
	)
	return err
}

// ReembedTarget is a minimal projection of a document row used to rebuild its
// Qdrant chunks: enough metadata to repopulate point payloads, plus the blob name.
type ReembedTarget struct {
	ID              string
	FileName        string
	Description     string
	Authors         string
	Version         string
	UserName        string
	UserID          string
	PageCount       int
	IsResearchPaper bool
	Collection      string
	CollectionID    *string
	ContentHash     string
	PDFBlobName     string
}

// ListReembedTargets returns every document that has a PDF in blob storage.
func ListReembedTargets() ([]ReembedTarget, error) {
	rows, err := DB.Query(`
		SELECT id, file_name, description, authors, version, user_name, user_id,
		       page_count, is_research_paper, collection, collection_id,
		       COALESCE(content_hash, ''), COALESCE(pdf_blob_name, '')
		FROM documents
		WHERE deleted_at IS NULL AND COALESCE(pdf_blob_name, '') != ''
		ORDER BY created_at ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ReembedTarget
	for rows.Next() {
		var t ReembedTarget
		if err := rows.Scan(&t.ID, &t.FileName, &t.Description, &t.Authors, &t.Version,
			&t.UserName, &t.UserID, &t.PageCount, &t.IsResearchPaper,
			&t.Collection, &t.CollectionID, &t.ContentHash, &t.PDFBlobName); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func CountDocuments() (int, error) {
	var count int
	err := DB.QueryRow("SELECT COUNT(*) FROM documents WHERE deleted_at IS NULL").Scan(&count)
	return count, err
}

// DocumentPreview holds lightweight metadata for public share previews.
type DocumentPreview struct {
	ID          string `json:"-"` // internal: locates the thumbnail blob; not exposed publicly
	Description string `json:"description"`
	Authors     string `json:"authors"`
	Venue       string `json:"venue"`
	PubYear     string `json:"pub_year"`
	Abstract    string `json:"abstract"`
}

// PreviewDocumentsByCollectionID returns lightweight metadata for the first N
// documents in the collection's subtree.
func PreviewDocumentsByCollectionID(collectionID string, limit int) ([]DocumentPreview, error) {
	collectionIDs, err := CollectionSubtreeIDs(collectionID)
	if err != nil {
		return nil, err
	}
	if len(collectionIDs) == 0 {
		return []DocumentPreview{}, nil
	}

	rows, err := DB.Query(`
		SELECT id, description, authors, venue, pub_year, COALESCE(abstract, '')
		FROM documents
		WHERE deleted_at IS NULL AND (collection_id::text = ANY($1) OR EXISTS (
			SELECT 1 FROM document_collections dc
			WHERE dc.document_id = documents.id AND dc.collection_id::text = ANY($1)
		))
		ORDER BY created_at DESC
		LIMIT $2
	`, pq.Array(collectionIDs), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DocumentPreview
	for rows.Next() {
		var d DocumentPreview
		if err := rows.Scan(&d.ID, &d.Description, &d.Authors, &d.Venue, &d.PubYear, &d.Abstract); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// PreviewDocumentsByIDs returns preview metadata for the given document IDs,
// restricted to documents that belong to collectionID or one of its
// descendants (so a curated preview can never leak another collection's
// papers), and preserving the caller's ID ordering.
func PreviewDocumentsByIDs(collectionID string, ids []string) ([]DocumentPreview, error) {
	if len(ids) == 0 {
		return []DocumentPreview{}, nil
	}
	collectionIDs, err := CollectionSubtreeIDs(collectionID)
	if err != nil {
		return nil, err
	}
	if len(collectionIDs) == 0 {
		return []DocumentPreview{}, nil
	}

	rows, err := DB.Query(`
		SELECT id, description, authors, venue, pub_year, COALESCE(abstract, '')
		FROM documents
		WHERE deleted_at IS NULL AND id::text = ANY($2) AND (collection_id::text = ANY($1) OR EXISTS (
			SELECT 1 FROM document_collections dc
			WHERE dc.document_id = documents.id AND dc.collection_id::text = ANY($1)
		))
	`, pq.Array(collectionIDs), pq.Array(ids))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byID := make(map[string]DocumentPreview)
	for rows.Next() {
		var d DocumentPreview
		if err := rows.Scan(&d.ID, &d.Description, &d.Authors, &d.Venue, &d.PubYear, &d.Abstract); err != nil {
			return nil, err
		}
		byID[d.ID] = d
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]DocumentPreview, 0, len(ids))
	for _, id := range ids {
		if d, ok := byID[id]; ok {
			out = append(out, d)
		}
	}
	return out, nil
}

// CountDocumentsByCollectionID returns the number of documents in a collection
// and everything nested under it — the same set opening the collection shows.
func CountDocumentsByCollectionID(collectionID string) (int, error) {
	ids, err := CollectionSubtreeIDs(collectionID)
	if err != nil {
		return 0, err
	}
	if len(ids) == 0 {
		return 0, nil
	}
	var count int
	err = DB.QueryRow(
		"SELECT COUNT(*) FROM documents WHERE deleted_at IS NULL AND (collection_id::text = ANY($1) OR EXISTS (SELECT 1 FROM document_collections dc WHERE dc.document_id = documents.id AND dc.collection_id::text = ANY($1)))",
		pq.Array(ids)).Scan(&count)
	return count, err
}

// FindDocumentByHashAndUser returns the first document matching the given content hash for a specific user.
func FindDocumentByHashAndUser(hash, userID string) (*Document, error) {
	if hash == "" {
		return nil, nil
	}
	var d Document
	err := DB.QueryRow(`SELECT id, file_name FROM documents WHERE content_hash = $1 AND user_id = $2 AND deleted_at IS NULL LIMIT 1`, hash, userID).Scan(&d.ID, &d.FileName)
	if err != nil {
		if err.Error() == "sql: no rows in result set" {
			return nil, nil
		}
		return nil, err
	}
	return &d, nil
}

// GetDocumentSummary returns the cached summary for a document.
func GetDocumentSummary(id string) (string, error) {
	var summary string
	err := DB.QueryRow(`SELECT summary FROM documents WHERE id = $1`, id).Scan(&summary)
	return summary, err
}

// DocumentOverview is a compact bibliographic + summary record used to enrich
// retrieval and answer-generation context with cross-chunk document signal.
type DocumentOverview struct {
	Description string
	Summary     string
	Authors     string
	Venue       string
	PubYear     string
	Abstract    string
}

// GetDocumentOverviews returns descriptive + bibliographic fields for the given
// doc IDs in a single query. Documents with no descriptive content at all are
// omitted from the result.
func GetDocumentOverviews(ids []string) (map[string]DocumentOverview, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := DB.Query(`
		SELECT id,
		       COALESCE(description, ''),
		       COALESCE(summary, ''),
		       COALESCE(authors, ''),
		       COALESCE(venue, ''),
		       COALESCE(pub_year, ''),
		       COALESCE(abstract, '')
		FROM documents WHERE deleted_at IS NULL AND id = ANY($1)`, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := make(map[string]DocumentOverview, len(ids))
	for rows.Next() {
		var o DocumentOverview
		var id string
		if err := rows.Scan(&id, &o.Description, &o.Summary, &o.Authors, &o.Venue, &o.PubYear, &o.Abstract); err != nil {
			return nil, err
		}
		if o.Description == "" && o.Summary == "" && o.Abstract == "" {
			continue
		}
		result[id] = o
	}
	return result, rows.Err()
}

// SetDocumentSummary caches a generated summary for a document.
func SetDocumentSummary(id, summary string) error {
	_, err := DB.Exec(`UPDATE documents SET summary = $1, updated_at = NOW() WHERE id = $2`, summary, id)
	return err
}

// ListAllLibraryDocumentsWithDOI returns all documents that have a DOI, across all
// users. Unlike ListDocumentsMissingCitationData it does not pre-filter by whether
// citation data is already present; the caller is responsible for skipping docs
// that don't need processing.
func ListAllLibraryDocumentsWithDOI() ([]Document, error) {
	rows, err := DB.Query(`
		SELECT id, doi, user_id, description, citation_count, citations_refreshed_at
		FROM documents
		WHERE deleted_at IS NULL AND doi != ''
		ORDER BY created_at DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var docs []Document
	for rows.Next() {
		var d Document
		if err := rows.Scan(&d.ID, &d.DOI, &d.UserID, &d.Description, &d.CitationCount, &d.CitationsRefreshedAt); err != nil {
			return nil, err
		}
		docs = append(docs, d)
	}
	return docs, rows.Err()
}

// SetDocumentAbstract stores the extracted abstract for a document.
func SetDocumentAbstract(id, abstract string) error {
	_, err := DB.Exec(`UPDATE documents SET abstract = $1, updated_at = NOW() WHERE id = $2`, abstract, id)
	return err
}

// SetDocumentSampleQuestions caches sample questions (JSON array) for a document.
func SetDocumentSampleQuestions(id, questions string) error {
	_, err := DB.Exec(`UPDATE documents SET sample_questions = $1, updated_at = NOW() WHERE id = $2`, questions, id)
	return err
}

// ListCollectionsByUserID returns the distinct non-empty collection names for a user.
func ListCollectionsByUserID(userID string) ([]string, error) {
	cols, err := ListCollectionsByOwnerID(userID)
	if err != nil {
		return nil, err
	}
	return ListCollectionNames(userID, cols)
}

// ListCollectionNames is ListCollectionsByUserID for a caller that has already
// loaded the user's own collections (ListCollectionsByOwnerID), so they are
// not read a second time; /collections needs both.
func ListCollectionNames(userID string, cols []Collection) ([]string, error) {
	// The normalized membership table is the source of truth. Keep the
	// denormalized text as a fallback for rows created during an upgrade.
	rows, err := DB.Query(`
		SELECT DISTINCT c.id::text
		FROM document_collections dc
		JOIN documents d ON d.id = dc.document_id
		JOIN collections c ON c.id = dc.collection_id
		WHERE d.deleted_at IS NULL AND (d.user_id = $1 OR c.owner_id = $1)
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	paths := CollectionPaths(cols)
	seen := make(map[string]bool)
	var out []string
	for _, id := range ids {
		if path := paths[id]; path != "" && !seen[path] {
			out = append(out, path)
			seen[path] = true
		}
	}
	legacy, err := DB.Query(`SELECT DISTINCT collection FROM documents WHERE user_id = $1 AND deleted_at IS NULL AND collection != '' ORDER BY collection`, userID)
	if err != nil {
		return nil, err
	}
	defer legacy.Close()
	for legacy.Next() {
		var path string
		if err := legacy.Scan(&path); err != nil {
			return nil, err
		}
		if !seen[path] {
			out = append(out, path)
			seen[path] = true
		}
	}
	if err := legacy.Err(); err != nil {
		return nil, err
	}
	sort.Strings(out)
	return out, nil
}

// ListDistinctUserIDs returns all distinct user IDs that own at least one document.
func ListDistinctUserIDs() ([]string, error) {
	rows, err := DB.Query(`SELECT DISTINCT user_id FROM documents WHERE user_id != '' AND deleted_at IS NULL ORDER BY user_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// GetSampleQuestionsByCollections returns sample questions for a user, optionally filtered by
// collection names. When collections is nil or empty, questions from all documents are returned.
func GetSampleQuestionsByCollections(userID string, collections []string) ([]string, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if len(collections) == 0 {
		rows, err = DB.Query(`SELECT sample_questions FROM documents d
			WHERE d.user_id = $1 AND d.deleted_at IS NULL AND d.sample_questions != ''
			  AND NOT EXISTS (SELECT 1 FROM document_collections dc JOIN collections c ON c.id = dc.collection_id
			                  WHERE dc.document_id = d.id AND c.archived_at IS NOT NULL)
			ORDER BY d.created_at DESC, d.id`, userID)
	} else {
		// A collection's questions include those of the collections nested
		// inside it: the chat is scoped to the same subtree, so the prompts it
		// offers have to come from the same papers.
		query := `SELECT sample_questions FROM documents d
			WHERE d.user_id = $1 AND d.deleted_at IS NULL AND d.sample_questions != ''
			  AND NOT EXISTS (SELECT 1 FROM document_collections dc JOIN collections c ON c.id = dc.collection_id
			                  WHERE dc.document_id = d.id AND c.archived_at IS NOT NULL)
			  AND ` + InCollectionSubtreeByPath("collection", "$2") + `
			ORDER BY d.created_at DESC, d.id`
		rows, err = DB.Query(query, userID, pq.Array(collections))
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var perDoc [][]string
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		// Parse JSON array of strings
		var questions []string
		if err := json.Unmarshal([]byte(raw), &questions); err != nil {
			continue
		}
		perDoc = append(perDoc, questions)
	}
	return interleaveQuestions(perDoc), rows.Err()
}

// interleaveQuestions lists one question from each paper before a second
// from any. Each paper's questions are about that paper, so taken in order
// the first few suggestions were all one paper's (three about batch
// normalization); taken in turn, they span the library, newest papers first.
func interleaveQuestions(perDoc [][]string) []string {
	var all []string
	for round := 0; ; round++ {
		added := false
		for _, questions := range perDoc {
			if round < len(questions) {
				all = append(all, questions[round])
				added = true
			}
		}
		if !added {
			return all
		}
	}
}

// SetDocumentDblpRec updates the dblp_rec for a document.
func SetDocumentDblpRec(id, rec string) error {
	_, err := DB.Exec(`UPDATE documents SET dblp_rec = $1, dblp_checked_at = NOW(), updated_at = NOW() WHERE id = $2`, rec, id)
	return err
}

// BibtexMeta holds parsed bibtex metadata for a document.
type BibtexMeta struct {
	Title     string // canonical title from the bibtex entry
	Venue     string
	VenueType string // "journal" or "conference"
	PubYear   string
	Pages     string
	Volume    string
	Number    string
	Publisher string
	DOI       string
	BibtexURL string
}

// SetDocumentBibtexMeta updates the bibtex metadata columns for a document,
// including the raw bibtex string.
func SetDocumentBibtexMeta(id string, m BibtexMeta, rawBibtex string) error {
	_, err := DB.Exec(`UPDATE documents SET
		venue = $1, venue_type = $2, pub_year = $3, pages = $4,
		volume = $5, number = $6, publisher = $7, doi = $8, bibtex_url = $9,
		raw_bibtex = $10, updated_at = NOW()
		WHERE id = $11`,
		m.Venue, m.VenueType, m.PubYear, m.Pages,
		m.Volume, m.Number, m.Publisher, m.DOI, m.BibtexURL, rawBibtex, id)
	return err
}

// SetDocumentDOI updates just the DOI column for a document.
func SetDocumentDOI(id, doi string) error {
	_, err := DB.Exec(`UPDATE documents SET doi = $1, updated_at = NOW() WHERE id = $2`, doi, id)
	return err
}

// ListDistinctVenuesByUserID returns distinct non-empty venue names for a user.
func ListDistinctVenuesByUserID(userID string) ([]string, error) {
	rows, err := DB.Query(`SELECT DISTINCT venue FROM documents WHERE user_id = $1 AND deleted_at IS NULL AND venue != '' ORDER BY venue`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var venues []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		venues = append(venues, v)
	}
	return venues, rows.Err()
}

// ListDistinctYearsByUserID returns distinct non-empty publication years for a user.
func ListDistinctYearsByUserID(userID string) ([]string, error) {
	rows, err := DB.Query(`SELECT DISTINCT pub_year FROM documents WHERE user_id = $1 AND deleted_at IS NULL AND pub_year != '' ORDER BY pub_year DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var years []string
	for rows.Next() {
		var y string
		if err := rows.Scan(&y); err != nil {
			return nil, err
		}
		years = append(years, y)
	}
	return years, rows.Err()
}

// SetDocumentCitationCount stores the incoming-citation count fetched from
// OpenCitations/OpenAlex. A count of 0 is a valid, authoritative result (the
// source reported the paper has no incoming citations), so it is stored like
// any other value rather than treated as a miss.
//
// The stored count is never set below the number of citing papers cached for
// the document (see raiseCitationCountSQL): the detail pane shows the larger
// of the two, and the library column has to agree with it.
func SetDocumentCitationCount(id string, count int) error {
	_, err := DB.Exec(`
		UPDATE documents
		SET citation_count = GREATEST($1, (SELECT COUNT(*)::int FROM citing_papers WHERE document_id = $2)),
		    citation_count_fetched_at = NOW(), updated_at = NOW()
		WHERE id = $2
	`, count, id)
	return err
}

// MarkCitationsRefreshed stamps citations_refreshed_at with the current time,
// recording that a citation-metadata refresh attempt completed for the document.
// Drives the per-paper 24h refresh throttle.
func MarkCitationsRefreshed(id string) error {
	_, err := DB.Exec(`UPDATE documents SET citations_refreshed_at = NOW(), updated_at = NOW() WHERE id = $1`, id)
	return err
}

// ListDocumentsWithDOIByUserID returns documents owned by the given user that
// have a non-empty DOI and have not yet had their citation data fetched from
// the citation sources (citation_count_fetched_at IS NULL).
func ListDocumentsWithDOIByUserID(userID string) ([]Document, error) {
	rows, err := DB.Query(`
		SELECT id, doi FROM documents
		WHERE user_id = $1 AND deleted_at IS NULL AND doi != '' AND citation_count_fetched_at IS NULL
		ORDER BY created_at DESC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var docs []Document
	for rows.Next() {
		var d Document
		if err := rows.Scan(&d.ID, &d.DOI); err != nil {
			return nil, err
		}
		docs = append(docs, d)
	}
	return docs, rows.Err()
}

// ListAccessibleDocsWithoutCitingPapers returns documents the user can access,
// as owner or as a shared-collection member, that have a DOI but no cached
// citing-paper rows yet, capped at limit (newest first). It powers the
// discovery backfill: shared-collection documents are owned by another user, so
// the per-user citation job (ListDocumentsWithDOIByUserID) never processes them
// for a collaborator. This picks up those gaps so citing papers, and with them
// discoveries, populate for members of a shared collection too.
func ListAccessibleDocsWithoutCitingPapers(userID string, limit int) ([]Document, error) {
	rows, err := DB.Query(`
		SELECT d.id, d.doi FROM documents d
		WHERE d.deleted_at IS NULL
		  AND (d.user_id = $1 OR d.collection_id IN `+memberCollectionIDs+` OR EXISTS (SELECT 1 FROM document_collections dc WHERE dc.document_id = d.id AND dc.collection_id IN `+memberCollectionIDs+`))
		  AND d.doi != ''
		  AND NOT EXISTS (SELECT 1 FROM citing_papers cp WHERE cp.document_id = d.id)
		ORDER BY d.created_at DESC
		LIMIT $2
	`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var docs []Document
	for rows.Next() {
		var d Document
		if err := rows.Scan(&d.ID, &d.DOI); err != nil {
			return nil, err
		}
		docs = append(docs, d)
	}
	return docs, rows.Err()
}

// MetadataStats holds aggregate coverage counts across all research papers, in
// the three groups the backfill pass works on: bibliographic metadata, outgoing
// references, and cited-by data.
//
// The bibliographic counts partition every research paper. The reference and
// cited-by counts each partition only the papers with a DOI (WithDOI), because
// a paper without one cannot be looked up in either index — counting those as
// "no references" would report a paper as unenriched when nothing could enrich
// it, and the NoDOI slice already says so.
type MetadataStats struct {
	Total              int `json:"total"`
	NoDOI              int `json:"no_doi"`
	IncompleteMetadata int `json:"incomplete_metadata"`
	CompleteMetadata   int `json:"complete_metadata"`

	// WithDOI is the denominator of both groups below: NoDOI + WithDOI == Total.
	WithDOI int `json:"with_doi"`

	// Reference coverage. MinReferences is the bar Sparse falls short of, sent
	// with the counts so the dashboard names the same number the pass uses.
	ReferencesMissing  int `json:"references_missing"`  // no references stored at all
	ReferencesSparse   int `json:"references_sparse"`   // some, but under MinReferences
	ReferencesComplete int `json:"references_complete"` // at or above MinReferences
	MinReferences      int `json:"min_references"`

	// Cited-by coverage. Partial is a count with no cached citer list, which is
	// what a run that fetched the count and then failed on the list leaves.
	// Complete includes papers whose count came back as 0: nobody citing a
	// paper is an answer, not a gap.
	CitedByMissing  int `json:"cited_by_missing"`
	CitedByPartial  int `json:"cited_by_partial"`
	CitedByComplete int `json:"cited_by_complete"`
}

// GetMetadataStats returns aggregate metadata coverage statistics across all
// research papers in the system.
//
// The per-paper reference count and citer-list existence are projected in a
// sub-select rather than computed inside the aggregates, so each is evaluated
// once per paper and the FILTER clauses stay plain boolean tests.
func GetMetadataStats() (MetadataStats, error) {
	s := MetadataStats{MinReferences: MinReferencesForComplete}
	err := DB.QueryRow(`
		SELECT
			COUNT(*) AS total,
			COUNT(*) FILTER (WHERE doi = '') AS no_doi,
			COUNT(*) FILTER (WHERE doi != '' AND NOT has_record) AS incomplete_metadata,
			COUNT(*) FILTER (WHERE doi != '' AND has_record) AS complete_metadata,
			COUNT(*) FILTER (WHERE doi != '') AS with_doi,
			COUNT(*) FILTER (WHERE doi != '' AND ref_count = 0) AS references_missing,
			COUNT(*) FILTER (WHERE doi != '' AND ref_count > 0 AND ref_count < $1) AS references_sparse,
			COUNT(*) FILTER (WHERE doi != '' AND ref_count >= $1) AS references_complete,
			COUNT(*) FILTER (WHERE doi != '' AND (citation_count IS NULL OR citation_count_fetched_at IS NULL)) AS cited_by_missing,
			COUNT(*) FILTER (WHERE doi != '' AND citation_count IS NOT NULL AND citation_count_fetched_at IS NOT NULL
				AND citation_count > 0 AND NOT has_citing) AS cited_by_partial,
			COUNT(*) FILTER (WHERE doi != '' AND citation_count IS NOT NULL AND citation_count_fetched_at IS NOT NULL
				AND (citation_count = 0 OR has_citing)) AS cited_by_complete
		FROM (
			SELECT
				COALESCE(d.doi, '') AS doi,
				`+strings.ReplaceAll(HasRecordSQL, "raw_", "d.raw_")+` AS has_record,
				d.citation_count,
				d.citation_count_fetched_at,
				(SELECT COUNT(*) FROM document_citations c WHERE c.document_id = d.id) AS ref_count,
				EXISTS(SELECT 1 FROM citing_papers p WHERE p.document_id = d.id) AS has_citing
			FROM documents d
			WHERE d.is_research_paper = TRUE AND d.deleted_at IS NULL
		) papers
	`, MinReferencesForComplete).Scan(
		&s.Total, &s.NoDOI, &s.IncompleteMetadata, &s.CompleteMetadata, &s.WithDOI,
		&s.ReferencesMissing, &s.ReferencesSparse, &s.ReferencesComplete,
		&s.CitedByMissing, &s.CitedByPartial, &s.CitedByComplete)
	return s, err
}

// citationColumns are the fields bibgen needs to render a citation. Kept
// separate from the full document projection so bibliography export does not
// pull summaries and sample questions across the wire.
const citationColumns = `id, file_name, description, authors, venue, venue_type,
	pub_year, pages, volume, number, publisher, doi, abstract, raw_bibtex,
	COALESCE(source_url, ''), collection, COALESCE(user_id, ''), citation_key, raw_csl,
	item_type, access_date, pub_date, version, csl_fields`

func scanCitationRows(rows *sql.Rows) ([]Document, error) {
	defer rows.Close()
	var docs []Document
	for rows.Next() {
		var d Document
		var workFields []byte
		if err := rows.Scan(&d.ID, &d.FileName, &d.Description, &d.Authors, &d.Venue,
			&d.VenueType, &d.PubYear, &d.Pages, &d.Volume, &d.Number, &d.Publisher,
			&d.DOI, &d.Abstract, &d.RawBibtex, &d.SourceURL, &d.Collection, &d.UserID,
			&d.CitationKey, &d.RawCSL, &d.ItemType, &d.AccessDate, &d.PubDate,
			&d.Version, &workFields); err != nil {
			return nil, err
		}
		d.WorkFields = decodeWorkFields(workFields)
		docs = append(docs, d)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	AttachCreators(docs)
	return docs, nil
}

// ListDocumentsForCitationByUser returns every document the user owns, with the
// fields needed to render a bibliography, including documents that never
// matched an upstream record, so nothing is silently missing from an export.
func ListDocumentsForCitationByUser(userID string) ([]Document, error) {
	rows, err := DB.Query(`SELECT `+citationColumns+`
		FROM documents WHERE user_id = $1 AND deleted_at IS NULL ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	return scanCitationRows(rows)
}

// ListDocumentsForCitationByIDs is the same, for a hand-picked set of the
// user's own documents (a selection in the library). Ids the user does not
// own, or that are in the trash, are left out rather than refused.
func ListDocumentsForCitationByIDs(userID string, ids []string) ([]Document, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := DB.Query(`SELECT `+citationColumns+`
		FROM documents WHERE user_id = $1 AND deleted_at IS NULL AND id::text = ANY($2)
		ORDER BY created_at DESC`, userID, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	return scanCitationRows(rows)
}

// ListDocumentsForCitationByTag is the same, for the user's papers carrying
// one of their tags, wherever those papers are filed.
func ListDocumentsForCitationByTag(userID, tagID string) ([]Document, error) {
	rows, err := DB.Query(`SELECT `+citationColumns+`
		FROM documents
		WHERE user_id = $1 AND deleted_at IS NULL
		  AND id IN (SELECT dt.document_id FROM document_tags dt
		             JOIN tags t ON t.id = dt.tag_id
		             WHERE t.id::text = $2 AND t.user_id = $1)
		ORDER BY created_at DESC`, userID, tagID)
	if err != nil {
		return nil, err
	}
	return scanCitationRows(rows)
}

// ListDocumentsForCitationByCollection is the same, scoped to one collection
// name. The empty string selects the user's uncategorized documents.
func ListDocumentsForCitationByCollection(userID, collection string) ([]Document, error) {
	rows, err := DB.Query(`SELECT `+citationColumns+`
		FROM documents WHERE user_id = $1 AND deleted_at IS NULL AND collection = $2 ORDER BY created_at DESC`,
		userID, collection)
	if err != nil {
		return nil, err
	}
	return scanCitationRows(rows)
}

// ListDocumentsForCitationBySubtree returns the citable documents of a
// collection and of every collection nested under it, which is what a
// bibliography of a parent collection means.
func ListDocumentsForCitationBySubtree(userID, collectionID string) ([]Document, error) {
	ids, err := CollectionSubtreeIDs(collectionID)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := DB.Query(`SELECT `+citationColumns+`
		FROM documents
		WHERE user_id = $1 AND deleted_at IS NULL AND EXISTS (
			SELECT 1 FROM document_collections dc
			WHERE dc.document_id = documents.id AND dc.collection_id::text = ANY($2)
		)
		ORDER BY created_at DESC`, userID, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	return scanCitationRows(rows)
}

// SetPossibleDuplicate records that a document looks like a duplicate of
// another one the same user owns. Advisory: the document itself is untouched.
func SetPossibleDuplicate(docID, ofDocID, signal string) error {
	_, err := DB.Exec(
		`UPDATE documents SET possible_duplicate_of = $1, possible_duplicate_signal = $2 WHERE id = $3`,
		ofDocID, signal, docID)
	return err
}

// ClearPossibleDuplicate dismisses the duplicate flag on a document, scoped to
// its owner so one user cannot clear another's flag.
func ClearPossibleDuplicate(docID, userID string) error {
	_, err := DB.Exec(
		`UPDATE documents SET possible_duplicate_of = NULL, possible_duplicate_signal = '' WHERE id = $1 AND user_id = $2`,
		docID, userID)
	return err
}

// LibraryVersion is a cheap fingerprint of a user's document list: how many
// documents they can see, and when one of them last changed.
//
// The library polls this for collaborators' uploads: it costs one indexed
// aggregate, and the full list is only re-fetched when the fingerprint moves.
type LibraryVersion struct {
	Count     int    `json:"count"`
	UpdatedAt string `json:"updated_at"`
}

// GetLibraryVersion returns the fingerprint for everything ListDocumentsByUserID
// would return. Both select through ownLibraryDocIDs so they cannot drift
// apart.
func GetLibraryVersion(userID string) (LibraryVersion, error) {
	var v LibraryVersion
	err := DB.QueryRow(`
		SELECT COUNT(*), COALESCE(MAX(updated_at)::text, '')
		FROM documents
		WHERE deleted_at IS NULL AND import_state <> 'writing' AND id IN `+ownLibraryDocIDs+`
	`, userID).Scan(&v.Count, &v.UpdatedAt)
	return v, err
}

// missingMetadataWhere selects the research papers the DBLP backfill pass
// works on: the ones whose bibliographic metadata never landed, and the ones
// carrying a @misc entry, which is the same thing wearing a hat.
//
// raw_bibtex is the signal rather than doi, because raw_bibtex is what the
// DBLP path writes — a paper can carry a DOI scraped off its first page and
// still have no venue, year or pages.
//
// @misc is what a .bib import falls back to for an entry it could not type,
// and what this app exports for a paper that never matched anything upstream.
// It is a placeholder rather than a description of the work, so a DBLP record
// for the same paper is strictly better and replaces it. Every other entry
// type is a real claim about what the work is and is left alone. The pattern
// requires the brace so it does not also catch @miscellany, and rag's
// IsPlaceholderBibtex applies the same rule in Go.
//
// A title is required either way: the index is searched by title, so a paper
// without one has nothing to match on.
const missingMetadataWhere = `
	deleted_at IS NULL
	AND is_research_paper = TRUE
	AND (raw_bibtex IS NULL OR raw_bibtex = '' OR raw_bibtex ~* '^\s*@misc\s*\{')
	AND description != ''`

// noRecordWhere selects the research papers whose citation has nothing upstream
// behind it: neither a typed BibTeX entry (from DBLP or an import) nor a cached
// Crossref record. This, not missingMetadataWhere, is what "missing metadata"
// means on the dashboard: a paper outside DBLP's coverage with a Crossref record
// for its DOI cites as a complete journal article.
//
// raw_csl '{}' is the marker of a DOI Crossref does not know, so it does not
// count as a record.
const noRecordWhere = `
	deleted_at IS NULL
	AND is_research_paper = TRUE
	AND (raw_bibtex IS NULL OR raw_bibtex = '' OR raw_bibtex ~* '^\s*@misc\s*\{')
	AND COALESCE(raw_csl, '') IN ('', '{}')`

// HasRecordSQL is the per-row form of the opposite test, for aggregates.
const HasRecordSQL = `((COALESCE(raw_bibtex, '') <> '' AND raw_bibtex !~* '^\s*@misc\s*\{')
	OR COALESCE(raw_csl, '') NOT IN ('', '{}'))`

// titleLookupWhere selects the research papers a title search could give a
// DOI: no DOI, a title to search with, and no search that got an answer in the
// last titleLookupRetryDays. The retry window lets a paper indexed upstream
// since, or whose title was corrected, be found later without re-asking for
// the whole library on every run.
//
// A paper matched to a DBLP record, or carrying a typed BibTeX entry from an
// import, is never searched: that record is authoritative, and many of them
// rightly have no DOI (USENIX, for one, registers none). A title search for
// such a paper finds the arXiv preprint, whose DOI then turns every styled
// citation into a preprint citation while the BibTeX still names the venue.
const titleLookupWhere = `
	deleted_at IS NULL
	AND is_research_paper = TRUE
	AND COALESCE(doi, '') = ''
	AND COALESCE(description, '') <> ''
	AND COALESCE(dblp_rec, '') = ''
	AND (raw_bibtex IS NULL OR raw_bibtex = '' OR raw_bibtex ~* '^\s*@misc\s*\{')
	AND (doi_lookup_at IS NULL OR doi_lookup_at < NOW() - make_interval(days => ` + titleLookupRetryDays + `))`

// titleLookupRetryDays is how long a title search that found nothing stands
// before the backfill asks again.
const titleLookupRetryDays = "30"

// ListResearchPapersForTitleLookup returns the papers titleLookupWhere selects,
// newest first, with their creators attached so the search can use exact
// surnames.
func ListResearchPapersForTitleLookup() ([]Document, error) {
	rows, err := DB.Query(`SELECT id FROM documents WHERE ` + titleLookupWhere + ` ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	docs := make([]Document, 0, len(ids))
	for _, id := range ids {
		d, err := GetDocument(id)
		if err != nil {
			continue // deleted meanwhile
		}
		docs = append(docs, *d)
	}
	return docs, nil
}

// CountResearchPapersForTitleLookup is the size of
// ListResearchPapersForTitleLookup.
func CountResearchPapersForTitleLookup() (int, error) {
	var n int
	err := DB.QueryRow(`SELECT COUNT(*) FROM documents WHERE ` + titleLookupWhere).Scan(&n)
	return n, err
}

// MarkDOILookup records that a title search for the document got an answer.
func MarkDOILookup(id string) error {
	_, err := DB.Exec(`UPDATE documents SET doi_lookup_at = NOW() WHERE id = $1`, id)
	return err
}

// ListResearchPapersMissingMetadata returns every research paper whose
// bibliographic metadata is missing or is a @misc placeholder, newest first,
// with the fields the DBLP recheck needs: the title and authors it searches
// on, the dblp_rec of an earlier match whose bibtex never got stored, and the
// existing entry, whose cite key is carried over when one replaces it.
func ListResearchPapersMissingMetadata() ([]Document, error) {
	rows, err := DB.Query(`
		SELECT id, user_id, description, authors, dblp_rec, COALESCE(raw_bibtex, '')
		FROM documents
		WHERE ` + missingMetadataWhere + `
		ORDER BY created_at DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var docs []Document
	for rows.Next() {
		var d Document
		if err := rows.Scan(&d.ID, &d.UserID, &d.Description, &d.Authors, &d.DblpRec, &d.RawBibtex); err != nil {
			return nil, err
		}
		docs = append(docs, d)
	}
	return docs, rows.Err()
}

// CountResearchPapersMissingMetadata counts the same set without loading it,
// so the admin dashboard can show how much work a backfill run would do
// before anyone triggers one.
func CountResearchPapersMissingMetadata() (int, error) {
	var n int
	err := DB.QueryRow(`SELECT COUNT(*) FROM documents WHERE ` + missingMetadataWhere).Scan(&n)
	return n, err
}

// MarkDblpChecked records that a document was looked up in the DBLP index
// without changing its dblp_rec. The backfill pass calls it for the papers it
// found no match for, so a recheck that came up empty is still visible as a
// check that happened.
func MarkDblpChecked(id string) error {
	_, err := DB.Exec(`UPDATE documents SET dblp_checked_at = NOW() WHERE id = $1`, id)
	return err
}

// MinReferencesForComplete is the number of stored references below which a
// paper's bibliography is treated as incomplete rather than short.
//
// A reference list this thin is almost always an artefact of how the rows were
// collected — a fetch that ran while one index was unreachable, an ingestion
// that predates a source being queried at all, or a DOI that only one of the
// two indexes had indexed at the time — rather than a paper that really cites
// four works. Re-asking both sources for these papers is cheap and usually
// turns up the rest of the bibliography; papers already above the line are left
// alone, because there the cost is real and the upside small.
const MinReferencesForComplete = 5

// sparseReferencesWhere selects the research papers whose stored bibliography
// is below MinReferencesForComplete, including the ones with no references at
// all. A DOI is required because that is the only key the reference indexes are
// searched by — a paper without one cannot be looked up, so listing it would
// only ever produce a skip.
//
// The threshold is a parameter rather than an inlined constant so the list and
// the count cannot drift apart, and so a caller can ask what a different bar
// would select.
const sparseReferencesWhere = `
	deleted_at IS NULL
	AND is_research_paper = TRUE
	AND doi != ''
	AND (SELECT COUNT(*) FROM document_citations c WHERE c.document_id = documents.id) < $1`

// ListResearchPapersWithSparseReferences returns every research paper with a
// DOI that has fewer than minRefs stored references, newest first, with the
// fields a reference fetch needs.
func ListResearchPapersWithSparseReferences(minRefs int) ([]Document, error) {
	rows, err := DB.Query(`
		SELECT id, user_id, doi, description
		FROM documents
		WHERE `+sparseReferencesWhere+`
		ORDER BY created_at DESC
	`, minRefs)
	if err != nil {
		return nil, err
	}
	return scanCitationCandidates(rows)
}

// CountResearchPapersWithSparseReferences counts the same set without loading
// it, so the dashboard can show how much work the reference stage would do
// before anyone starts a run.
func CountResearchPapersWithSparseReferences(minRefs int) (int, error) {
	var n int
	err := DB.QueryRow(`SELECT COUNT(*) FROM documents WHERE `+sparseReferencesWhere, minRefs).Scan(&n)
	return n, err
}

// missingCitedByWhere selects the research papers whose cited-by data is
// missing or half-there:
//
//   - the count was never fetched (citation_count / citation_count_fetched_at
//     unset) — nothing is known about who cites the paper; and
//   - the count says the paper is cited but no citing papers are cached, which
//     is the state a run that fetched the count and then failed on the list
//     leaves behind. The discovery feed reads the cached list, so a count
//     without one is a paper the feed cannot see.
//
// A paper whose count came back as 0 is complete, not missing: nobody citing it
// is a real answer. As with references, a DOI is required — it is the key both
// indexes are asked by.
const missingCitedByWhere = `
	deleted_at IS NULL
	AND is_research_paper = TRUE
	AND doi != ''
	AND (
		citation_count IS NULL
		OR citation_count_fetched_at IS NULL
		OR (citation_count > 0 AND NOT EXISTS (
			SELECT 1 FROM citing_papers p WHERE p.document_id = documents.id))
	)`

// ListResearchPapersMissingCitedBy returns every research paper with a DOI
// whose cited-by count or citing-papers list is missing, newest first.
func ListResearchPapersMissingCitedBy() ([]Document, error) {
	rows, err := DB.Query(`
		SELECT id, user_id, doi, description
		FROM documents
		WHERE ` + missingCitedByWhere + `
		ORDER BY created_at DESC
	`)
	if err != nil {
		return nil, err
	}
	return scanCitationCandidates(rows)
}

// CountResearchPapersMissingCitedBy counts the same set without loading it.
func CountResearchPapersMissingCitedBy() (int, error) {
	var n int
	err := DB.QueryRow(`SELECT COUNT(*) FROM documents WHERE ` + missingCitedByWhere).Scan(&n)
	return n, err
}

// scanCitationCandidates reads the projection the two citation-stage queries
// share: the document, its owner (whose integration opt-outs decide which
// sources may be asked), the DOI to look up and the title for logging.
func scanCitationCandidates(rows *sql.Rows) ([]Document, error) {
	defer rows.Close()
	var docs []Document
	for rows.Next() {
		var d Document
		if err := rows.Scan(&d.ID, &d.UserID, &d.DOI, &d.Description); err != nil {
			return nil, err
		}
		docs = append(docs, d)
	}
	return docs, rows.Err()
}

// CountCitationsByDocID returns how many outgoing references are stored for a
// document. The reference stage uses it to report how many papers its fetches
// actually carried over MinReferencesForComplete, as opposed to merely
// touching.
func CountCitationsByDocID(docID string) (int, error) {
	var n int
	err := DB.QueryRow(`SELECT COUNT(*) FROM document_citations WHERE document_id = $1`, docID).Scan(&n)
	return n, err
}

// OwnedDocumentTitles returns, for each of ids that is a live (not trashed)
// document owned by userID, its display title: the description when one has
// been extracted, else the file name. An id that is missing, trashed or owned
// by someone else is absent from the result.
func OwnedDocumentTitles(userID string, ids []string) (map[string]string, error) {
	out := make(map[string]string, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	placeholders := make([]string, len(ids))
	args := make([]interface{}, 0, len(ids)+1)
	args = append(args, userID)
	for i, id := range ids {
		placeholders[i] = fmt.Sprintf("$%d", i+2)
		args = append(args, id)
	}
	query := fmt.Sprintf(`
		SELECT id, COALESCE(NULLIF(description, ''), file_name)
		FROM documents
		WHERE user_id = $1 AND deleted_at IS NULL AND id IN (%s)
	`, strings.Join(placeholders, ","))
	rows, err := DB.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, title string
		if err := rows.Scan(&id, &title); err != nil {
			return nil, err
		}
		out[id] = title
	}
	return out, rows.Err()
}

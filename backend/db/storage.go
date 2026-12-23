package db

import (
	"database/sql"
	"fmt"
	"os"
	"strconv"
	"sync"

	"github.com/lib/pq"
)

// DefaultStorageLimitBytes is how much one account may keep: 1 GiB.
//
// The limit is on stored bytes, not on paper count, because that is what a
// library actually costs to host — a scanned proceedings volume is worth fifty
// preprints — and it is the number an operator can reason about when sizing
// storage. It counts the PDFs, a fixed allowance for every paper's record
// (DocumentRecordBytes), and what the account keeps in the database: notes,
// conversations and highlights (see UserStorage).
const DefaultStorageLimitBytes int64 = 1 << 30

// DocumentRecordBytes is what every document row costs against the storage
// limit on top of its PDF, live or in the trash, with a PDF or without: its
// metadata, text chunks, embeddings and citation data, which live in the
// database and the vector index rather than in the PDF's bytes. A rough
// average, not a measurement: it makes a library of reference-only rows
// (a .bib import) cost what it occupies, instead of nothing.
const DocumentRecordBytes int64 = 16 << 10

// dataRowOverheadBytes is what each note, conversation and highlight row
// costs on top of its text, so that many empty rows are not free.
const dataRowOverheadBytes int64 = 256

// StorageLimitEnv overrides DefaultStorageLimitBytes, in bytes. A deployment
// with room to spare raises it; one on a small volume lowers it. Nonsense and
// negative values fall back to the default rather than turning into a limit of
// zero, which would lock every account out of uploading.
const StorageLimitEnv = "USER_STORAGE_LIMIT_BYTES"

// DefaultMaxDocuments is how many documents one account may keep, live and
// in the trash together. Bytes bound what a library costs; this bounds the
// rows, which a library of tiny references could otherwise multiply.
const DefaultMaxDocuments = 20_000

// MaxDocumentsEnv overrides DefaultMaxDocuments. Like StorageLimitEnv, a
// value that is not a positive integer falls back to the default.
const MaxDocumentsEnv = "USER_MAX_DOCUMENTS"

// DefaultMaxImportEntries is how many entries one import may bring in: a
// .bib, RIS or CSL-JSON file, a Zotero export. A larger library is imported
// in parts.
const DefaultMaxImportEntries = 10_000

// MaxImportEntriesEnv overrides DefaultMaxImportEntries.
const MaxImportEntriesEnv = "IMPORT_MAX_ENTRIES"

// SingleUserID is the account key of a single-user (password) install's one
// user. Its library is its operator's own disk, so it has no storage limit
// unless StorageLimitEnv sets one, and no document or import cap unless
// MaxDocumentsEnv or MaxImportEntriesEnv set those.
const SingleUserID = "owner"

// StorageLimitBytes is the per-user limit this deployment enforces.
func StorageLimitBytes() int64 {
	return positiveEnv(StorageLimitEnv, DefaultStorageLimitBytes)
}

// positiveEnv reads a positive integer from name, else def.
func positiveEnv(name string, def int64) int64 {
	raw := os.Getenv(name)
	if raw == "" {
		return def
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n <= 0 {
		return def
	}
	return n
}

// defaultStorageLimitFor is the limit for an account without an override:
// StorageLimitBytes, except that the single user has none (0) unless
// StorageLimitEnv is set.
func defaultStorageLimitFor(userID string) int64 {
	if userID == SingleUserID && os.Getenv(StorageLimitEnv) == "" {
		return 0
	}
	return StorageLimitBytes()
}

// MaxDocumentsFor is how many documents userID may keep (live and trashed),
// 0 for no cap: the single user has none unless MaxDocumentsEnv is set.
func MaxDocumentsFor(userID string) int {
	if userID == SingleUserID && os.Getenv(MaxDocumentsEnv) == "" {
		return 0
	}
	return int(positiveEnv(MaxDocumentsEnv, DefaultMaxDocuments))
}

// MaxImportEntriesFor is how many entries one import by userID may bring in,
// 0 for no cap: the single user has none unless MaxImportEntriesEnv is set.
func MaxImportEntriesFor(userID string) int {
	if userID == SingleUserID && os.Getenv(MaxImportEntriesEnv) == "" {
		return 0
	}
	return int(positiveEnv(MaxImportEntriesEnv, DefaultMaxImportEntries))
}

// ImportTooLargeError refuses an import with more entries than
// MaxImportEntriesFor allows.
type ImportTooLargeError struct {
	Entries, Limit int
}

func (e *ImportTooLargeError) Error() string {
	return fmt.Sprintf("this file has %s entries; one import can bring in at most %s, so split it and import the parts one at a time",
		formatCount(e.Entries), formatCount(e.Limit))
}

// CheckImportEntries returns an *ImportTooLargeError when an import of n
// entries is over userID's cap.
func CheckImportEntries(userID string, n int) error {
	if limit := MaxImportEntriesFor(userID); limit > 0 && n > limit {
		return &ImportTooLargeError{Entries: n, Limit: limit}
	}
	return nil
}

// UserStorage is one account's footprint against the limit, broken down by
// where the bytes are sitting. The breakdown is what makes the number
// actionable: "you are full" is only useful next to "and 300 MB of it is in
// the trash".
type UserStorage struct {
	// UsedBytes is Library + Trash + Pending + Data.
	UsedBytes int64 `json:"used_bytes"`
	// LibraryBytes is the live library — everything not in the trash: the
	// PDFs, and DocumentRecordBytes for every paper.
	LibraryBytes int64 `json:"library_bytes"`
	// TrashBytes is deleted papers still inside the retention window, PDFs
	// and records. They count: the PDF is untouched until the reaper takes
	// it, which is exactly what makes it restorable.
	TrashBytes int64 `json:"trash_bytes"`
	// PendingBytes is uploads staged but not yet confirmed, and imports in
	// flight (storage reservations).
	PendingBytes int64 `json:"pending_bytes"`
	// DataBytes is what the account keeps in the database besides its
	// papers' records: the notes on its papers, its conversations and its
	// highlights.
	DataBytes int64 `json:"data_bytes"`
	// RecordsBytes is the part of Library and Trash that is the per-paper
	// allowance (DocumentRecordBytes each), shown so the meter can say so.
	RecordsBytes int64 `json:"records_bytes"`
	// RecordBytesPerDocument is DocumentRecordBytes, for the meter's text.
	RecordBytesPerDocument int64 `json:"record_bytes_per_document"`
	// LimitBytes is the per-user limit in force; 0 means none.
	LimitBytes int64 `json:"limit_bytes"`
	// RemainingBytes is what is left, never negative.
	RemainingBytes int64 `json:"remaining_bytes"`
	// DocumentCount is how many live papers the used bytes belong to.
	DocumentCount int `json:"document_count"`
	// TrashDocumentCount is how many papers are in the trash.
	TrashDocumentCount int `json:"trash_document_count"`
	// PendingDocumentCount is how many papers imports in flight will add.
	PendingDocumentCount int `json:"pending_document_count"`
	// DocumentLimit is how many papers the account may keep, live, trashed
	// and in flight together; 0 means no cap.
	DocumentLimit int `json:"document_limit"`
	// PercentUsed is Used/Limit as a percentage, and may exceed 100: a limit
	// lowered under an existing library puts an account over it without
	// anything having been uploaded.
	PercentUsed float64 `json:"percent_used"`
}

// StoredDocuments is what the document cap counts: live, trashed and in
// flight.
func (s *UserStorage) StoredDocuments() int {
	return s.DocumentCount + s.TrashDocumentCount + s.PendingDocumentCount
}

// finish fills in the totals from the parts.
func (s *UserStorage) finish() {
	s.RecordBytesPerDocument = DocumentRecordBytes
	s.UsedBytes = s.LibraryBytes + s.TrashBytes + s.PendingBytes + s.DataBytes
	s.PercentUsed, s.RemainingBytes = 0, 0
	if s.LimitBytes > 0 {
		s.PercentUsed = float64(s.UsedBytes) / float64(s.LimitBytes) * 100
	}
	if remaining := s.LimitBytes - s.UsedBytes; remaining > 0 {
		s.RemainingBytes = remaining
	}
}

// StorageLimitError reports that an ingest would not fit. It carries the usage
// behind the refusal so handlers can tell the user how much room they have
// without re-reading it.
type StorageLimitError struct {
	Usage UserStorage
	// Incoming is the size of the file that did not fit, or 0 when the size is
	// not known yet (a download that has not started).
	Incoming int64
	// Documents marks a refusal for the number of papers (Usage's
	// DocumentLimit) rather than for bytes.
	Documents bool
}

func (e *StorageLimitError) Error() string {
	if e.Documents {
		return fmt.Sprintf(
			"document limit reached: %s papers stored, including the trash and imports in progress, of %s allowed",
			formatCount(e.Usage.StoredDocuments()), formatCount(e.Usage.DocumentLimit),
		)
	}
	if e.Incoming > 0 {
		return fmt.Sprintf(
			"storage limit reached: %s of %s in use, and this needs %s",
			FormatBytes(e.Usage.UsedBytes), FormatBytes(e.Usage.LimitBytes), FormatBytes(e.Incoming),
		)
	}
	return fmt.Sprintf(
		"storage limit reached: %s of %s in use",
		FormatBytes(e.Usage.UsedBytes), FormatBytes(e.Usage.LimitBytes),
	)
}

// ResponseBody is the JSON a route refuses with: the sentence to show, the
// code the UI recognises, and the numbers behind it.
func (e *StorageLimitError) ResponseBody() map[string]any {
	code := "storage_limit_exceeded"
	if e.Documents {
		code = "document_limit_exceeded"
	}
	return map[string]any{
		"error":           e.Error(),
		"code":            code,
		"used_bytes":      e.Usage.UsedBytes,
		"limit_bytes":     e.Usage.LimitBytes,
		"remaining_bytes": e.Usage.RemainingBytes,
		"trash_bytes":     e.Usage.TrashBytes,
		"document_limit":  e.Usage.DocumentLimit,
		"documents":       e.Usage.StoredDocuments(),
	}
}

// formatCount writes n with thousands separators: 20,000.
func formatCount(n int) string {
	s := strconv.Itoa(n)
	if n < 0 {
		return s
	}
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// rowQuerier is what reads usage: the pool or a transaction.
type rowQuerier interface {
	QueryRow(query string, args ...any) *sql.Row
}

// storageUsageSQL reads everything GetUserStorage reports in one round trip.
// Each part is an index lookup by account (idx_documents_user_quota,
// idx_conversations_user, idx_highlights_user, idx_storage_reservations_user,
// document_notes' primary key), and the text columns are measured with
// octet_length / pg_column_size, which read the stored length without
// fetching or decompressing a TOASTed value.
//
// Ownership is by uploader (documents.user_id), not by which collection a
// paper sits in: a paper uploaded into someone else's shared collection is
// still the uploader's bytes, and a library must not grow against its owner's
// limit because a collaborator filed something into it. Notes count against
// the paper's owner, whoever typed them; conversations and highlights against
// the person who made them.
const storageUsageSQL = `
	SELECT
		COALESCE(SUM(d.file_size_bytes) FILTER (WHERE d.deleted_at IS NULL), 0),
		COALESCE(SUM(d.file_size_bytes) FILTER (WHERE d.deleted_at IS NOT NULL), 0),
		COUNT(*) FILTER (WHERE d.deleted_at IS NULL),
		COUNT(*) FILTER (WHERE d.deleted_at IS NOT NULL),
		COALESCE((SELECT SUM(size_bytes) FROM pending_uploads WHERE user_id = $1), 0),
		COALESCE((SELECT SUM(r.size_bytes) FROM storage_reservations r WHERE ` + activeReservationSQL + `), 0),
		COALESCE((SELECT SUM(r.documents) FROM storage_reservations r WHERE ` + activeReservationSQL + `), 0),
		COALESCE((SELECT SUM(octet_length(n.yjs_state) + octet_length(n.markdown) + $2)
			FROM document_notes n WHERE n.document_id IN (SELECT id FROM documents WHERE user_id = $1)), 0),
		COALESCE((SELECT SUM(octet_length(c.query) + COALESCE(octet_length(c.rewritten_query), 0)
				+ COALESCE(octet_length(c.answer), 0) + COALESCE(octet_length(c.structured_answer), 0)
				+ COALESCE(pg_column_size(c.sources), 0) + COALESCE(pg_column_size(c.stats), 0) + COALESCE(pg_column_size(c.about), 0)
				+ COALESCE(octet_length(c.error), 0) + COALESCE(octet_length(c.message), 0) + $2)
			FROM conversations c WHERE c.user_email = $1), 0),
		COALESCE((SELECT SUM(octet_length(h.selected_text) + octet_length(h.note)
				+ octet_length(h.context_before) + octet_length(h.context_after) + $2)
			FROM highlights h WHERE h.user_id = $1), 0)
	FROM documents d
	WHERE d.user_id = $1`

// activeReservationSQL selects user $1's reservations still in force: not
// expired, and, for one that belongs to a job, while the job is in flight.
const activeReservationSQL = `r.user_id = $1 AND r.expires_at > NOW()
	AND (r.job_id IS NULL OR EXISTS (SELECT 1 FROM jobs j WHERE j.id = r.job_id AND j.status IN ('queued', 'running', 'paused')))`

// GetUserStorage totals what one account is storing.
func GetUserStorage(userID string) (*UserStorage, error) {
	return readUserStorage(DB, userID)
}

func readUserStorage(q rowQuerier, userID string) (*UserStorage, error) {
	s := &UserStorage{LimitBytes: StorageLimitBytesFor(userID), DocumentLimit: MaxDocumentsFor(userID)}
	var libraryPDF, trashPDF, pending, reserved, notes, conversations, highlights int64
	if err := q.QueryRow(storageUsageSQL, userID, dataRowOverheadBytes).Scan(
		&libraryPDF, &trashPDF, &s.DocumentCount, &s.TrashDocumentCount,
		&pending, &reserved, &s.PendingDocumentCount,
		&notes, &conversations, &highlights,
	); err != nil {
		return nil, err
	}
	s.LibraryBytes = libraryPDF + int64(s.DocumentCount)*DocumentRecordBytes
	s.TrashBytes = trashPDF + int64(s.TrashDocumentCount)*DocumentRecordBytes
	s.RecordsBytes = int64(s.DocumentCount+s.TrashDocumentCount) * DocumentRecordBytes
	s.PendingBytes = pending + reserved
	s.DataBytes = notes + conversations + highlights
	s.finish()
	return s, nil
}

// CheckStorageHeadroom reports whether an account can take another incoming
// bytes. It returns a *StorageLimitError when it cannot, and a plain error
// when the usage could not be read — a database failure must not be mistaken
// for a full library; callers decide whether to let a small write through.
//
// incoming may be 0 when the size is not known yet (an import that has not
// downloaded anything). The check then only asks whether there is any room
// left at all, and the caller re-checks once it knows the real size.
func CheckStorageHeadroom(userID string, incoming int64) error {
	return CheckIngestHeadroom(userID, incoming, 0)
}

// CheckIngestHeadroom is CheckStorageHeadroom for an ingest that adds
// newDocs documents: it also needs room for their records
// (DocumentRecordBytes each) and under the document cap.
func CheckIngestHeadroom(userID string, incoming int64, newDocs int) error {
	usage, err := GetUserStorage(userID)
	if err != nil {
		return fmt.Errorf("read storage usage: %w", err)
	}
	return usage.fits(incoming, newDocs)
}

// fits returns a *StorageLimitError when incoming bytes and newDocs new
// documents would not fit. Only growth is refused: an account a lowered limit
// left over it keeps everything, and can delete.
func (s *UserStorage) fits(incoming int64, newDocs int) error {
	if newDocs > 0 && s.DocumentLimit > 0 && s.StoredDocuments()+newDocs > s.DocumentLimit {
		return &StorageLimitError{Usage: *s, Incoming: incoming, Documents: true}
	}
	need := incoming + int64(newDocs)*DocumentRecordBytes
	if s.LimitBytes > 0 && (s.RemainingBytes <= 0 || need > s.RemainingBytes) {
		return &StorageLimitError{Usage: *s, Incoming: need}
	}
	return nil
}

// CheckDataGrowth reports whether userID may store growth more bytes of
// notes, conversations or highlights: a *StorageLimitError when the account
// is over its limit (or the growth would put it there), a plain error when
// the usage could not be read. Shrinking (growth <= 0) is always allowed.
func CheckDataGrowth(userID string, growth int64) error {
	if growth <= 0 {
		return nil
	}
	return CheckStorageHeadroom(userID, growth)
}

// StorageBudget applies the limit to a bulk import, where the naive check is
// not enough on its own.
//
// A Zotero or .bib import hands papers to the ingestion pipeline far faster
// than the pipeline finishes them, and a document costs nothing in
// GetUserStorage until its row is written at the end of that pipeline. Checked
// paper by paper against recorded usage alone, a 5 GB export would be
// dispatched in full before the first megabyte registered. The budget closes
// that window by also counting what the import itself has already committed.
//
// It is deliberately conservative where the two overlap: as dispatched papers
// land, recorded usage grows to include them, and the budget takes whichever
// figure is higher rather than adding one to the other.
type StorageBudget struct {
	mu        sync.Mutex
	userID    string
	baseline  int64
	committed int64
}

// NewStorageBudget opens a budget for one import. A usage read that fails
// leaves the baseline at zero: Reserve still re-reads usage on every call, so
// the limit is applied from the first paper that can be measured.
func NewStorageBudget(userID string) *StorageBudget {
	b := &StorageBudget{userID: userID}
	if usage, err := GetUserStorage(userID); err == nil {
		b.baseline = usage.UsedBytes
	}
	return b
}

// Reserve claims size bytes for one paper's PDF, returning a
// *StorageLimitError when the import has run out of room. As elsewhere, a
// usage read that fails lets the paper through rather than failing an import
// over a database blip; the ingestion job's own reservation and the document
// cap at insert still apply.
func (b *StorageBudget) Reserve(size int64) error {
	return b.reserve(size, 0)
}

// ReserveDocument claims a new document row: room under the document cap,
// and DocumentRecordBytes for its record. Unlike Reserve it fails closed: a
// usage read that fails refuses the row, which an import reports for that
// entry, since nothing else would stop a large import adding rows during an
// outage.
func (b *StorageBudget) ReserveDocument() error {
	return b.reserve(DocumentRecordBytes, 1)
}

// ReserveData claims size bytes of notes or highlights an import brings with
// a paper, failing closed like ReserveDocument.
func (b *StorageBudget) ReserveData(size int64) error {
	if size <= 0 {
		return nil
	}
	return b.reserve(size, -1)
}

// reserve claims size bytes and, when newDocs > 0, room for that many new
// documents. newDocs < 0 marks a claim that fails closed without adding a
// document.
func (b *StorageBudget) reserve(size int64, newDocs int) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	usage, err := GetUserStorage(b.userID)
	if err != nil {
		if newDocs != 0 {
			return fmt.Errorf("read storage usage: %w", err)
		}
		return nil
	}
	if projected := b.baseline + b.committed; projected > usage.UsedBytes {
		usage.UsedBytes = projected
		usage.RemainingBytes = max(usage.LimitBytes-usage.UsedBytes, 0)
		if usage.LimitBytes > 0 {
			usage.PercentUsed = float64(usage.UsedBytes) / float64(usage.LimitBytes) * 100
		}
	}
	if newDocs > 0 && usage.DocumentLimit > 0 && usage.StoredDocuments()+newDocs > usage.DocumentLimit {
		return &StorageLimitError{Usage: *usage, Documents: true}
	}
	if usage.LimitBytes > 0 && (usage.RemainingBytes <= 0 || size > usage.RemainingBytes) {
		return &StorageLimitError{Usage: *usage, Incoming: size}
	}
	b.committed += size
	return nil
}

// SetDocumentFileSize records how many bytes a document's PDF occupies.
func SetDocumentFileSize(docID string, size int64) error {
	_, err := DB.Exec(`UPDATE documents SET file_size_bytes = $2 WHERE id = $1`, docID, size)
	return err
}

// DocumentBlobSize names a document whose stored size is not known yet, and
// the blob to measure it from.
type DocumentBlobSize struct {
	DocID    string
	BlobName string
}

// DocumentsMissingFileSize lists documents ingested before sizes were recorded.
// The worker measures them from blob storage a batch at a time, so an existing
// library reports its real footprint instead of zero.
func DocumentsMissingFileSize(limit int) ([]DocumentBlobSize, error) {
	rows, err := DB.Query(`
		SELECT id, pdf_blob_name
		FROM documents
		WHERE file_size_bytes = 0 AND COALESCE(pdf_blob_name, '') != ''
		ORDER BY created_at
		LIMIT $1
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []DocumentBlobSize
	for rows.Next() {
		var d DocumentBlobSize
		if err := rows.Scan(&d.DocID, &d.BlobName); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// FormatBytes renders a byte count the way the error messages and the UI say
// it: whole units, one decimal below 10 so "1.4 GB" does not read as "1 GB".
func FormatBytes(n int64) string {
	if n < 0 {
		n = 0
	}
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	value := float64(n)
	units := []string{"KB", "MB", "GB", "TB"}
	idx := -1
	for value >= unit && idx < len(units)-1 {
		value /= unit
		idx++
	}
	if value < 10 {
		return fmt.Sprintf("%.1f %s", value, units[idx])
	}
	return fmt.Sprintf("%.0f %s", value, units[idx])
}

// DocumentsMissingPageCount lists documents with a stored PDF whose page
// count was never recorded (ingested before ingestion counted pages, or by a
// path that skipped it), oldest first, leaving out the ids already tried.
func DocumentsMissingPageCount(limit int, skip []string) ([]DocumentBlobSize, error) {
	rows, err := DB.Query(`
		SELECT id, pdf_blob_name
		FROM documents
		WHERE page_count = 0 AND COALESCE(pdf_blob_name, '') != ''
		  AND NOT (id::text = ANY($2))
		ORDER BY created_at, id
		LIMIT $1
	`, limit, pq.Array(skip))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []DocumentBlobSize
	for rows.Next() {
		var d DocumentBlobSize
		if err := rows.Scan(&d.DocID, &d.BlobName); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// SetDocumentPageCount records a document's page count, only over a zero so a
// count ingestion recorded is never overwritten.
func SetDocumentPageCount(docID string, pages int) error {
	_, err := DB.Exec(`UPDATE documents SET page_count = $2 WHERE id = $1 AND page_count = 0`, docID, pages)
	return err
}

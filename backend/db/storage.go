package db

import (
	"fmt"
	"os"
	"strconv"
	"sync"

	"github.com/lib/pq"
)

// DefaultStorageLimitBytes is how much PDF one account may keep: 1 GiB.
//
// The limit is on stored bytes, not on paper count, because that is what a
// library actually costs to host — a scanned proceedings volume is worth fifty
// preprints — and it is the number an operator can reason about when sizing
// storage.
const DefaultStorageLimitBytes int64 = 1 << 30

// StorageLimitEnv overrides DefaultStorageLimitBytes, in bytes. A deployment
// with room to spare raises it; one on a small volume lowers it. Nonsense and
// negative values fall back to the default rather than turning into a limit of
// zero, which would lock every account out of uploading.
const StorageLimitEnv = "USER_STORAGE_LIMIT_BYTES"

// SingleUserID is the account key of a single-user (password) install's one
// user. Its library is its operator's own disk, so it has no storage limit
// unless StorageLimitEnv sets one.
const SingleUserID = "owner"

// StorageLimitBytes is the per-user limit this deployment enforces.
func StorageLimitBytes() int64 {
	raw := os.Getenv(StorageLimitEnv)
	if raw == "" {
		return DefaultStorageLimitBytes
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n <= 0 {
		return DefaultStorageLimitBytes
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

// UserStorage is one account's footprint against the limit, broken down by
// where the bytes are sitting. The breakdown is what makes the number
// actionable: "you are full" is only useful next to "and 300 MB of it is in
// the trash".
type UserStorage struct {
	// UsedBytes is Library + Trash + Pending.
	UsedBytes int64 `json:"used_bytes"`
	// LibraryBytes is the live library — everything not in the trash.
	LibraryBytes int64 `json:"library_bytes"`
	// TrashBytes is deleted papers still inside the retention window. They
	// count: the PDF is untouched until the reaper takes it, which is exactly
	// what makes it restorable.
	TrashBytes int64 `json:"trash_bytes"`
	// PendingBytes is uploads staged but not yet confirmed.
	PendingBytes int64 `json:"pending_bytes"`
	// LimitBytes is the per-user limit in force; 0 means none.
	LimitBytes int64 `json:"limit_bytes"`
	// RemainingBytes is what is left, never negative.
	RemainingBytes int64 `json:"remaining_bytes"`
	// DocumentCount is how many live papers the used bytes belong to.
	DocumentCount int `json:"document_count"`
	// PercentUsed is Used/Limit as a percentage, and may exceed 100: a limit
	// lowered under an existing library puts an account over it without
	// anything having been uploaded.
	PercentUsed float64 `json:"percent_used"`
}

// StorageLimitError reports that an ingest would not fit. It carries the usage
// behind the refusal so handlers can tell the user how much room they have
// without re-reading it.
type StorageLimitError struct {
	Usage UserStorage
	// Incoming is the size of the file that did not fit, or 0 when the size is
	// not known yet (a download that has not started).
	Incoming int64
}

func (e *StorageLimitError) Error() string {
	if e.Incoming > 0 {
		return fmt.Sprintf(
			"storage limit reached: %s of %s in use, and this file needs %s",
			FormatBytes(e.Usage.UsedBytes), FormatBytes(e.Usage.LimitBytes), FormatBytes(e.Incoming),
		)
	}
	return fmt.Sprintf(
		"storage limit reached: %s of %s in use",
		FormatBytes(e.Usage.UsedBytes), FormatBytes(e.Usage.LimitBytes),
	)
}

// GetUserStorage totals what one account is storing.
//
// Ownership is by uploader (documents.user_id), not by which collection a
// paper sits in: a paper uploaded into someone else's shared collection is
// still the uploader's bytes, and a library must not grow against its owner's
// limit because a collaborator filed something into it.
func GetUserStorage(userID string) (*UserStorage, error) {
	s := &UserStorage{LimitBytes: StorageLimitBytesFor(userID)}

	if err := DB.QueryRow(`
		SELECT
			COALESCE(SUM(file_size_bytes) FILTER (WHERE deleted_at IS NULL), 0),
			COALESCE(SUM(file_size_bytes) FILTER (WHERE deleted_at IS NOT NULL), 0),
			COUNT(*) FILTER (WHERE deleted_at IS NULL)
		FROM documents
		WHERE user_id = $1
	`, userID).Scan(&s.LibraryBytes, &s.TrashBytes, &s.DocumentCount); err != nil {
		return nil, err
	}

	if err := DB.QueryRow(`
		SELECT COALESCE(SUM(size_bytes), 0) FROM pending_uploads WHERE user_id = $1
	`, userID).Scan(&s.PendingBytes); err != nil {
		return nil, err
	}

	s.UsedBytes = s.LibraryBytes + s.TrashBytes + s.PendingBytes
	if s.LimitBytes > 0 {
		s.PercentUsed = float64(s.UsedBytes) / float64(s.LimitBytes) * 100
	}
	if remaining := s.LimitBytes - s.UsedBytes; remaining > 0 {
		s.RemainingBytes = remaining
	}
	return s, nil
}

// CheckStorageHeadroom reports whether an account can take another incoming
// bytes. It returns a *StorageLimitError when it cannot, and a plain error
// when the usage could not be read — a database failure must not be mistaken
// for a full library, so callers let the ingest through on one.
//
// incoming may be 0 when the size is not known yet (an import that has not
// downloaded anything). The check then only asks whether there is any room
// left at all, and the caller re-checks once it knows the real size.
func CheckStorageHeadroom(userID string, incoming int64) error {
	usage, err := GetUserStorage(userID)
	if err != nil {
		return fmt.Errorf("read storage usage: %w", err)
	}
	if usage.LimitBytes > 0 && (usage.RemainingBytes <= 0 || incoming > usage.RemainingBytes) {
		return &StorageLimitError{Usage: *usage, Incoming: incoming}
	}
	return nil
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

// Reserve claims size bytes for one paper, returning a *StorageLimitError when
// the import has run out of room. As elsewhere, a usage read that fails lets
// the paper through rather than failing an import over a database blip.
func (b *StorageBudget) Reserve(size int64) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	usage, err := GetUserStorage(b.userID)
	if err != nil {
		return nil
	}
	if projected := b.baseline + b.committed; projected > usage.UsedBytes {
		usage.UsedBytes = projected
		usage.RemainingBytes = max(usage.LimitBytes-usage.UsedBytes, 0)
		if usage.LimitBytes > 0 {
			usage.PercentUsed = float64(usage.UsedBytes) / float64(usage.LimitBytes) * 100
		}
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

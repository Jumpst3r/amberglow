package db

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

// cleanupQuotaUser removes everything the quota tests give userID.
func cleanupQuotaUser(t *testing.T, userID string) {
	t.Helper()
	clean := func() {
		for _, q := range []string{
			`DELETE FROM document_notes WHERE document_id IN (SELECT id FROM documents WHERE user_id = $1)`,
			`DELETE FROM highlights WHERE user_id = $1`,
			`DELETE FROM conversations WHERE user_email = $1`,
			`DELETE FROM storage_reservations WHERE user_id = $1`,
			`DELETE FROM jobs WHERE user_id = $1`,
			`DELETE FROM pending_uploads WHERE user_id = $1`,
			`DELETE FROM documents WHERE user_id = $1`,
		} {
			if _, err := DB.Exec(q, userID); err != nil {
				t.Fatalf("cleanup %q: %v", q, err)
			}
		}
	}
	clean()
	t.Cleanup(clean)
}

func insertQuotaDoc(t *testing.T, userID string, size int64, trashed bool) string {
	t.Helper()
	id := uuid.NewString()
	q := `INSERT INTO documents (id, file_name, description, user_id, user_name, file_size_bytes) VALUES ($1, 'p.pdf', 'p', $2, 'T', $3)`
	if trashed {
		q = `INSERT INTO documents (id, file_name, description, user_id, user_name, file_size_bytes, deleted_at) VALUES ($1, 'p.pdf', 'p', $2, 'T', $3, NOW())`
	}
	if _, err := DB.Exec(q, id, userID, size); err != nil {
		t.Fatal(err)
	}
	return id
}

// Notes on the account's papers (trashed ones too), its conversations and
// its highlights count at their stored size, plus a little per row. A
// collaborator's highlight on the account's paper counts against the
// collaborator; a note counts against the paper's owner, whoever typed it.
func TestUserStorageCountsDatabaseData(t *testing.T) {
	requireTestDB(t)
	const owner, collaborator = "quota-data-owner@example.test", "quota-data-collab@example.test"
	cleanupQuotaUser(t, owner)
	cleanupQuotaUser(t, collaborator)

	live := insertQuotaDoc(t, owner, 0, false)
	trashed := insertQuotaDoc(t, owner, 0, true)
	if err := UpsertDocumentNotes(live, collaborator, []byte(strings.Repeat("y", 1000)), strings.Repeat("m", 500)); err != nil {
		t.Fatal(err)
	}
	if err := UpsertDocumentNotes(trashed, owner, []byte{}, strings.Repeat("t", 200)); err != nil {
		t.Fatal(err)
	}
	if err := InsertConversation(&Conversation{ID: uuid.NewString(), UserEmail: owner, Query: strings.Repeat("q", 100), Answer: strings.Repeat("a", 900)}); err != nil {
		t.Fatal(err)
	}
	if err := CreateHighlight(&Highlight{UserID: owner, DocumentID: live, SelectedText: strings.Repeat("s", 300), Note: strings.Repeat("n", 50)}); err != nil {
		t.Fatal(err)
	}
	if err := CreateHighlight(&Highlight{UserID: collaborator, DocumentID: live, SelectedText: strings.Repeat("c", 4000)}); err != nil {
		t.Fatal(err)
	}

	usage, err := GetUserStorage(owner)
	if err != nil {
		t.Fatal(err)
	}
	notes := int64(1000+500+200) + 2*dataRowOverheadBytes
	highlight := int64(300+50) + dataRowOverheadBytes
	conversation := int64(100+900) + dataRowOverheadBytes
	// sources ('[]') and the empty text columns add a few bytes to the
	// conversation, which pg_column_size measures.
	if usage.DataBytes < notes+highlight+conversation || usage.DataBytes > notes+highlight+conversation+64 {
		t.Fatalf("DataBytes = %d, want about %d", usage.DataBytes, notes+highlight+conversation)
	}
	if want := usage.LibraryBytes + usage.TrashBytes + usage.PendingBytes + usage.DataBytes; usage.UsedBytes != want {
		t.Fatalf("UsedBytes = %d, want the parts' sum %d", usage.UsedBytes, want)
	}
	other, err := GetUserStorage(collaborator)
	if err != nil {
		t.Fatal(err)
	}
	if want := int64(4000) + dataRowOverheadBytes; other.DataBytes != want {
		t.Fatalf("collaborator DataBytes = %d, want %d (their highlight only)", other.DataBytes, want)
	}
}

// An account over its limit can still shrink what it stores; only growth
// is refused.
func TestDataGrowthIsRefusedOnlyOverTheLimit(t *testing.T) {
	requireTestDB(t)
	const user = "quota-growth@example.test"
	cleanupQuotaUser(t, user)
	t.Setenv(StorageLimitEnv, strconv.Itoa(100<<10))
	insertQuotaDoc(t, user, 90<<10, false) // 90 KB + 16 KB record: over

	if err := CheckDataGrowth(user, -500); err != nil {
		t.Fatalf("shrinking was refused: %v", err)
	}
	var limitErr *StorageLimitError
	if err := CheckDataGrowth(user, 10); !errors.As(err, &limitErr) {
		t.Fatalf("growth over the limit = %v, want a *StorageLimitError", err)
	}
}

// The document cap counts live and trashed rows, is enforced on every row
// inserted, holds under parallel inserts, and does not apply to the single
// user unless configured.
func TestDocumentCap(t *testing.T) {
	requireTestDB(t)
	const user = "quota-cap@example.test"
	cleanupQuotaUser(t, user)
	cleanupQuotaUser(t, SingleUserID)
	t.Setenv(MaxDocumentsEnv, "5")

	insertQuotaDoc(t, user, 0, true) // the trash counts
	var wg sync.WaitGroup
	errs := make(chan error, 10)
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- InsertDocument(&Document{FileName: "r.bib", Description: "r", UserID: user})
		}()
	}
	wg.Wait()
	close(errs)
	refused := 0
	for err := range errs {
		var limitErr *StorageLimitError
		switch {
		case errors.As(err, &limitErr) && limitErr.Documents:
			refused++
		case err != nil:
			t.Fatalf("insert: %v", err)
		}
	}
	n, err := countStoredDocuments(DB, user)
	if err != nil {
		t.Fatal(err)
	}
	if n != 5 || refused != 6 {
		t.Fatalf("stored %d, refused %d; want 5 stored (1 trashed + 4) and 6 refused", n, refused)
	}
	if err := CheckIngestHeadroom(user, 0, 1); err == nil {
		t.Fatal("the door check let a document past the cap")
	}

	t.Setenv(MaxDocumentsEnv, "")
	if MaxDocumentsFor(SingleUserID) != 0 {
		t.Fatal("the single user should have no document cap by default")
	}
	if MaxDocumentsFor(user) != DefaultMaxDocuments {
		t.Fatalf("default cap = %d", MaxDocumentsFor(user))
	}
}

// A reference row needs room for its record; a row from PDF ingestion is
// not re-checked for bytes (its job's reservation holds them).
func TestReferenceRowNeedsRoomForItsRecord(t *testing.T) {
	requireTestDB(t)
	const user = "quota-record@example.test"
	cleanupQuotaUser(t, user)
	t.Setenv(StorageLimitEnv, strconv.Itoa(40<<10))
	insertQuotaDoc(t, user, 10<<10, false) // 26 KB used, 14 KB left

	var limitErr *StorageLimitError
	if err := InsertDocument(&Document{FileName: "r.bib", Description: "r", UserID: user}); !errors.As(err, &limitErr) {
		t.Fatalf("reference row with no room for its record = %v, want a *StorageLimitError", err)
	}
	if err := InsertDocument(&Document{FileName: "p.pdf", Description: "p", UserID: user, ContentHash: "abc", FileSizeBytes: 5}); err != nil {
		t.Fatalf("an ingested PDF's row was refused at the end of its pipeline: %v", err)
	}
}

// Reservations are taken atomically with the check, so parallel imports
// cannot all fit into the same room; released, expired or finished ones stop
// counting.
func TestStorageReservations(t *testing.T) {
	requireTestDB(t)
	const user = "quota-reserve@example.test"
	cleanupQuotaUser(t, user)
	t.Setenv(StorageLimitEnv, strconv.Itoa(1<<20))
	ctx := context.Background()

	var wg sync.WaitGroup
	results := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results <- ReserveStorage(ctx, Reservation{Key: "test-burst-" + strconv.Itoa(i), UserID: user, Bytes: 400 << 10, Documents: 1, TTL: time.Hour})
		}(i)
	}
	wg.Wait()
	close(results)
	ok := 0
	for err := range results {
		var limitErr *StorageLimitError
		switch {
		case err == nil:
			ok++
		case !errors.As(err, &limitErr):
			t.Fatalf("reserve: %v", err)
		}
	}
	// 1 MB fits two 400 KB imports (with their records), not three.
	if ok != 2 {
		t.Fatalf("%d of 8 parallel 400 KB reservations fit into 1 MB, want 2", ok)
	}
	usage, err := GetUserStorage(user)
	if err != nil {
		t.Fatal(err)
	}
	if want := 2 * (400<<10 + DocumentRecordBytes); usage.PendingBytes != want || usage.PendingDocumentCount != 2 {
		t.Fatalf("pending = %d bytes, %d docs; want %d, 2", usage.PendingBytes, usage.PendingDocumentCount, want)
	}

	// Released: room again.
	for i := 0; i < 8; i++ {
		_ = ReleaseStorageReservation("test-burst-" + strconv.Itoa(i))
	}
	// One handed to a running job counts until the job finishes.
	jobID := uuid.NewString()
	if _, err := DB.Exec(`INSERT INTO jobs (id, user_id, type, status) VALUES ($1, $2, 'pdf', 'running')`, jobID, user); err != nil {
		t.Fatal(err)
	}
	if err := ReserveStorage(ctx, Reservation{Key: "test-job", UserID: user, Bytes: 900 << 10, TTL: time.Hour}); err != nil {
		t.Fatal(err)
	}
	if err := LinkStorageReservation("test-job", jobID); err != nil {
		t.Fatal(err)
	}
	var limitErr *StorageLimitError
	if err := CheckStorageHeadroom(user, 200<<10); !errors.As(err, &limitErr) {
		t.Fatalf("a running job's reservation did not count: %v", err)
	}
	if _, err := DB.Exec(`UPDATE jobs SET status = 'done' WHERE id = $1`, jobID); err != nil {
		t.Fatal(err)
	}
	if err := CheckStorageHeadroom(user, 200<<10); err != nil {
		t.Fatalf("a finished job's reservation still counts: %v", err)
	}
	// An expired one does not count either, and both are purged.
	if _, err := DB.Exec(`INSERT INTO storage_reservations (key, user_id, size_bytes, expires_at) VALUES ('test-expired', $1, 900000, NOW() - INTERVAL '1 second')`, user); err != nil {
		t.Fatal(err)
	}
	if err := CheckStorageHeadroom(user, 200<<10); err != nil {
		t.Fatalf("an expired reservation still counts: %v", err)
	}
	if _, err := PurgeStorageReservations(); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := DB.QueryRow(`SELECT COUNT(*) FROM storage_reservations WHERE user_id = $1`, user).Scan(&left); err != nil || left != 0 {
		t.Fatalf("reservations left after the purge = %d, %v", left, err)
	}
	// A job's footprint recorded without a check counts the same way.
	if err := ReserveStorageForJob(user, jobID, 10, 1); err != nil {
		t.Fatal(err)
	}
}

func TestCheckImportEntries(t *testing.T) {
	t.Setenv(MaxImportEntriesEnv, "")
	if err := CheckImportEntries("someone@example.test", DefaultMaxImportEntries); err != nil {
		t.Fatalf("an import at the cap was refused: %v", err)
	}
	var tooLarge *ImportTooLargeError
	err := CheckImportEntries("someone@example.test", DefaultMaxImportEntries+1)
	if !errors.As(err, &tooLarge) || !strings.Contains(err.Error(), "10,000") {
		t.Fatalf("an import over the cap = %v", err)
	}
	if err := CheckImportEntries(SingleUserID, 1_000_000); err != nil {
		t.Fatalf("the single user has no import cap by default: %v", err)
	}
	t.Setenv(MaxImportEntriesEnv, "50")
	if err := CheckImportEntries(SingleUserID, 51); err == nil {
		t.Fatal("a configured cap should apply to the single user too")
	}
}

package db

import (
	"errors"
	"testing"
	"time"
)

func TestStorageLimitBytes(t *testing.T) {
	tests := []struct {
		name string
		env  string
		want int64
	}{
		{"unset is one gigabyte", "", DefaultStorageLimitBytes},
		{"an explicit byte count", "5368709120", 5368709120},
		// A limit of zero would lock every account out of uploading, and a
		// misconfigured variable must not be able to do that.
		{"zero falls back", "0", DefaultStorageLimitBytes},
		{"negative falls back", "-1", DefaultStorageLimitBytes},
		{"nonsense falls back", "1GB", DefaultStorageLimitBytes},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(StorageLimitEnv, tc.env)
			if got := StorageLimitBytes(); got != tc.want {
				t.Errorf("StorageLimitBytes() = %d, want %d", got, tc.want)
			}
		})
	}
}

// The meter and the refusal message are read by people, so the rendering has
// to stay legible at both ends of the range.
func TestFormatBytes(t *testing.T) {
	tests := []struct {
		in   int64
		want string
	}{
		{0, "0 B"},
		{512, "512 B"},
		{1024, "1.0 KB"},
		{1536, "1.5 KB"},
		{20 * 1024, "20 KB"},
		{5 * 1024 * 1024, "5.0 MB"},
		{DefaultStorageLimitBytes, "1.0 GB"},
		{3 * DefaultStorageLimitBytes / 2, "1.5 GB"},
		{-5, "0 B"},
	}
	for _, tc := range tests {
		if got := FormatBytes(tc.in); got != tc.want {
			t.Errorf("FormatBytes(%d) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// seedStorageFixture gives one account a live paper, a trashed paper and a
// staged upload, and returns a cleanup.
func seedStorageFixture(t *testing.T, userID string, live, trashed, pending int64) func() {
	t.Helper()

	if _, err := DB.Exec(`
		INSERT INTO documents (id, file_name, description, user_id, user_name, file_size_bytes)
		VALUES ('aaaaaaaa-0000-0000-0000-000000000001', 'live.pdf', 'A live paper', $1, 'Test User', $2)`,
		userID, live); err != nil {
		t.Fatalf("seeding the live document: %v", err)
	}
	if _, err := DB.Exec(`
		INSERT INTO documents (id, file_name, description, user_id, user_name, file_size_bytes, deleted_at)
		VALUES ('aaaaaaaa-0000-0000-0000-000000000002', 'trashed.pdf', 'A trashed paper', $1, 'Test User', $2, NOW())`,
		userID, trashed); err != nil {
		t.Fatalf("seeding the trashed document: %v", err)
	}
	if err := InsertPendingUpload(PendingUpload{
		Token:     "storage-test-token",
		UserID:    userID,
		FileName:  "staged.pdf",
		SizeBytes: pending,
		CreatedAt: time.Now(),
	}); err != nil {
		t.Fatalf("seeding the staged upload: %v", err)
	}

	return func() {
		DB.Exec(`DELETE FROM documents WHERE user_id = $1`, userID)
		DB.Exec(`DELETE FROM pending_uploads WHERE user_id = $1`, userID)
	}
}

func TestGetUserStorage(t *testing.T) {
	requireTestDB(t)
	const userID = "storage-test@example.com"
	const live, trashed, pending = 300 << 20, 100 << 20, 50 << 20
	defer seedStorageFixture(t, userID, live, trashed, pending)()

	usage, err := GetUserStorage(userID)
	if err != nil {
		t.Fatalf("GetUserStorage: %v", err)
	}
	// Every paper costs its record allowance on top of its PDF.
	if usage.LibraryBytes != live+DocumentRecordBytes {
		t.Errorf("LibraryBytes = %d, want %d", usage.LibraryBytes, live+DocumentRecordBytes)
	}
	// A paper in the trash is restorable precisely because its PDF is still
	// there, so it still costs its bytes.
	if usage.TrashBytes != trashed+DocumentRecordBytes {
		t.Errorf("TrashBytes = %d, want %d", usage.TrashBytes, trashed+DocumentRecordBytes)
	}
	if usage.RecordsBytes != 2*DocumentRecordBytes {
		t.Errorf("RecordsBytes = %d, want %d", usage.RecordsBytes, 2*DocumentRecordBytes)
	}
	// So does an upload staged but not yet confirmed.
	if usage.PendingBytes != pending {
		t.Errorf("PendingBytes = %d, want %d", usage.PendingBytes, pending)
	}
	if want := int64(live+trashed+pending) + 2*DocumentRecordBytes; usage.UsedBytes != want {
		t.Errorf("UsedBytes = %d, want %d", usage.UsedBytes, want)
	}
	if want := usage.LimitBytes - usage.UsedBytes; usage.RemainingBytes != want {
		t.Errorf("RemainingBytes = %d, want %d", usage.RemainingBytes, want)
	}
	// The trashed paper is not in the library, and the count says so.
	if usage.DocumentCount != 1 {
		t.Errorf("DocumentCount = %d, want 1", usage.DocumentCount)
	}
}

func TestCheckStorageHeadroom(t *testing.T) {
	requireTestDB(t)
	const userID = "storage-headroom@example.com"
	// 900 MB of a 1 GB limit (and two papers' records), leaving about 124 MB.
	defer seedStorageFixture(t, userID, 600<<20, 200<<20, 100<<20)()

	if err := CheckStorageHeadroom(userID, 100<<20); err != nil {
		t.Errorf("a 100 MB file into 124 MB of room was refused: %v", err)
	}

	err := CheckStorageHeadroom(userID, 200<<20)
	var limitErr *StorageLimitError
	if !errors.As(err, &limitErr) {
		t.Fatalf("a 200 MB file into 124 MB of room returned %v, want a *StorageLimitError", err)
	}
	if limitErr.Incoming != 200<<20 {
		t.Errorf("Incoming = %d, want %d", limitErr.Incoming, int64(200<<20))
	}
	// The refusal carries the numbers, so the caller can say how much room is
	// left without reading the usage a second time.
	if want := int64(124<<20) - 2*DocumentRecordBytes; limitErr.Usage.RemainingBytes != want {
		t.Errorf("RemainingBytes = %d, want %d", limitErr.Usage.RemainingBytes, want)
	}
}

// A single-user install's one account stores on its operator's own disk, so it
// has no limit unless the operator sets one; every other account keeps the
// default.
func TestSingleUserHasNoStorageLimitByDefault(t *testing.T) {
	requireTestDB(t)
	t.Setenv(StorageLimitEnv, "")
	// 900 MB, as above: a 200 MB file would not fit under the default.
	defer seedStorageFixture(t, SingleUserID, 600<<20, 200<<20, 100<<20)()

	if got := StorageLimitBytesFor(SingleUserID); got != 0 {
		t.Errorf("single user's limit = %d, want 0 (none)", got)
	}
	if got := StorageLimitBytesFor("someone-else@example.com"); got != DefaultStorageLimitBytes {
		t.Errorf("other account's limit = %d, want the default", got)
	}
	if err := CheckStorageHeadroom(SingleUserID, 2<<30); err != nil {
		t.Errorf("a 2 GB file was refused with no limit: %v", err)
	}
	if err := NewStorageBudget(SingleUserID).Reserve(2 << 30); err != nil {
		t.Errorf("a 2 GB import was refused with no limit: %v", err)
	}

	// The operator can still set one.
	t.Setenv(StorageLimitEnv, "1073741824")
	if got := StorageLimitBytesFor(SingleUserID); got != 1<<30 {
		t.Errorf("single user's limit with %s set = %d, want %d", StorageLimitEnv, got, int64(1<<30))
	}
	if err := CheckStorageHeadroom(SingleUserID, 200<<20); err == nil {
		t.Error("a 200 MB file into 124 MB of room was let through once a limit was set")
	}
}

// A bulk import dispatches papers far faster than the pipeline finishes them,
// so nothing it has handed over yet shows up in recorded usage. The budget has
// to refuse on the strength of what the import itself has committed.
func TestStorageBudgetCountsWhatItHasCommitted(t *testing.T) {
	requireTestDB(t)
	const userID = "storage-budget@example.com"
	// 500 MB recorded, 524 MB of room.
	defer seedStorageFixture(t, userID, 500<<20, 0, 0)()

	budget := NewStorageBudget(userID)
	if err := budget.Reserve(300 << 20); err != nil {
		t.Fatalf("the first 300 MB paper was refused: %v", err)
	}
	// Nothing has been ingested in between: recorded usage is untouched, and
	// only the budget knows those 300 MB are already spoken for.
	if err := CheckStorageHeadroom(userID, 300<<20); err != nil {
		t.Fatalf("recorded usage should still show room: %v", err)
	}
	var limitErr *StorageLimitError
	if err := budget.Reserve(300 << 20); !errors.As(err, &limitErr) {
		t.Fatalf("the second 300 MB paper returned %v, want a *StorageLimitError", err)
	}
	// And what does fit still goes through.
	if err := budget.Reserve(200 << 20); err != nil {
		t.Errorf("a 200 MB paper into the remaining 224 MB was refused: %v", err)
	}
}

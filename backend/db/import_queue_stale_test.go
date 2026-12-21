package db

import (
	"testing"
	"time"
)

func TestStaleImportClaimsAreCounted(t *testing.T) {
	requireTestDB(t)
	user := "stale-claims-test"
	var jobID string
	if err := DB.QueryRow(`INSERT INTO jobs (user_id, type) VALUES ($1, 'zotero_import') RETURNING id`, user).Scan(&jobID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = DB.Exec(`DELETE FROM jobs WHERE id = $1`, jobID) })
	if err := EnqueueZoteroImport(jobID, "", "/nonexistent"); err != nil {
		t.Fatal(err)
	}
	claimAndExpire := func() ZoteroImportQueueItem {
		t.Helper()
		items, err := ClaimZoteroImportBatch(10, "test")
		if err != nil {
			t.Fatal(err)
		}
		var mine *ZoteroImportQueueItem
		for i := range items {
			if items[i].JobID == jobID {
				mine = &items[i]
			}
		}
		if mine == nil {
			t.Fatal("job not claimed")
		}
		// The worker holding it dies: the claim goes stale.
		if _, err := DB.Exec(`UPDATE zotero_import_queue SET claimed_at = NOW() - interval '2 hours' WHERE job_id = $1`, jobID); err != nil {
			t.Fatal(err)
		}
		if _, err := ReclaimStaleZoteroImport(time.Hour); err != nil {
			t.Fatal(err)
		}
		return *mine
	}
	for want := 0; want <= MaxImportStaleClaims; want++ {
		if got := claimAndExpire().StaleClaims; got != want {
			t.Fatalf("claim %d: StaleClaims = %d, want %d", want+1, got, want)
		}
	}
}

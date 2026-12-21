package db

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

// One account's queued imports run one at a time, and while one runs another
// account's import is claimed in the next slot instead of its second.
func TestImportClaimsTakeOneImportPerAccount(t *testing.T) {
	requireTestDB(t)
	busy, other := "claim-busy-"+uuid.NewString(), "claim-other-"+uuid.NewString()
	// Queued in this order, long before anything else in the queue.
	order := []string{busy, busy, other}

	for _, q := range []struct {
		name, jobType string
		enqueue       func(id string) error
		claim         func(n int) ([]string, error)
		del           func(id string) error
	}{
		{"zotero", "zotero-import",
			func(id string) error { return EnqueueZoteroImport(id, "", "/nonexistent") },
			func(n int) ([]string, error) {
				items, err := ClaimZoteroImportBatch(n, "test")
				var ids []string
				for _, it := range items {
					ids = append(ids, it.JobID)
				}
				return ids, err
			},
			DeleteZoteroImportItem},
		{"refimport", "refimport",
			func(id string) error { return EnqueueRefImport(id, "", "/nonexistent", "", "") },
			func(n int) ([]string, error) {
				items, err := ClaimRefImportBatch(n, "test")
				var ids []string
				for _, it := range items {
					ids = append(ids, it.JobID)
				}
				return ids, err
			},
			DeleteRefImportItem},
	} {
		t.Run(q.name, func(t *testing.T) {
			now := time.Now()
			var ids []string
			for i, user := range order {
				id := uuid.NewString()
				ids = append(ids, id)
				if _, err := InsertJob(JobRow{ID: id, UserID: user, Type: q.jobType, Status: "queued", Extra: map[string]any{}, StartedAt: now, UpdatedAt: now}); err != nil {
					t.Fatal(err)
				}
				if err := q.enqueue(id); err != nil {
					t.Fatal(err)
				}
				table := map[string]string{"zotero": "zotero_import_queue", "refimport": "refimport_queue"}[q.name]
				if _, err := DB.Exec(`UPDATE `+table+` SET enqueued_at = TIMESTAMPTZ '2001-01-01' + $2 * INTERVAL '1 second' WHERE job_id = $1`, id, i); err != nil {
					t.Fatal(err)
				}
			}
			t.Cleanup(func() {
				for _, id := range ids {
					_, _ = DB.Exec(`DELETE FROM jobs WHERE id = $1`, id)
				}
			})
			claimOne := func(want string) {
				t.Helper()
				got, err := q.claim(1)
				if err != nil {
					t.Fatal(err)
				}
				if want == "" {
					for _, id := range got {
						for _, mine := range ids {
							if id == mine {
								t.Fatalf("claimed %s, want nothing of this test's", id)
							}
						}
					}
					return
				}
				if len(got) != 1 || got[0] != want {
					t.Fatalf("claimed %v, want [%s]", got, want)
				}
			}
			claimOne(ids[0]) // the busy account's first import
			claimOne(ids[2]) // not its second: the other account's
			claimOne("")     // the second waits while the first runs
			if err := q.del(ids[0]); err != nil {
				t.Fatal(err)
			}
			claimOne(ids[1]) // and runs once the first is done
		})
	}
}

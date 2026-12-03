package db

import (
	"testing"
)

// TestFailedJobsDismiss lists an undismissed failure and drops it once
// dismissed, while the reason tally still counts it.
func TestFailedJobsDismiss(t *testing.T) {
	requireTestDB(t)
	const id = "00000000-0000-4000-8000-0000000000b1"
	DB.Exec(`DELETE FROM jobs WHERE id = $1`, id)
	t.Cleanup(func() { DB.Exec(`DELETE FROM jobs WHERE id = $1`, id) })
	if _, err := DB.Exec(`INSERT INTO jobs (id, user_id, type, status, error_message, extra, updated_at)
		VALUES ($1, 'u@example.org', 'pdf', 'failed', E'encrypted PDF\ndetail', '{"file_name":"a.pdf"}', NOW())`, id); err != nil {
		t.Fatal(err)
	}
	listed := func() *FailedJob {
		h, err := GetIngestHealth(30, 500)
		if err != nil {
			t.Fatal(err)
		}
		for i := range h.Failed {
			if h.Failed[i].ID == id {
				return &h.Failed[i]
			}
		}
		return nil
	}
	j := listed()
	if j == nil || j.Error != "encrypted PDF" {
		t.Fatalf("listed = %+v", j)
	}
	if n, err := DismissFailedJobs([]string{id}); err != nil || n != 1 {
		t.Fatalf("dismiss = %d, %v", n, err)
	}
	if listed() != nil {
		t.Fatal("dismissed job is still listed")
	}
	if n, _ := DismissFailedJobs([]string{id}); n != 0 {
		t.Fatalf("second dismiss marked %d", n)
	}
}

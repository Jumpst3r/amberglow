package db

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

// Purging failed jobs hands back the uploads they staged, so they can be
// deleted, except one that a paper or another job (a retry) still uses.
func TestPurgeFailedJobsReturnsTheUploadsNothingElseUses(t *testing.T) {
	requireTestDB(t)
	const user = "staged-purge@example.com"
	tag := uuid.NewString()[:8]
	name := func(s string) string { return "staged-" + tag + "-" + s }
	cleanup := func() {
		DB.Exec(`DELETE FROM jobs WHERE user_id = $1`, user)
		DB.Exec(`DELETE FROM documents WHERE user_id = $1`, user)
	}
	cleanup()
	t.Cleanup(cleanup)

	job := func(status, blobName, filePath string, age time.Duration) string {
		t.Helper()
		var id string
		if err := DB.QueryRow(`
			INSERT INTO jobs (user_id, type, status, extra, updated_at)
			VALUES ($1, 'pdf', $2, jsonb_build_object('blob_name', $3::text, 'file_path', $4::text), NOW() - $5::interval)
			RETURNING id`, user, status, blobName, filePath, age.String()).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	old := time.Hour
	job("failed", name("lone"), "/nonexistent/"+name("lone.pdf"), old)
	job("failed", name("retried"), "", old)
	job("queued", name("retried"), "", 0) // the retry, reusing the upload
	job("failed", name("became-paper"), "", old)
	if _, err := DB.Exec(`INSERT INTO documents (user_id, file_name, pdf_blob_name) VALUES ($1, 'x.pdf', $2)`, user, name("became-paper")); err != nil {
		t.Fatal(err)
	}
	zotero := job("failed", "", "", old)
	if _, err := DB.Exec(`INSERT INTO zotero_import_queue (job_id, blob_name) VALUES ($1, $2)`, zotero, name("zotero")); err != nil {
		t.Fatal(err)
	}
	recent := job("failed", name("recent"), "", 0)

	n, staged, err := PurgeFailedJobs(15 * time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if n < 4 {
		t.Errorf("purged %d jobs, want at least the 4 old failed ones", n)
	}
	blobs := map[string]bool{}
	files := map[string]bool{}
	for _, f := range staged {
		blobs[f.BlobName] = true
		files[f.FilePath] = true
	}
	for _, want := range []string{name("lone"), name("zotero")} {
		if !blobs[want] {
			t.Errorf("staged upload %s of a purged job not returned", want)
		}
	}
	if !files["/nonexistent/"+name("lone.pdf")] {
		t.Errorf("staged file of a purged job not returned")
	}
	for _, keep := range []string{name("retried"), name("became-paper"), name("recent")} {
		if blobs[keep] {
			t.Errorf("staged upload %s returned for deletion while still in use", keep)
		}
	}
	var left int
	if err := DB.QueryRow(`SELECT COUNT(*) FROM jobs WHERE id = $1`, recent).Scan(&left); err != nil || left != 1 {
		t.Errorf("a recently failed job was purged (%d left, %v)", left, err)
	}
}

// Purging stale unconfirmed uploads hands back their staged PDFs.
func TestPurgeStalePendingUploadsReturnsTheirPDFs(t *testing.T) {
	requireTestDB(t)
	const user = "staged-pending@example.com"
	DB.Exec(`DELETE FROM pending_uploads WHERE user_id = $1`, user)
	t.Cleanup(func() { DB.Exec(`DELETE FROM pending_uploads WHERE user_id = $1`, user) })
	tag := uuid.NewString()
	if err := InsertPendingUpload(PendingUpload{Token: "old-" + tag, UserID: user, FileName: "a.pdf", BlobName: "pending-old-" + tag, CreatedAt: time.Now().Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := InsertPendingUpload(PendingUpload{Token: "new-" + tag, UserID: user, FileName: "b.pdf", BlobName: "pending-new-" + tag, CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	staged, err := PurgeStalePendingUploads(30 * time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	var gotOld, gotNew bool
	for _, f := range staged {
		gotOld = gotOld || f.BlobName == "pending-old-"+tag
		gotNew = gotNew || f.BlobName == "pending-new-"+tag
	}
	if !gotOld || gotNew {
		t.Errorf("returned the stale upload: %v, the fresh one: %v; want true, false", gotOld, gotNew)
	}
}

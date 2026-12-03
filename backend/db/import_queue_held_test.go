package db

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestHeldImportsAreNotClaimed(t *testing.T) {
	requireTestDB(t)
	now := time.Now()
	zid, rid := uuid.New().String(), uuid.New().String()
	for _, j := range []JobRow{
		{ID: zid, UserID: "held-test@example.com", Type: "zotero-import", Status: "paused", Extra: map[string]any{}, StartedAt: now, UpdatedAt: now},
		{ID: rid, UserID: "held-test@example.com", Type: "refimport", Status: "paused", Extra: map[string]any{}, StartedAt: now, UpdatedAt: now},
	} {
		if _, err := InsertJob(j); err != nil {
			t.Fatalf("insert job: %v", err)
		}
	}
	t.Cleanup(func() { _, _ = DB.Exec(`DELETE FROM jobs WHERE id IN ($1, $2)`, zid, rid) })

	if err := EnqueueZoteroImport(zid, "", "/tmp/x.zip"); err != nil {
		t.Fatal(err)
	}
	if err := EnqueueRefImport(rid, "", "/tmp/x.bib", "", ""); err != nil {
		t.Fatal(err)
	}
	if err := HoldZoteroImport(zid); err != nil {
		t.Fatal(err)
	}
	if err := HoldRefImport(rid); err != nil {
		t.Fatal(err)
	}
	if items, err := ClaimZoteroImportBatch(10, "test"); err != nil || len(items) != 0 {
		t.Fatalf("held Zotero import claimed: %v %v", items, err)
	}
	if items, err := ClaimRefImportBatch(10, "test"); err != nil || len(items) != 0 {
		t.Fatalf("held ref import claimed: %v %v", items, err)
	}

	// Expiry sees it once its job is old enough, and not before.
	if ids, err := ListExpiredHeldZoteroImports(time.Hour); err != nil || len(ids) != 0 {
		t.Fatalf("fresh hold listed as expired: %v %v", ids, err)
	}
	if _, err := DB.Exec(`UPDATE jobs SET updated_at = NOW() - INTERVAL '4 days' WHERE id = $1`, zid); err != nil {
		t.Fatal(err)
	}
	if ids, err := ListExpiredHeldZoteroImports(72 * time.Hour); err != nil || len(ids) != 1 || ids[0] != zid {
		t.Fatalf("expired hold not listed: %v %v", ids, err)
	}

	if err := UnholdZoteroImport(zid); err != nil {
		t.Fatal(err)
	}
	if err := UnholdRefImport(rid); err != nil {
		t.Fatal(err)
	}
	if items, err := ClaimZoteroImportBatch(10, "test"); err != nil || len(items) != 1 {
		t.Fatalf("released Zotero import not claimed: %v %v", items, err)
	}
	if items, err := ClaimRefImportBatch(10, "test"); err != nil || len(items) != 1 {
		t.Fatalf("released ref import not claimed: %v %v", items, err)
	}
	if err := TouchZoteroImportClaim(zid); err != nil {
		t.Fatal(err)
	}
}

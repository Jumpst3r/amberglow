package db

import (
	"testing"
	"time"
)

// The client compares the X-Library-Version sent with the list against what
// /documents/version returns, as strings. ListDocumentsWithVersion derives it
// from the listed rows; it must match GetLibraryVersion exactly.
func TestListDocumentsWithVersionMatchesGetLibraryVersion(t *testing.T) {
	requireTestDB(t)
	ids := nestTree(t)

	empty, v, err := ListDocumentsWithVersion(nestOwner)
	if err != nil {
		t.Fatalf("empty library: %v", err)
	}
	want, err := GetLibraryVersion(nestOwner)
	if err != nil {
		t.Fatalf("GetLibraryVersion: %v", err)
	}
	if v != want || len(empty) != 0 {
		t.Fatalf("empty library: version %+v, want %+v", v, want)
	}

	seedNestedDoc(t, "66666666-0000-0000-0000-000000000001", "One", ids["thesis"])
	seedNestedDoc(t, "66666666-0000-0000-0000-000000000002", "Two", ids["seminal"])
	// Fractional seconds of different widths, the case a string max could
	// get wrong if the format were not fixed-width up to the fraction.
	if _, err := DB.Exec(`UPDATE documents SET updated_at = $2 WHERE id = $1`,
		"66666666-0000-0000-0000-000000000001", time.Date(2026, 1, 2, 3, 4, 5, 500_000_000, time.UTC)); err != nil {
		t.Fatal(err)
	}
	if _, err := DB.Exec(`UPDATE documents SET updated_at = $2 WHERE id = $1`,
		"66666666-0000-0000-0000-000000000002", time.Date(2026, 1, 2, 3, 4, 5, 450_000_000, time.UTC)); err != nil {
		t.Fatal(err)
	}
	// A collaborator's upload into a collection the owner holds is listed too.
	if _, err := DB.Exec(`
		INSERT INTO documents (id, file_name, description, authors, user_id, user_name, collection, collection_id, page_count)
		VALUES ('66666666-0000-0000-0000-000000000003', 'c.pdf', 'C', 'A', $1, 'Other', 'Thesis', $2, 1)`,
		nestOther, ids["thesis"]); err != nil {
		t.Fatal(err)
	}
	fileFixtureDocument(t, "66666666-0000-0000-0000-000000000003", ids["thesis"])
	if _, err := DB.Exec(`UPDATE documents SET updated_at = '2026-01-02 03:04:05' WHERE id = '66666666-0000-0000-0000-000000000003'`); err != nil {
		t.Fatal(err)
	}

	docs, v, err := ListDocumentsWithVersion(nestOwner)
	if err != nil {
		t.Fatalf("ListDocumentsWithVersion: %v", err)
	}
	want, err = GetLibraryVersion(nestOwner)
	if err != nil {
		t.Fatalf("GetLibraryVersion: %v", err)
	}
	if v != want {
		t.Errorf("version from the list %+v, GetLibraryVersion %+v", v, want)
	}
	if len(docs) != 3 || v.Count != 3 {
		t.Errorf("listed %d docs, version count %d, want 3", len(docs), v.Count)
	}
	if v.UpdatedAt != "2026-01-02 03:04:05.5" {
		t.Errorf("latest updated_at = %q", v.UpdatedAt)
	}
}

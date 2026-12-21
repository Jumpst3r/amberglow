package db

import "testing"

func TestDocumentLicenseRecordAndRecheck(t *testing.T) {
	requireTestDB(t)
	const (
		userID  = "license-test@example.com"
		docID   = "1c0e0001-0000-4000-8000-000000000001"
		trashed = "1c0e0001-0000-4000-8000-000000000002"
		absent  = "1c0e0001-0000-4000-8000-000000000003"
	)
	defer DB.Exec(`DELETE FROM documents WHERE user_id = $1`, userID)
	for _, id := range []string{docID, trashed} {
		if _, err := DB.Exec(`
			INSERT INTO documents (id, file_name, description, user_id, user_name, doi, created_at)
			VALUES ($1, 'p.pdf', 'A paper', $2, 'T', '10.1/x', NOW() - INTERVAL '1 hour')`, id, userID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := DB.Exec(`UPDATE documents SET deleted_at = NOW() WHERE id = $1`, trashed); err != nil {
		t.Fatal(err)
	}

	pending, err := DocumentsNeedingLicense(1000, 60)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, p := range pending {
		found[p.DocID] = true
	}
	if !found[docID] || found[trashed] {
		t.Errorf("needing licence: %v", found)
	}

	if err := SetDocumentLicense(docID, "cc-by", "http://creativecommons.org/licenses/by/4.0/", "unpaywall"); err != nil {
		t.Fatal(err)
	}
	got, err := DocumentLicenses([]string{docID, trashed, absent, "not-a-uuid"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 || got[0].License != "cc-by" || !got[0].Checked || got[0].Title != "A paper" || !got[0].Lookupable {
		t.Fatalf("got %+v", got)
	}
	for _, g := range got[1:] {
		if !g.Missing {
			t.Errorf("%s should be missing: %+v", g.DocID, g)
		}
	}
	doc, err := GetDocument(docID)
	if err != nil || doc.License != "cc-by" || doc.LicenseSource != "unpaywall" {
		t.Fatalf("GetDocument: %+v %v", doc, err)
	}

	// The same DOI written again keeps the licence; a new one clears it.
	if _, err := DB.Exec(`UPDATE documents SET doi = '10.1/x' WHERE id = $1`, docID); err != nil {
		t.Fatal(err)
	}
	if got, _ := DocumentLicenses([]string{docID}); got[0].License != "cc-by" {
		t.Errorf("unchanged DOI cleared the licence: %+v", got[0])
	}
	if _, err := DB.Exec(`UPDATE documents SET doi = '10.1/y' WHERE id = $1`, docID); err != nil {
		t.Fatal(err)
	}
	if got, _ := DocumentLicenses([]string{docID}); got[0].License != "" || got[0].Checked {
		t.Errorf("new DOI should clear the licence: %+v", got[0])
	}
}

func TestDocumentsNeedingLicenseSharedFirst(t *testing.T) {
	requireTestDB(t)
	const (
		userID = "license-priority@example.com"
		older  = "1c0e0001-0000-4000-8000-000000000011"
		newer  = "1c0e0001-0000-4000-8000-000000000012"
	)
	cleanup := func() {
		DB.Exec(`DELETE FROM conversations WHERE user_email = $1`, userID)
		DB.Exec(`DELETE FROM documents WHERE user_id = $1`, userID)
	}
	cleanup()
	t.Cleanup(cleanup)
	// Far in the future so they head the newest-first order over any other
	// test's rows; only the shared link should put the older one first.
	for id, age := range map[string]string{older: "1 day", newer: "1 hour"} {
		if _, err := DB.Exec(`
			INSERT INTO documents (id, file_name, user_id, user_name, doi, created_at)
			VALUES ($1, 'p.pdf', $2, 'T', '10.1/x', NOW() + INTERVAL '1000 years' - $3::interval)`, id, userID, age); err != nil {
			t.Fatal(err)
		}
	}
	first := func() string {
		got, err := DocumentsNeedingLicense(1, -32_000_000_000) // min age negative: reach the future-dated rows
		if err != nil || len(got) != 1 {
			t.Fatalf("got %v %v", got, err)
		}
		return got[0].DocID
	}
	if got := first(); got != newer {
		t.Fatalf("without a link the newest comes first, got %s", got)
	}

	var convID string
	if err := DB.QueryRow(`INSERT INTO conversations (id, user_email, query, sources)
		VALUES (gen_random_uuid(), $1, 'q', $2) RETURNING id`, userID,
		`[{"doc_id":"`+older+`"}]`).Scan(&convID); err != nil {
		t.Fatal(err)
	}
	link, err := CreateConversationShareLink(convID, userID, "tok-license-"+convID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := first(); got != older {
		t.Errorf("a paper behind a live link should come first, got %s", got)
	}
	if err := RevokeConversationShareLink(link.ID, userID); err != nil {
		t.Fatal(err)
	}
	if got := first(); got != newer {
		t.Errorf("a revoked link should not count, got %s", got)
	}

	if ok, err := SetDocumentLicenseByAdmin(older, "cc-by", ""); err != nil || !ok {
		t.Fatal(ok, err)
	}
	got, _ := DocumentLicenses([]string{older})
	if got[0].License != "cc-by" || !got[0].Checked {
		t.Errorf("admin licence: %+v", got[0])
	}
	if ok, _ := SetDocumentLicenseByAdmin("1c0e0001-0000-4000-8000-0000000000ff", "cc-by", ""); ok {
		t.Error("unknown document should report false")
	}
}

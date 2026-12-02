package db

import (
	"errors"
	"testing"
)

func seedCitationKeyFixture(t *testing.T) (owner, other string, ids []string, cleanup func()) {
	t.Helper()
	owner, other = "keys-owner@example.com", "keys-other@example.com"
	ids = []string{
		"bbbbbbbb-0000-0000-0000-000000000001",
		"bbbbbbbb-0000-0000-0000-000000000002",
		"bbbbbbbb-0000-0000-0000-000000000003",
	}
	users := []string{owner, owner, other}
	for i, id := range ids {
		if _, err := DB.Exec(`
			INSERT INTO documents (id, file_name, description, authors, user_id, user_name, venue, pub_year, pages)
			VALUES ($1::uuid, $1::text || '.pdf', 'Paper', 'Ann Lee', $2, 'Test', '', '', 'kept')`, id, users[i]); err != nil {
			t.Fatalf("seed %s: %v", id, err)
		}
	}
	return owner, other, ids, func() {
		DB.Exec(`DELETE FROM documents WHERE user_id IN ($1, $2)`, owner, other)
	}
}

func TestClaimCitationKey(t *testing.T) {
	requireTestDB(t)
	owner, other, ids, cleanup := seedCitationKeyFixture(t)
	defer cleanup()

	got, err := ClaimCitationKey(ids[0], owner, "lee2020paper")
	if err != nil || got != "lee2020paper" {
		t.Fatalf("first claim = %q, %v", got, err)
	}
	// The same key for another of the owner's papers is refused…
	if _, err := ClaimCitationKey(ids[1], owner, "lee2020paper"); !errors.Is(err, ErrCitationKeyTaken) {
		t.Errorf("duplicate claim err = %v, want ErrCitationKeyTaken", err)
	}
	// …but another library may use it.
	if got, err := ClaimCitationKey(ids[2], other, "lee2020paper"); err != nil || got != "lee2020paper" {
		t.Errorf("other owner's claim = %q, %v", got, err)
	}
	// A paper that already has a key keeps it, and says so.
	if got, err := ClaimCitationKey(ids[0], owner, "something-else"); err != nil || got != "lee2020paper" {
		t.Errorf("re-claim = %q, %v, want the existing key", got, err)
	}

	inUse, err := CitationKeysInUse(owner)
	if err != nil || len(inUse) != 1 || !inUse["lee2020paper"] {
		t.Errorf("CitationKeysInUse = %v, %v", inUse, err)
	}

	// An edit through UpdateDocumentFields hits the same index.
	err = UpdateDocumentFields(ids[1], map[string]string{"citation_key": "lee2020paper"})
	if !IsUniqueViolation(err) {
		t.Errorf("UpdateDocumentFields duplicate err = %v, want a unique violation", err)
	}
	if err := UpdateDocumentFields(ids[1], map[string]string{"citation_key": "lee2020b"}); err != nil {
		t.Errorf("UpdateDocumentFields: %v", err)
	}
	doc, err := GetDocument(ids[1])
	if err != nil || doc.CitationKey != "lee2020b" {
		t.Errorf("GetDocument citation_key = %q, %v", doc.CitationKey, err)
	}
}

func TestFillEmptyDocumentFieldsAndRawCSL(t *testing.T) {
	requireTestDB(t)
	owner, _, ids, cleanup := seedCitationKeyFixture(t)
	defer cleanup()

	if err := FillEmptyDocumentFields(ids[0], map[string]string{
		"venue": "Nature", "pub_year": "2015", "pages": "436-444", "description": "not fillable",
	}); err != nil {
		t.Fatalf("FillEmptyDocumentFields: %v", err)
	}
	if err := SetDocumentRawCSL(ids[0], `{"type":"article-journal"}`); err != nil {
		t.Fatalf("SetDocumentRawCSL: %v", err)
	}
	docs, err := ListDocumentsForCitationByUser(owner)
	if err != nil {
		t.Fatalf("ListDocumentsForCitationByUser: %v", err)
	}
	var d *Document
	for i := range docs {
		if docs[i].ID == ids[0] {
			d = &docs[i]
		}
	}
	if d == nil {
		t.Fatalf("document %s missing from %+v", ids[0], docs)
	}
	if d.Venue != "Nature" || d.PubYear != "2015" {
		t.Errorf("venue/year = %q %q, want the filled values", d.Venue, d.PubYear)
	}
	if d.Pages != "kept" || d.Description != "Paper" {
		t.Errorf("pages/description = %q %q, want them untouched", d.Pages, d.Description)
	}
	if d.RawCSL != `{"type":"article-journal"}` || d.UserID != owner {
		t.Errorf("raw_csl = %q, user_id = %q", d.RawCSL, d.UserID)
	}
}

package db

import "testing"

// ListTagsForDocuments feeds every library load; it takes the ids as one
// array parameter and has to group tags per document, sorted by name.
func TestListTagsForDocuments(t *testing.T) {
	requireTestDB(t)
	const user = "tags-batch@example.com"
	docs := []string{
		"55555555-0000-0000-0000-000000000001",
		"55555555-0000-0000-0000-000000000002",
		"55555555-0000-0000-0000-000000000003",
	}
	for _, id := range docs {
		if _, err := DB.Exec(`
			INSERT INTO documents (id, file_name, description, authors, user_id, user_name)
			VALUES ($1, 't.pdf', 'T', 'A', $2, 'T')`, id, user); err != nil {
			t.Fatalf("seeding %s: %v", id, err)
		}
	}
	t.Cleanup(func() {
		DB.Exec(`DELETE FROM documents WHERE user_id = $1`, user)
		DB.Exec(`DELETE FROM tags WHERE user_id = $1`, user)
	})
	zeta, err := GetOrCreateTag(user, "zeta", "#000000")
	if err != nil {
		t.Fatalf("tag: %v", err)
	}
	alpha, err := GetOrCreateTag(user, "alpha", "#ffffff")
	if err != nil {
		t.Fatalf("tag: %v", err)
	}
	if err := SetDocumentTags(docs[0], []string{zeta.ID, alpha.ID}); err != nil {
		t.Fatalf("SetDocumentTags: %v", err)
	}
	if err := SetDocumentTags(docs[1], []string{zeta.ID}); err != nil {
		t.Fatalf("SetDocumentTags: %v", err)
	}

	got, err := ListTagsForDocuments(user, docs)
	if err != nil {
		t.Fatalf("ListTagsForDocuments: %v", err)
	}
	if n := len(got[docs[0]]); n != 2 || got[docs[0]][0].Name != "alpha" || got[docs[0]][1].Name != "zeta" {
		t.Errorf("doc 0 tags = %+v, want alpha then zeta", got[docs[0]])
	}
	if n := len(got[docs[1]]); n != 1 || got[docs[1]][0].ID != zeta.ID {
		t.Errorf("doc 1 tags = %+v", got[docs[1]])
	}
	if _, ok := got[docs[2]]; ok {
		t.Errorf("untagged doc should be absent, got %+v", got[docs[2]])
	}
	if empty, err := ListTagsForDocuments(user, nil); err != nil || empty != nil {
		t.Errorf("no ids: %v, %v", empty, err)
	}
}

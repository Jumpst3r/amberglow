package db

import "testing"

// A document stored without embedding says why on both the detail read and
// the library list, and the reason clears once it is embedded.
func TestDocumentEmbeddingSkipped(t *testing.T) {
	requireTestDB(t)
	const user = "embedding-skipped-user"
	const id = "bbbbbbbb-0000-0000-0000-000000000001"
	t.Cleanup(func() { _, _ = DB.Exec(`DELETE FROM documents WHERE user_id = $1`, user) })
	if _, err := DB.Exec(`INSERT INTO documents (id, file_name, description, authors, user_id, user_name)
		VALUES ($1, 'spec.pdf', 'A long standard', '', $2, 'Test')`, id, user); err != nil {
		t.Fatal(err)
	}

	if err := SetDocumentEmbeddingSkipped(id, EmbeddingSkippedTooLarge); err != nil {
		t.Fatal(err)
	}
	d, err := GetDocument(id)
	if err != nil {
		t.Fatal(err)
	}
	if d.EmbeddingSkipped != EmbeddingSkippedTooLarge {
		t.Errorf("GetDocument: embedding_skipped = %q, want %q", d.EmbeddingSkipped, EmbeddingSkippedTooLarge)
	}
	docs, _, err := ListDocumentsWithVersion(user)
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 1 || docs[0].EmbeddingSkipped != EmbeddingSkippedTooLarge {
		t.Errorf("ListDocumentsWithVersion: got %+v", docs)
	}

	if err := SetDocumentEmbeddingSkipped(id, ""); err != nil {
		t.Fatal(err)
	}
	if d, err = GetDocument(id); err != nil {
		t.Fatal(err)
	}
	if d.EmbeddingSkipped != "" {
		t.Errorf("after clearing: embedding_skipped = %q", d.EmbeddingSkipped)
	}
}

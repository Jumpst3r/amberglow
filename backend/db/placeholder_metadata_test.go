package db

import "testing"

// The first-page metadata replaces only what the import put there: a title
// the owner retyped while the PDF was processing, or authors they filled in,
// stay as they are.
func TestReplacePlaceholderMetadata(t *testing.T) {
	requireTestDB(t)
	const user = "placeholder-meta-user"
	const untouched = "aaaaaaaa-0000-0000-0000-000000000001"
	const edited = "aaaaaaaa-0000-0000-0000-000000000002"
	t.Cleanup(func() { _, _ = DB.Exec(`DELETE FROM documents WHERE user_id = $1`, user) })
	for _, row := range []struct{ id, title, authors string }{
		{untouched, "ts_123041v160400p", ""},
		{edited, "My own title", "Jane Doe"},
	} {
		if _, err := DB.Exec(`INSERT INTO documents (id, file_name, description, authors, user_id, user_name)
			VALUES ($1, 'x.pdf', $2, $3, $4, 'Test')`, row.id, row.title, row.authors, user); err != nil {
			t.Fatal(err)
		}
	}

	for _, id := range []string{untouched, edited} {
		if err := ReplacePlaceholderMetadata(id, "ts_123041v160400p", "Cell Broadcast Service", "3GPP", "16.4.0", false); err != nil {
			t.Fatal(err)
		}
	}
	if err := SetDocumentItemType(untouched, "webpage"); err != nil {
		t.Fatal(err)
	}
	if err := SetDocumentPDFOrigin(untouched, PDFOriginWebSnapshot); err != nil {
		t.Fatal(err)
	}

	d, err := GetDocument(untouched)
	if err != nil {
		t.Fatal(err)
	}
	if d.Description != "Cell Broadcast Service" || d.Authors != "3GPP" || d.Version != "16.4.0" || d.ItemType != "webpage" || d.PDFOrigin != PDFOriginWebSnapshot {
		t.Errorf("placeholder row: title=%q authors=%q version=%q type=%q", d.Description, d.Authors, d.Version, d.ItemType)
	}
	e, err := GetDocument(edited)
	if err != nil {
		t.Fatal(err)
	}
	if e.Description != "My own title" || e.Authors != "Jane Doe" {
		t.Errorf("edited row overwritten: title=%q authors=%q", e.Description, e.Authors)
	}
}

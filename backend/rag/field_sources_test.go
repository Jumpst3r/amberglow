package rag

import (
	"context"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// What a job wrote from a read of the pages is recorded as such; a value the
// row already had from elsewhere is not.
func TestMarkInferredSources(t *testing.T) {
	requireCrossrefTestDB(t)
	const owner = "mark-sources@example.com"
	const id = "abababab-0000-0000-0000-000000000001"
	t.Cleanup(func() { db.DB.Exec(`DELETE FROM documents WHERE user_id = $1`, owner) })
	if _, err := db.DB.Exec(`INSERT INTO documents (id, file_name, description, authors, user_id, user_name, publisher)
		VALUES ($1, 'a.pdf', 'Imported title', 'Imported Author', $2, 'T', 'Imported Press')`, id, owner); err != nil {
		t.Fatal(err)
	}
	meta := Metadata{
		DocID: id, ItemType: "book", WorkInference: db.WorkInferenceOK,
		Publisher: "Other Press", PubDate: "2019-05", ISBN: "9780262035613",
		WorkExtra: map[string]string{"publisher-place": "Cambridge", "event-title": "not a book's"},
	}
	fillInferredWork(context.Background(), "test", meta)
	markInferredSources(context.Background(), "test", meta)

	d, err := db.GetDocument(id)
	if err != nil {
		t.Fatal(err)
	}
	if d.Publisher != "Imported Press" || d.FieldSources["publisher"] != "" {
		t.Errorf("an imported publisher was replaced or marked: %q %v", d.Publisher, d.FieldSources)
	}
	for _, k := range []string{"pub_date", "pub_year", "ISBN", "publisher-place"} {
		if d.FieldSources[k] != db.FieldSourcePDF {
			t.Errorf("%s not marked as read off the pages: %v", k, d.FieldSources)
		}
	}
	if d.WorkFields["event-title"] != "" {
		t.Errorf("a field books do not have was stored: %v", d.WorkFields)
	}
	if d.FieldSources["description"] != "" {
		t.Errorf("a title nobody read was marked: %v", d.FieldSources)
	}
}

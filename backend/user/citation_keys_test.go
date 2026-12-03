package user

import (
	"testing"

	"github.com/Jumpst3r/amberglow/backend/bibgen"
	"github.com/Jumpst3r/amberglow/backend/db"
)

// A key, once assigned, survives later edits to the title, authors and year,
// and no two papers in one library share one.
func TestAssignCitationKeys(t *testing.T) {
	requireTestDB(t)
	owner, other := "assign-keys@example.com", "assign-keys-other@example.com"
	seed := []struct{ id, user, title, authors, year, rawBibtex string }{
		{"dddddddd-0000-0000-0000-000000000001", owner, "Attention Is All You Need", "Ashish Vaswani", "2017", ""},
		{"dddddddd-0000-0000-0000-000000000002", owner, "Attention Mechanisms Revisited", "Ashish Vaswani", "2017", ""},
		{"dddddddd-0000-0000-0000-000000000003", owner, "Imported", "Ann Lee", "2020", "@article{MyOwnKey2020, year = {2020}}"},
		{"dddddddd-0000-0000-0000-000000000004", other, "Shared With Owner", "Bo Chen", "2021", ""},
	}
	for _, s := range seed {
		if _, err := db.DB.Exec(`
			INSERT INTO documents (id, file_name, description, authors, pub_year, raw_bibtex, user_id, user_name)
			VALUES ($1::uuid, 'x.pdf', $2, $3, $4, $5, $6, 'Test')`, s.id, s.title, s.authors, s.year, s.rawBibtex, s.user); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	defer db.DB.Exec(`DELETE FROM documents WHERE user_id IN ($1, $2)`, owner, other)

	load := func() []db.Document {
		var docs []db.Document
		for _, s := range seed {
			d, err := db.GetDocument(s.id)
			if err != nil {
				t.Fatal(err)
			}
			docs = append(docs, *d)
		}
		return docs
	}

	docs := load()
	AssignCitationKeys(owner, docs)
	want := []string{"vaswani2017attention", "vaswani2017attentiona", "MyOwnKey2020", ""}
	for i, d := range load() {
		if d.CitationKey != want[i] {
			t.Errorf("doc %d stored key = %q, want %q", i, d.CitationKey, want[i])
		}
	}
	// The requester's slice carries the keys too, so the export uses them.
	if docs[1].CitationKey != "vaswani2017attentiona" {
		t.Errorf("in-memory key = %q", docs[1].CitationKey)
	}
	// Another owner's paper is rendered with its computed key, not written.
	if got := bibgen.FromDocument(docs[3]).Key; got != "chen2021shared" {
		t.Errorf("shared paper key = %q", got)
	}

	// Editing the title, authors and year does not move the key.
	if err := db.UpdateDocumentFields(seed[0].id, map[string]string{"description": "Completely New Title", "pub_year": "2018"}); err != nil {
		t.Fatal(err)
	}
	again := load()
	AssignCitationKeys(owner, again)
	if got := bibgen.FromDocument(again[0]).Key; got != "vaswani2017attention" {
		t.Errorf("key after edits = %q, want it unchanged", got)
	}
}

package bibgen

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

func author(given, family string) db.Creator {
	return db.Creator{Role: db.RoleAuthor, Given: given, Family: family}
}

func editor(given, family string) db.Creator {
	return db.Creator{Role: db.RoleEditor, Given: given, Family: family}
}

// An edited volume must credit its editors as editors. Before the creators
// table there was one author column, so the editors came out of every format as
// the people who wrote the book.
func TestEditedVolumeEmitsEditors(t *testing.T) {
	doc := db.Document{
		Description: "Handbook of Cryptography",
		Publisher:   "MIT Press",
		PubYear:     "2019",
		VenueType:   "book",
		Creators: []db.Creator{
			editor("Alice", "Smith"),
			editor("Bob", "Jones"),
		},
	}

	r := FromDocument(doc)
	if len(r.Authors) != 0 {
		t.Errorf("Authors = %+v, want none", r.Authors)
	}
	if len(r.Editors) != 2 {
		t.Fatalf("Editors = %+v, want 2", r.Editors)
	}

	bib := r.BibTeX()
	if !strings.Contains(bib, "editor    = {Smith, Alice and Jones, Bob}") {
		t.Errorf("BibTeX has no editor field:\n%s", bib)
	}
	if strings.Contains(bib, "author") {
		t.Errorf("BibTeX credits an author for an edited volume:\n%s", bib)
	}

	ris := r.RIS()
	if !strings.Contains(ris, "ED  - Smith, Alice") {
		t.Errorf("RIS has no ED editor tag:\n%s", ris)
	}
	if strings.Contains(ris, "AU  - ") {
		t.Errorf("RIS credits an author for an edited volume:\n%s", ris)
	}

	item := r.CSL()
	if len(item.Author) != 0 {
		t.Errorf("CSL author = %+v, want none", item.Author)
	}
	if len(item.Editor) != 2 || item.Editor[0].Family != "Smith" {
		t.Errorf("CSL editor = %+v", item.Editor)
	}

	if len(r.credit()) != 2 {
		t.Errorf("an edited volume must still sort and cite under its editors")
	}
}

// "World Health Organization" is one name, not a first name and a surname.
func TestInstitutionalAuthorRoundTrips(t *testing.T) {
	doc := db.Document{
		Description: "Global Report on Something",
		PubYear:     "2021",
		Creators: []db.Creator{
			{Role: db.RoleAuthor, Literal: "World Health Organization"},
		},
	}

	r := FromDocument(doc)
	if len(r.Authors) != 1 || !r.Authors[0].IsLiteral() {
		t.Fatalf("Authors = %+v, want one literal name", r.Authors)
	}

	// Double braces stop BibTeX reordering it into "Organization, World Health".
	bib := r.BibTeX()
	if !strings.Contains(bib, "author    = {{World Health Organization}}") {
		t.Errorf("BibTeX literal author not brace-protected:\n%s", bib)
	}
	if ris := r.RIS(); !strings.Contains(ris, "AU  - World Health Organization\n") {
		t.Errorf("RIS mangled the literal name:\n%s", ris)
	}

	b, err := json.Marshal(r.CSL())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"literal":"World Health Organization"`) {
		t.Errorf("CSL-JSON = %s, want a literal name", b)
	}
}

// A mononym has no given name to initialise, and must not be rendered with a
// dangling comma or an empty initial.
func TestMononymStaysWhole(t *testing.T) {
	r := FromDocument(db.Document{
		Description: "Republic",
		PubYear:     "-380",
		Creators:    []db.Creator{author("", "Plato")},
	})

	if got := r.Authors[0].Inverted(); got != "Plato" {
		t.Errorf("Inverted = %q, want Plato", got)
	}
	if bib := r.BibTeX(); !strings.Contains(bib, "author    = {Plato}") {
		t.Errorf("BibTeX = %s", bib)
	}
	if item := r.CSL(); len(item.Author) != 1 || item.Author[0].Literal != "Plato" {
		t.Errorf("CSL author = %+v, want a literal Plato", item.Author)
	}
}

// The case the comma heuristic could never get right: a two-author list reads
// as one inverted name, and a three-author list only works by accident.
func TestCreatorsBeatTheCommaHeuristic(t *testing.T) {
	doc := db.Document{
		Description: "A Three-Author Paper",
		Authors:     "Alice Smith, Bob Jones, Carol White",
		Creators: []db.Creator{
			author("Alice", "Smith"), author("Bob", "Jones"), author("Carol", "White"),
		},
	}
	r := FromDocument(doc)
	if len(r.Authors) != 3 {
		t.Fatalf("Authors = %+v, want 3", r.Authors)
	}
	want := []string{"Smith, Alice", "Jones, Bob", "White, Carol"}
	for i, w := range want {
		if got := r.Authors[i].Inverted(); got != w {
			t.Errorf("author %d = %q, want %q", i, got, w)
		}
	}

	// And the two-author case the string could not express at all.
	two := FromDocument(db.Document{
		Description: "A Two-Author Paper",
		Authors:     "Alice Smith, Bob Jones",
		Creators:    []db.Creator{author("Alice", "Smith"), author("Bob", "Jones")},
	})
	if len(two.Authors) != 2 {
		t.Fatalf("Authors = %+v, want 2 — the string parse read this as one name", two.Authors)
	}
}

// Documents that predate the backfill have no creator rows, and must still
// export exactly as they did before.
func TestFallsBackToTheAuthorString(t *testing.T) {
	r := FromDocument(db.Document{
		Description: "Attention Is All You Need",
		Authors:     "Ashish Vaswani; Noam Shazeer",
		PubYear:     "2017",
	})
	if len(r.Authors) != 2 || r.Authors[0].Last != "Vaswani" {
		t.Fatalf("Authors = %+v", r.Authors)
	}
	if len(r.Editors) != 0 {
		t.Errorf("Editors = %+v, want none", r.Editors)
	}
}

// An entry cached from an upstream record that names only editors is an edited
// volume too, even before the backfill gives it rows.
func TestCachedEditorFieldIsNotAnAuthor(t *testing.T) {
	r := FromDocument(db.Document{
		Description: "Handbook of Cryptography",
		Authors:     "Alice Smith",
		RawBibtex: `@book{ed2019key,
  editor = {Smith, Alice},
  title = {{Handbook of Cryptography}},
  year = {2019}
}`,
	})
	if len(r.Authors) != 0 {
		t.Errorf("Authors = %+v, want none", r.Authors)
	}
	if len(r.Editors) != 1 || r.Editors[0].Last != "Smith" {
		t.Errorf("Editors = %+v", r.Editors)
	}
}

func TestCreatorsFromAuthorString(t *testing.T) {
	got := CreatorsFromAuthorString("Ashish Vaswani; Noam Shazeer", db.CreatorSourceParsed)
	if len(got) != 2 {
		t.Fatalf("got %+v", got)
	}
	for i, c := range got {
		if c.Position != i || c.Role != db.RoleAuthor || c.Source != db.CreatorSourceParsed {
			t.Errorf("creator %d = %+v", i, c)
		}
	}
	if got[0].Given != "Ashish" || got[0].Family != "Vaswani" {
		t.Errorf("first = %+v", got[0])
	}
	if n := CreatorsFromAuthorString("   ", db.CreatorSourceParsed); len(n) != 0 {
		t.Errorf("empty string yielded %+v", n)
	}
}

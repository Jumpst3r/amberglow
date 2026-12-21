package conversation

import (
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

const scopeWriter = "reuse-acl-writer@example.com"

// A chat about one paper runs as the paper's uploader, for any reader the
// shared rules let in (db.DocumentAccess), and refuses a trashed paper, a
// stranger and an unknown id.
func TestResolveSearchScopeSinglePaper(t *testing.T) {
	requireReuseTestDB(t)
	colA, colB := seedReuseFixture(t)

	for _, c := range []struct {
		name, caller, docID, want string
	}{
		{"owner", reuseOwner, reuseDocA, reuseOwner},
		{"reader of its collection", reuseReader, reuseDocA, reuseOwner},
		{"owner, paper in no collection", reuseOwner, reuseDocC, reuseOwner},
	} {
		got, scope, err := ResolveSearchScope(c.caller, c.docID, "")
		if err != nil || got != c.want || !scope.Empty() {
			t.Errorf("%s: got (%q, %+v, %v), want %q", c.name, got, scope, err, c.want)
		}
	}
	for _, c := range []struct{ name, caller, docID string }{
		{"stranger", "reuse-acl-stranger@example.com", reuseDocA},
		{"reader, paper outside the share", reuseReader, reuseDocC},
		{"unknown paper", reuseOwner, "2e05e000-0000-4000-8000-0000000000ff"},
	} {
		if got, _, err := ResolveSearchScope(c.caller, c.docID, ""); err == nil {
			t.Errorf("%s: searched as %q, want refusal", c.name, got)
		}
	}

	// A paper filed in a second, shared collection besides its primary one
	// is readable through that one too.
	if _, err := db.DB.Exec(`INSERT INTO document_collections (document_id, collection_id) VALUES ($1, $2)`, reuseDocC, colB); err != nil {
		t.Fatal(err)
	}
	if got, _, err := ResolveSearchScope(reuseReader, reuseDocC, ""); err != nil || got != reuseOwner {
		t.Errorf("reader through a secondary collection: got (%q, %v)", got, err)
	}

	// A collaborator's upload into the owner's collection is indexed under
	// the collaborator, so that is whom the search runs as, for both.
	const writerDoc = "2e05e000-0000-4000-8000-0000000000aa"
	if _, err := db.DB.Exec(`INSERT INTO collection_members (collection_id, user_id, permission) VALUES ($1, $2, 'write')`, colA, scopeWriter); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`INSERT INTO documents (id, file_name, user_id, user_name, collection_id) VALUES ($1, 'w.pdf', $2, 'W', $3)`, writerDoc, scopeWriter, colA); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DB.Exec(`DELETE FROM documents WHERE id = $1`, writerDoc) })
	if _, err := db.DB.Exec(`INSERT INTO document_collections (document_id, collection_id) VALUES ($1, $2)`, writerDoc, colA); err != nil {
		t.Fatal(err)
	}
	for _, caller := range []string{reuseOwner, scopeWriter, reuseReader} {
		if got, _, err := ResolveSearchScope(caller, writerDoc, ""); err != nil || got != scopeWriter {
			t.Errorf("%s on a collaborator's upload: got (%q, %v), want %q", caller, got, err, scopeWriter)
		}
	}

	// In the trash, the paper cannot be searched by anyone, owner included.
	if _, err := db.DB.Exec(`UPDATE documents SET deleted_at = NOW() WHERE id = $1`, reuseDocA); err != nil {
		t.Fatal(err)
	}
	for _, caller := range []string{reuseOwner, reuseReader} {
		if got, _, err := ResolveSearchScope(caller, reuseDocA, ""); err == nil {
			t.Errorf("%s searched a trashed paper as %q", caller, got)
		}
	}
}

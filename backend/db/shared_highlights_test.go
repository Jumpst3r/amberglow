package db

import (
	"slices"
	"testing"
)

// A reader sees the highlights of the people they share a collection holding
// the paper with, and no one else's: not those of members of another
// collection the paper is also in, not those of a member who has been
// removed, and not those of members of a sub-collection they did not join.
func TestListSharedHighlightsOnlyShowsTheReadersCollaborators(t *testing.T) {
	requireTestDB(t)
	const (
		owner    = "shared-hl-owner@example.com"
		member   = "shared-hl-member@example.com"
		peer     = "shared-hl-peer@example.com"
		stranger = "shared-hl-stranger@example.com" // member of another collection holding the paper
		removed  = "shared-hl-removed@example.com"
		above    = "shared-hl-above@example.com" // member of the parent collection only
	)
	users := []string{owner, member, peer, stranger, removed, above}
	cleanup := func() {
		for _, u := range users {
			DB.Exec(`DELETE FROM highlights WHERE user_id = $1`, u)
		}
		DB.Exec(`DELETE FROM collections WHERE owner_id = $1`, owner)
		DB.Exec(`DELETE FROM documents WHERE user_id = $1`, owner)
	}
	cleanup()
	t.Cleanup(cleanup)

	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, err := DB.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	parent, err := CreateCollection(owner, "Shared highlights parent")
	if err != nil {
		t.Fatal(err)
	}
	team, err := CreateCollectionUnder(owner, "Team", &parent.ID)
	if err != nil {
		t.Fatal(err)
	}
	other, err := CreateCollection(owner, "Other group")
	if err != nil {
		t.Fatal(err)
	}
	var doc string
	if err := DB.QueryRow(`INSERT INTO documents (user_id, file_name) VALUES ($1, 'x.pdf') RETURNING id`, owner).Scan(&doc); err != nil {
		t.Fatal(err)
	}
	mustExec(`INSERT INTO document_collections (document_id, collection_id) VALUES ($1, $2), ($1, $3)`, doc, team.ID, other.ID)
	mustExec(`INSERT INTO collection_members (collection_id, user_id, permission) VALUES ($1, $2, 'write'), ($1, $3, 'read'), ($1, $4, 'read')`, team.ID, member, peer, removed)
	mustExec(`INSERT INTO collection_members (collection_id, user_id, permission) VALUES ($1, $2, 'read')`, other.ID, stranger)
	mustExec(`INSERT INTO collection_members (collection_id, user_id, permission) VALUES ($1, $2, 'read')`, parent.ID, above)

	for _, u := range users {
		if err := CreateHighlight(&Highlight{UserID: u, DocumentID: doc, SelectedText: "passage by " + u, PageNumber: 1}); err != nil {
			t.Fatal(err)
		}
	}
	if err := RemoveCollectionMemberByOwner(team.ID, removed); err != nil {
		t.Fatal(err)
	}

	authors := func(reader string) []string {
		t.Helper()
		hs, err := ListSharedHighlights(doc, reader)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, h := range hs {
			out = append(out, h.UserID)
		}
		slices.Sort(out)
		return slices.Compact(out)
	}
	sorted := func(s ...string) []string { slices.Sort(s); return s }

	if got, want := authors(member), sorted(owner, member, peer); !slices.Equal(got, want) {
		t.Errorf("a team member sees %v, want %v", got, want)
	}
	if got, want := authors(stranger), sorted(owner, stranger); !slices.Equal(got, want) {
		t.Errorf("a member of the other collection sees %v, want %v", got, want)
	}
	// The parent's members reach the paper through the sub-collection, but
	// share only the parent with the team's members.
	if got, want := authors(above), sorted(owner, above); !slices.Equal(got, want) {
		t.Errorf("a member of the parent collection sees %v, want %v", got, want)
	}
	if got, want := authors(removed), sorted(removed); !slices.Equal(got, want) {
		t.Errorf("a removed member sees %v, want only their own %v", got, want)
	}
}

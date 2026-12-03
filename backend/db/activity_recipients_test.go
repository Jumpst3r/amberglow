package db

import (
	"slices"
	"testing"
)

// The live inbox event must reach exactly the readers ListNotificationsForUser
// would show the entry to: the owner, and members of the collection or of any
// collection above it, less whoever did it.
func TestInboxActivityReachesItsAudience(t *testing.T) {
	requireTestDB(t)
	ids := nestTree(t)
	if _, err := DB.Exec(`
		INSERT INTO collection_members (collection_id, user_id, permission)
		VALUES ($1, $2, 'read')`, ids["thesis"], nestReader); err != nil {
		t.Fatalf("sharing Thesis: %v", err)
	}

	var got [][]string
	prev := OnInboxChanged
	OnInboxChanged = func(userIDs ...string) {
		slices.Sort(userIDs)
		got = append(got, userIDs)
	}
	t.Cleanup(func() {
		OnInboxChanged = prev
		DB.Exec(`DELETE FROM collection_activity WHERE collection_id = ANY($1)`, []string{ids["seminal"], ids["teaching"]})
	})

	// Two levels below the shared collection: the member hears of it.
	if err := InsertActivity(ids["seminal"], nestOwner, "Owner", "", ActivityDocumentAdded, nil); err != nil {
		t.Fatal(err)
	}
	// The member acting: the owner hears of it, the member does not.
	if err := InsertActivity(ids["seminal"], nestReader, "Reader", "", ActivityDocumentRemoved, nil); err != nil {
		t.Fatal(err)
	}
	// Not under anything shared, owner acting: nobody to tell.
	if err := InsertActivity(ids["teaching"], nestOwner, "Owner", "", ActivityDocumentAdded, nil); err != nil {
		t.Fatal(err)
	}
	// Not an inbox kind: no event at all.
	if err := InsertActivity(ids["seminal"], nestOwner, "Owner", "", "highlight_created", nil); err != nil {
		t.Fatal(err)
	}

	want := [][]string{{nestReader}, {nestOwner}}
	if len(got) != len(want) || !slices.Equal(got[0], want[0]) || !slices.Equal(got[1], want[1]) {
		t.Fatalf("recipients = %v, want %v", got, want)
	}
}

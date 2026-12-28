package db

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

// TestPurgeOldConversations: only whole threads left alone for three months
// go, never one with a live public link, never another account's, and nothing
// at all while the setting is off.
func TestPurgeOldConversations(t *testing.T) {
	requireTestDB(t)
	const owner, other = "retention-owner@example.com", "retention-other@example.com"
	cleanup := func() {
		DB.Exec(`DELETE FROM conversations WHERE user_email IN ($1, $2)`, owner, other)
		DB.Exec(`DELETE FROM user_preferences WHERE user_id IN ($1, $2)`, owner, other)
	}
	cleanup()
	t.Cleanup(cleanup)

	insert := func(email, name, parent, age string) string {
		t.Helper()
		id := uuid.NewString()
		if err := InsertConversation(&Conversation{ID: id, UserEmail: email, Query: name, ParentConversationID: parent}); err != nil {
			t.Fatal(err)
		}
		if _, err := DB.Exec(`UPDATE conversations SET created_at = NOW() - $2::interval WHERE id = $1`, id, age); err != nil {
			t.Fatal(err)
		}
		return id
	}
	share := func(id string, expires *time.Time) *ConversationShareLink {
		t.Helper()
		link, err := CreateConversationShareLink(id, owner, uuid.NewString(), expires)
		if err != nil {
			t.Fatal(err)
		}
		return link
	}
	past, future := time.Now().Add(-time.Hour), time.Now().Add(time.Hour)

	const old, recent = "4 months", "2 months"
	oldRoot := insert(owner, "old", "", old)
	insert(owner, "old follow-up", oldRoot, old)
	insert(owner, "recent", "", recent)
	active := insert(owner, "old with a recent follow-up", "", old)
	insert(owner, "recent follow-up", active, recent)
	share(insert(owner, "shared", "", old), nil)
	share(insert(owner, "shared for now", "", old), &future)
	sharedTurn := insert(owner, "shared follow-up's root", "", old)
	share(insert(owner, "shared follow-up", sharedTurn, old), nil)
	share(insert(owner, "link expired", "", old), &past)
	revoked := share(insert(owner, "link revoked", "", old), nil)
	if err := RevokeConversationShareLink(revoked.ID, owner); err != nil {
		t.Fatal(err)
	}
	// Its first turn was deleted by hand.
	insert(owner, "orphan", uuid.NewString(), old)
	insert(other, "someone else's", "", old)

	left := func(email string) map[string]bool {
		t.Helper()
		rows, err := DB.Query(`SELECT query FROM conversations WHERE user_email = $1`, email)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		out := map[string]bool{}
		for rows.Next() {
			var q string
			if err := rows.Scan(&q); err != nil {
				t.Fatal(err)
			}
			out[q] = true
		}
		return out
	}

	// Off, the default: counted, not deleted.
	if on, err := GetAutoDeleteConversations(owner); err != nil || on {
		t.Fatalf("default: on=%v err=%v, want off", on, err)
	}
	before := len(left(owner))
	if n, err := CountOldConversations(owner); err != nil || n != 3 {
		t.Fatalf("due = %d, %v; want 3 (old, link expired, link revoked)", n, err)
	}
	if n, err := PurgeOldConversations(owner); err != nil || n != 0 || len(left(owner)) != before {
		t.Fatalf("purged %d (err %v) with the setting off", n, err)
	}

	if err := SetAutoDeleteConversations(owner, true); err != nil {
		t.Fatal(err)
	}
	accounts, err := ListAutoDeleteAccounts()
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for _, a := range accounts {
		listed[a] = true
	}
	if !listed[owner] || listed[other] {
		t.Errorf("accounts = %v, want the owner's and not the other's", accounts)
	}
	if n, err := PurgeOldConversations(owner); err != nil || n != 3 {
		t.Fatalf("purged %d, %v; want 3", n, err)
	}
	got := left(owner)
	for _, q := range []string{"recent", "old with a recent follow-up", "recent follow-up", "shared", "shared for now", "shared follow-up's root", "shared follow-up"} {
		if !got[q] {
			t.Errorf("%q was deleted, want it kept", q)
		}
		delete(got, q)
	}
	if len(got) != 0 {
		t.Errorf("left behind: %v", got)
	}
	if !left(other)["someone else's"] {
		t.Error("another account's conversation was deleted")
	}

	if err := SetAutoDeleteConversations(owner, false); err != nil {
		t.Fatal(err)
	}
	if on, _ := GetAutoDeleteConversations(owner); on {
		t.Error("still on after turning it off")
	}
}

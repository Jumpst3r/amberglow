package db

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
)

// A conversation's saved follow-ups come back oldest first with their stats,
// without failed ones, and never another account's row filed under it.
func TestListFollowUps(t *testing.T) {
	requireTestDB(t)
	const owner, other = "followups-owner@example.com", "followups-other@example.com"
	ids := []string{
		"f0110000-0000-4000-8000-000000000001", "f0110000-0000-4000-8000-000000000002",
		"f0110000-0000-4000-8000-000000000003", "f0110000-0000-4000-8000-000000000004",
		"f0110000-0000-4000-8000-000000000005",
	}
	t.Cleanup(func() {
		for i := len(ids) - 1; i >= 0; i-- {
			DB.Exec(`DELETE FROM conversations WHERE id = $1`, ids[i])
		}
	})
	insert := func(c Conversation) {
		t.Helper()
		if err := InsertConversation(&c); err != nil {
			t.Fatalf("inserting %s: %v", c.ID, err)
		}
	}
	insert(Conversation{ID: ids[0], UserEmail: owner, Query: "root"})
	insert(Conversation{ID: ids[1], UserEmail: owner, Query: "first", ParentConversationID: ids[0], Stats: json.RawMessage(`{"research_trigger":"requested"}`)})
	insert(Conversation{ID: ids[2], UserEmail: owner, Query: "failed", ParentConversationID: ids[0], Error: "boom"})
	insert(Conversation{ID: ids[3], UserEmail: other, Query: "someone else's", ParentConversationID: ids[0]})
	insert(Conversation{ID: ids[4], UserEmail: owner, Query: "second", ParentConversationID: ids[0]})

	got, err := ListFollowUps(ids[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Query != "first" || got[1].Query != "second" {
		t.Fatalf("follow-ups = %+v, want first then second", got)
	}
	if string(got[0].Stats) != `{"research_trigger": "requested"}` && string(got[0].Stats) != `{"research_trigger":"requested"}` {
		t.Errorf("stats = %s", got[0].Stats)
	}
	if got[0].ParentConversationID != ids[0] {
		t.Errorf("parent = %q", got[0].ParentConversationID)
	}
	if none, _ := ListFollowUps(ids[1]); len(none) != 0 {
		t.Errorf("a follow-up has no follow-ups of its own, got %d", len(none))
	}

	// GetConversation says which rows are follow-ups, so the handler lists
	// follow-ups only under a thread's first turn.
	if root, err := GetConversation(ids[0]); err != nil || root.ParentConversationID != "" {
		t.Errorf("root parent = %q, %v; want none", root.ParentConversationID, err)
	}
	if fu, err := GetConversation(ids[1]); err != nil || fu.ParentConversationID != ids[0] {
		t.Errorf("follow-up parent = %q, %v; want %s", fu.ParentConversationID, err, ids[0])
	}
}

// Deleting a conversation, alone or with others, takes its follow-ups along
// and nothing else: deleting one follow-up leaves the rest of its thread, and
// another account's rows stay.
func TestDeleteConversationTakesItsFollowUps(t *testing.T) {
	requireTestDB(t)
	const owner, other = "delete-owner@example.com", "delete-other@example.com"
	cleanup := func() { DB.Exec(`DELETE FROM conversations WHERE user_email IN ($1, $2)`, owner, other) }
	cleanup()
	t.Cleanup(cleanup)
	insert := func(email, parent string) string {
		t.Helper()
		c := Conversation{ID: uuid.NewString(), UserEmail: email, Query: "q", ParentConversationID: parent}
		if err := InsertConversation(&c); err != nil {
			t.Fatal(err)
		}
		return c.ID
	}
	want := func(step string, exists bool, ids ...string) {
		t.Helper()
		for i, id := range ids {
			var got bool
			if err := DB.QueryRow(`SELECT EXISTS (SELECT 1 FROM conversations WHERE id = $1)`, id).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != exists {
				t.Errorf("%s: conversation %d exists = %v, want %v", step, i, got, exists)
			}
		}
	}

	root := insert(owner, "")
	first, second := insert(owner, root), insert(owner, root)
	foreign := insert(other, root)
	if err := DeleteConversation(first); err != nil {
		t.Fatal(err)
	}
	want("one follow-up", false, first)
	want("one follow-up", true, root, second)
	if err := DeleteConversation(root); err != nil {
		t.Fatal(err)
	}
	want("the conversation", false, root, second)
	want("the conversation", true, foreign)

	a, b, theirs := insert(owner, ""), insert(owner, ""), insert(other, "")
	aNext, theirsNext := insert(owner, a), insert(other, theirs)
	if n, err := DeleteConversationsByUser([]string{a, theirs}, owner); err != nil || n != 2 {
		t.Fatalf("deleted %d, %v; want the conversation and its follow-up", n, err)
	}
	want("several", false, a, aNext)
	want("several", true, b, theirs, theirsNext)
}

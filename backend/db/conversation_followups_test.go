package db

import (
	"encoding/json"
	"testing"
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

package db

import (
	"encoding/json"
	"sort"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestListConversationThread(t *testing.T) {
	requireTestDB(t)
	owner, other := "thread-owner@example.com", "thread-other@example.com"
	t.Cleanup(func() {
		DB.Exec(`DELETE FROM conversations WHERE user_email IN ($1, $2)`, owner, other)
	})

	insert := func(email, query, parent string, at time.Time) string {
		t.Helper()
		id := uuid.NewString()
		c := &Conversation{ID: id, UserEmail: email, Query: query, StructuredAnswer: `{"tldr":"` + query + `"}`, Sources: json.RawMessage(`[]`), ParentConversationID: parent}
		if err := InsertConversation(c); err != nil {
			t.Fatalf("insert %q: %v", query, err)
		}
		if _, err := DB.Exec(`UPDATE conversations SET created_at = $1 WHERE id = $2`, at, id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	base := time.Now().Add(-time.Hour)
	root := insert(owner, "q1", "", base)
	insert(owner, "q2", root, base.Add(time.Minute))
	third := insert(owner, "q3", root, base.Add(2*time.Minute))
	insert(owner, "q4", root, base.Add(3*time.Minute))
	insert(owner, "unrelated", "", base.Add(4*time.Minute))
	insert(other, "someone else's follow-up", root, base.Add(5*time.Minute))

	queries := func(rows []Conversation) []string {
		out := make([]string, len(rows))
		for i, r := range rows {
			out[i] = r.Query
		}
		return out
	}

	rows, err := ListConversationThread(root, owner, 3)
	if err != nil {
		t.Fatal(err)
	}
	if got := queries(rows); len(got) != 3 || got[0] != "q2" || got[1] != "q3" || got[2] != "q4" {
		t.Errorf("thread = %q, want the last three turns oldest first [q2 q3 q4]", got)
	}

	// A follow-up's id resolves to the same thread.
	rows, err = ListConversationThread(third, owner, 10)
	if err != nil {
		t.Fatal(err)
	}
	if got := queries(rows); len(got) != 4 || got[0] != "q1" || got[3] != "q4" {
		t.Errorf("thread from a follow-up = %q, want [q1 q2 q3 q4]", got)
	}

	// Another account's thread reads as empty, and so do its rows in ours.
	rows, err = ListConversationThread(root, other, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 {
		t.Errorf("another account read %d rows of the thread", len(rows))
	}

	// A failed attempt does not take one of the turns' slots.
	failed := insert(owner, "q5 failed", root, base.Add(6*time.Minute))
	if _, err := DB.Exec(`UPDATE conversations SET error = 'model down' WHERE id = $1`, failed); err != nil {
		t.Fatal(err)
	}
	rows, err = ListConversationThread(root, owner, 3)
	if err != nil {
		t.Fatal(err)
	}
	if got := queries(rows); len(got) != 3 || got[2] != "q4" {
		t.Errorf("thread with a failed turn = %q, want [q2 q3 q4]", got)
	}
}

func TestConversationThreadRoot(t *testing.T) {
	requireTestDB(t)
	owner, other := "thread-root-owner@example.com", "thread-root-other@example.com"
	t.Cleanup(func() {
		DB.Exec(`DELETE FROM conversations WHERE user_email IN ($1, $2)`, owner, other)
	})
	insert := func(email, parent string) string {
		t.Helper()
		id := uuid.NewString()
		c := &Conversation{ID: id, UserEmail: email, Query: "q", Sources: json.RawMessage(`[]`), ParentConversationID: parent}
		if err := InsertConversation(c); err != nil {
			t.Fatal(err)
		}
		return id
	}
	root := insert(owner, "")
	second := insert(owner, root)
	foreign := insert(other, "")

	cases := []struct {
		name, id, email, want string
	}{
		{"first turn names itself", root, owner, root},
		{"follow-up names its first turn", second, owner, root},
		{"another account's turn", second, other, ""},
		{"another account's conversation", foreign, owner, ""},
		{"unknown id", uuid.NewString(), owner, ""},
		{"not an id", "not-a-uuid", owner, ""},
	}
	for _, tc := range cases {
		got, err := ConversationThreadRoot(tc.id, tc.email)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got != tc.want {
			t.Errorf("%s: root = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestFilterDocumentsByMetadataAndLiveIDs(t *testing.T) {
	requireTestDB(t)
	user := "metadata-filter@example.com"
	t.Cleanup(func() { DB.Exec(`DELETE FROM documents WHERE user_id = $1`, user) })

	docs := []struct{ id, title, authors, year string }{
		{uuid.NewString(), "Attention Is All You Need", "Ashish Vaswani, Noam Shazeer", "2017"},
		{uuid.NewString(), "Deep Residual Learning for Image Recognition", "Kaiming He, Xiangyu Zhang", "2016"},
		{uuid.NewString(), "BERT: Pre-training of Deep Bidirectional Transformers", "Jacob Devlin, Ming-Wei Chang", "2019-06"},
		{uuid.NewString(), "Undated Note", "Heidi Example", ""},
	}
	for _, d := range docs {
		if _, err := DB.Exec(`
			INSERT INTO documents (id, file_name, description, authors, pub_year, user_id, user_name)
			VALUES ($1, $2, $3, $4, $5, $6, 'Test User')`,
			d.id, d.title+".pdf", d.title, d.authors, d.year, user); err != nil {
			t.Fatalf("seeding %q: %v", d.title, err)
		}
	}
	trashed := uuid.NewString()
	if _, err := DB.Exec(`
		INSERT INTO documents (id, file_name, description, authors, pub_year, user_id, user_name, deleted_at)
		VALUES ($1, 'gone.pdf', 'Gone', 'Kaiming He', '2016', $2, 'Test User', NOW())`, trashed, user); err != nil {
		t.Fatal(err)
	}

	check := func(name string, authors []string, from, to int, want ...string) {
		t.Helper()
		ids, truncated, err := FilterDocumentsByMetadata(user, authors, from, to)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if truncated {
			t.Errorf("%s: unexpectedly truncated", name)
		}
		sort.Strings(ids)
		sort.Strings(want)
		if len(ids) != len(want) {
			t.Errorf("%s: got %v, want %v", name, ids, want)
			return
		}
		for i := range ids {
			if ids[i] != want[i] {
				t.Errorf("%s: got %v, want %v", name, ids, want)
				return
			}
		}
	}
	check("author surname", []string{"He"}, 0, 0, docs[1].id)
	check("case-insensitive, either author", []string{"vaswani", "devlin"}, 0, 0, docs[0].id, docs[2].id)
	check("year range with a dated year", nil, 2017, 2019, docs[0].id, docs[2].id)
	check("open-ended year", nil, 2018, 0, docs[2].id)
	check("author and year", []string{"He", "Vaswani"}, 2017, 0, docs[0].id)
	check("regex metacharacters are literal", []string{"He.*"}, 0, 0)

	if ids, _, err := FilterDocumentsByMetadata(user, nil, 0, 0); err != nil || ids != nil {
		t.Errorf("no constraint must not query: %v, %v", ids, err)
	}

	live, err := LiveDocumentIDs(user, []string{docs[0].id, trashed, uuid.NewString()})
	if err != nil {
		t.Fatal(err)
	}
	if !live[docs[0].id] || live[trashed] || len(live) != 1 {
		t.Errorf("live = %v, want only the untrashed paper", live)
	}
	if live, err := LiveDocumentIDs("someone-else@example.com", []string{docs[0].id}); err != nil || len(live) != 0 {
		t.Errorf("another account's papers must not read as live: %v, %v", live, err)
	}
}

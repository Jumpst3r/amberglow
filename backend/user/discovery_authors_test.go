package user

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/openalex"
)

// TestRefreshFollowsAnnouncesOnlyNews pins the follow lifecycle: the first
// look-up stores an author's year of work without announcing it, a later
// look-up announces what is new and recent, and the author lane then offers
// that work in the collection the follow was made from.
func TestRefreshFollowsAnnouncesOnlyNews(t *testing.T) {
	requireTestDB(t)
	defer seedFeedFixture(t)()
	defer db.DB.Exec(`DELETE FROM followed_authors WHERE user_id = $1`, feedUser)
	defer db.DB.Exec(`DELETE FROM user_notifications WHERE user_id = $1`, feedUser)

	today := time.Now().Format("2006-01-02")
	works := []openalex.AuthorRecentWork{
		{WorkRef: openalex.WorkRef{DOI: "10.3/old", Title: "Back catalogue"}, PubDate: "2026-01-05", AuthorIDs: []string{"A7"}},
	}
	defer func() { recentWorksByAuthors = nil }()
	recentWorksByAuthors = func(_ context.Context, ids []string, from string, _ int) ([]openalex.AuthorRecentWork, error) {
		if len(ids) != 1 || ids[0] != "A7" || from == "" {
			t.Errorf("lookup ids=%v from=%q", ids, from)
		}
		return works, nil
	}

	col := "Mainline"
	if err := db.FollowAuthor(feedUser, "A7", "Ada Lovelace", "", &col); err != nil {
		t.Fatal(err)
	}
	refreshFollows(context.Background(), feedUser, []string{"A7"}, true)
	if n := countNotifications(t, feedUser); n != 0 {
		t.Fatalf("a first look-up announced %d notification(s)", n)
	}

	works = append(works, openalex.AuthorRecentWork{
		WorkRef: openalex.WorkRef{DOI: "10.3/new", Title: "Fresh result"}, PubDate: today, AuthorIDs: []string{"A7"},
	})
	if _, err := db.DB.Exec(`UPDATE followed_authors SET checked_at = NOW() - INTERVAL '2 days' WHERE user_id = $1`, feedUser); err != nil {
		t.Fatal(err)
	}
	refreshFollows(context.Background(), feedUser, nil, true)
	var detail []byte
	if err := db.DB.QueryRow(`SELECT detail FROM user_notifications WHERE user_id = $1 AND kind = $2`,
		feedUser, db.NotifyFollowedAuthorWorks).Scan(&detail); err != nil {
		t.Fatalf("no announcement: %v", err)
	}
	var d map[string]any
	json.Unmarshal(detail, &d)
	if d["title"] != "Fresh result" || d["count"] != "1" || d["author"] != "Ada Lovelace" {
		t.Errorf("announcement = %v", d)
	}

	feed, _, err := buildFeed(feedUser, "Mainline")
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, it := range feed {
		if it.Lane == db.LaneAuthor {
			found++
		}
	}
	if found != 2 {
		t.Errorf("author lane offered %d works in Mainline, want 2", found)
	}
	fringe, _, _ := buildFeed(feedUser, "Fringe")
	for _, it := range fringe {
		if it.Lane == db.LaneAuthor {
			t.Errorf("Fringe offered %s from an author followed from Mainline", it.DOI)
		}
	}
}

func countNotifications(t *testing.T, userID string) int {
	t.Helper()
	var n int
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM user_notifications WHERE user_id = $1`, userID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

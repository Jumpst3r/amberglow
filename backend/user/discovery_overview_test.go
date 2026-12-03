package user

import (
	"testing"
	"time"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// TestDiscoveryOverview pins the phone's front page: each collection with
// papers gets a section of at most overviewPerCollection, in its feed's
// order; a feed never opened marks nothing new; a feed opened before its
// papers arrived counts them as new and leads; and the overview itself
// records no visit.
func TestDiscoveryOverview(t *testing.T) {
	requireTestDB(t)
	defer seedFeedFixture(t)()
	defer db.DB.Exec(`DELETE FROM discovery_visits WHERE user_id = $1`, feedUser)

	now := time.Now()
	out, err := buildOverview(feedUser, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Collections) != 2 {
		t.Fatalf("sections = %+v, want Mainline and Fringe", out.Collections)
	}
	byName := map[string]overviewCollection{}
	for _, s := range out.Collections {
		byName[s.Name] = s
		if len(s.Items) == 0 || len(s.Items) > overviewPerCollection {
			t.Errorf("%s shows %d papers", s.Name, len(s.Items))
		}
		if s.NewCount != 0 {
			t.Errorf("%s was never opened but counts %d new", s.Name, s.NewCount)
		}
	}
	main := byName["Mainline"]
	if main.Total < 6 || len(main.Items) != overviewPerCollection {
		t.Errorf("Mainline: total %d, %d shown", main.Total, len(main.Items))
	}
	feed, _, err := buildFeedWith(feedUser, "Mainline", false)
	if err != nil {
		t.Fatal(err)
	}
	for i, it := range main.Items {
		if it.DOI != feed[i].DOI {
			t.Errorf("item %d is %s, the feed has %s there", i, it.DOI, feed[i].DOI)
		}
	}

	// Fringe was opened a week ago: everything since is new, and it leads.
	if _, err := db.DB.Exec(`
		INSERT INTO discovery_visits (user_id, collection, seen_at) VALUES ($1, 'Fringe', NOW() - INTERVAL '7 days')`,
		feedUser); err != nil {
		t.Fatal(err)
	}
	out, err = buildOverview(feedUser, now)
	if err != nil {
		t.Fatal(err)
	}
	if out.Collections[0].Name != "Fringe" || out.Collections[0].NewCount == 0 {
		t.Fatalf("Fringe should lead with new papers: %+v", out.Collections[0])
	}
	if out.NewTotal != out.Collections[0].NewCount {
		t.Errorf("new_total %d, want %d", out.NewTotal, out.Collections[0].NewCount)
	}
	for _, it := range out.Collections[0].Items {
		if !it.IsNew {
			t.Errorf("%s arrived after the visit but is not marked new", it.DOI)
		}
	}

	// The overview is not a visit.
	var n int
	db.DB.QueryRow(`SELECT COUNT(*) FROM discovery_visits WHERE user_id = $1`, feedUser).Scan(&n)
	if n != 1 {
		t.Errorf("%d visits recorded, want only the seeded one", n)
	}
}

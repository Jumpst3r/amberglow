package db

import (
	"testing"
	"time"
)

// TestWatchLifecycle pins watch storage: a duplicate query is refused, a
// refresh keeps a match's first sighting, matches the reader owns or hid in
// the watch's collection never become candidates, editing the query drops the
// old matches, pausing hides them, and deleting the watch removes them.
func TestWatchLifecycle(t *testing.T) {
	requireTestDB(t)
	defer seedDiscoveryFixture(t)()
	defer DB.Exec(`DELETE FROM discovery_watches WHERE user_id = $1`, discOwner)

	w, err := CreateDiscoveryWatch(discOwner, "Robotics", "scene graphs")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := CreateDiscoveryWatch(discOwner, "Robotics", "Scene Graphs"); err != ErrWatchExists {
		t.Errorf("duplicate = %v, want ErrWatchExists", err)
	}
	if _, err := CreateDiscoveryWatch(discOwner, "Vision", "scene graphs"); err != nil {
		t.Errorf("the same query for another collection: %v", err)
	}

	items := []WatchItem{
		{DOI: "10.6/A", Title: "A", Rank: 1, CitedBy: 3},
		{DOI: "10.5555/vision", Title: "Owned", Rank: 2, CitedBy: -1},
		{DOI: "10.6/hidden", Title: "Hidden", Rank: 3, CitedBy: -1},
	}
	fresh, err := ReplaceDiscoveryWatchItems(w.ID, items)
	if err != nil || len(fresh) != 3 {
		t.Fatalf("first store: fresh=%v err=%v", fresh, err)
	}
	if _, err := DB.Exec(`UPDATE discovery_watch_items SET first_seen_at = NOW() - INTERVAL '3 days' WHERE watch_id = $1`, w.ID); err != nil {
		t.Fatal(err)
	}
	fresh, err = ReplaceDiscoveryWatchItems(w.ID, append(items, WatchItem{DOI: "10.6/b", Title: "B", Rank: 4, CitedBy: -1}))
	if err != nil || len(fresh) != 1 || fresh[0].DOI != "10.6/b" {
		t.Fatalf("second store: fresh=%v err=%v", fresh, err)
	}
	if err := SetDiscoveryFeedback(discOwner, "Robotics", "10.6/hidden", "Hidden", DiscoveryHidden); err != nil {
		t.Fatal(err)
	}

	cands, err := GetWatchCandidates(discOwner, "Robotics")
	if err != nil {
		t.Fatal(err)
	}
	if len(cands) != 2 || cands[0].DOI != "10.6/a" || cands[0].Strength != 100 || cands[0].CitedBy != 3 ||
		cands[0].Lane != LaneWatch || len(cands[0].Watches) != 1 || cands[0].Watches[0] != "scene graphs" {
		t.Fatalf("candidates = %+v", cands)
	}
	if time.Since(cands[0].FirstSeenAt) < 48*time.Hour {
		t.Error("a refresh reset the first sighting")
	}
	if counts, _ := GetDiscoveryLaneCounts(discOwner); counts["Robotics"] < 2 {
		t.Errorf("picker counts = %v", counts)
	}
	ws, err := ListDiscoveryWatches(discOwner)
	if err != nil || len(ws) != 2 || ws[0].Collection != "Robotics" || ws[0].Matches != 2 || ws[0].CheckedAt == nil {
		t.Fatalf("watches = %+v, %v", ws, err)
	}
	recent, err := ListRecentWatchMatches(discOwner, time.Now().Add(-24*time.Hour), 10)
	if err != nil || len(recent) != 1 || recent[0].DOI != "10.6/b" || recent[0].Query != "scene graphs" {
		t.Errorf("recent matches = %+v, %v", recent, err)
	}

	paused := true
	if ok, err := UpdateDiscoveryWatch(discOwner, w.ID, nil, nil, &paused); !ok || err != nil {
		t.Fatalf("pause: %v %v", ok, err)
	}
	if c, _ := GetWatchCandidates(discOwner, "Robotics"); len(c) != 0 {
		t.Errorf("a paused watch still feeds: %+v", c)
	}
	q := "grasp planning"
	if ok, err := UpdateDiscoveryWatch(discOwner, w.ID, &q, nil, nil); !ok || err != nil {
		t.Fatalf("edit: %v %v", ok, err)
	}
	if got, _ := GetDiscoveryWatch(discOwner, w.ID); got == nil || got.Query != q || got.CheckedAt != nil {
		t.Errorf("after edit = %+v", got)
	}
	var n int
	DB.QueryRow(`SELECT COUNT(*) FROM discovery_watch_items WHERE watch_id = $1`, w.ID).Scan(&n)
	if n != 0 {
		t.Errorf("an edited watch kept %d old matches", n)
	}
	if ok, _ := UpdateDiscoveryWatch(discFriend, w.ID, &q, nil, nil); ok {
		t.Error("another reader edited the watch")
	}

	if _, err := ReplaceDiscoveryWatchItems(w.ID, items[:1]); err != nil {
		t.Fatal(err)
	}
	if ok, err := DeleteDiscoveryWatch(discOwner, w.ID); !ok || err != nil {
		t.Fatalf("delete: %v %v", ok, err)
	}
	DB.QueryRow(`SELECT COUNT(*) FROM discovery_watch_items WHERE watch_id = $1`, w.ID).Scan(&n)
	if n != 0 {
		t.Errorf("%d matches outlived their watch", n)
	}
	if fresh, err := ReplaceDiscoveryWatchItems(w.ID, items); err != nil || fresh != nil {
		t.Errorf("storing for a deleted watch: %v %v", fresh, err)
	}
}

// TestDueWatchesServeActiveReaders pins the sweep's selection: an unpaused
// watch of an active reader is due, a paused one and an absent reader's are
// not.
func TestDueWatchesServeActiveReaders(t *testing.T) {
	requireTestDB(t)
	const active, absent = "watch-active@example.com", "watch-absent@example.com"
	for _, u := range []struct {
		id   string
		seen string
	}{{active, "NOW()"}, {absent, "NOW() - INTERVAL '30 days'"}} {
		if _, err := DB.Exec(`INSERT INTO users (user_id, username, status, last_seen_at) VALUES ($1, $1, 'approved', `+u.seen+`)
			ON CONFLICT (user_id) DO UPDATE SET last_seen_at = EXCLUDED.last_seen_at`, u.id); err != nil {
			t.Fatal(err)
		}
	}
	defer DB.Exec(`DELETE FROM discovery_watches WHERE user_id IN ($1, $2)`, active, absent)
	defer DB.Exec(`DELETE FROM users WHERE user_id IN ($1, $2)`, active, absent)

	a, _ := CreateDiscoveryWatch(active, "", "due topic")
	p, _ := CreateDiscoveryWatch(active, "", "paused topic")
	paused := true
	UpdateDiscoveryWatch(active, p.ID, nil, nil, &paused)
	CreateDiscoveryWatch(absent, "", "absent topic")

	due, err := ListDueDiscoveryWatches(24*time.Hour, 100)
	if err != nil {
		t.Fatal(err)
	}
	var mine []int64
	for _, w := range due {
		if w.UserID == active || w.UserID == absent {
			mine = append(mine, w.ID)
		}
	}
	if len(mine) != 1 || mine[0] != a.ID {
		t.Errorf("due = %v, want only %d", mine, a.ID)
	}
	if err := MarkDiscoveryWatchChecked(a.ID, ""); err != nil {
		t.Fatal(err)
	}
	if due, _ := ListDueDiscoveryWatches(24*time.Hour, 100); len(due) > 0 {
		for _, w := range due {
			if w.ID == a.ID {
				t.Error("a just-checked watch is still due")
			}
		}
	}
}

// TestWatchSuggestionsCache pins the suggestion cache's round trip.
func TestWatchSuggestionsCache(t *testing.T) {
	requireTestDB(t)
	defer DB.Exec(`DELETE FROM discovery_watch_suggestions WHERE user_id = $1`, discOwner)
	if qs, _, err := GetDiscoveryWatchSuggestions(discOwner, "Robotics"); err != nil || qs != nil {
		t.Fatalf("empty cache = %v, %v", qs, err)
	}
	if err := SaveDiscoveryWatchSuggestions(discOwner, "Robotics", []string{"a b c", "d e f"}); err != nil {
		t.Fatal(err)
	}
	qs, at, err := GetDiscoveryWatchSuggestions(discOwner, "Robotics")
	if err != nil || len(qs) != 2 || qs[1] != "d e f" || time.Since(at) > time.Minute {
		t.Errorf("cached = %v at %v, %v", qs, at, err)
	}
}

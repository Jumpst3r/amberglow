package db

import "testing"

// TestLibraryPicksPreference: on until the reader says otherwise.
func TestLibraryPicksPreference(t *testing.T) {
	requireTestDB(t)
	const user = "library-picks-pref@example.com"
	defer DB.Exec(`DELETE FROM user_preferences WHERE user_id = $1`, user)

	if on, err := GetLibraryPicksEnabled(user); err != nil || !on {
		t.Fatalf("default: on=%v err=%v, want on", on, err)
	}
	if err := SetLibraryPicksEnabled(user, false); err != nil {
		t.Fatal(err)
	}
	if on, _ := GetLibraryPicksEnabled(user); on {
		t.Error("still on after turning it off")
	}
	if err := SetLibraryPicksEnabled(user, true); err != nil {
		t.Fatal(err)
	}
	if on, _ := GetLibraryPicksEnabled(user); !on {
		t.Error("still off after turning it back on")
	}
}

// TestLibraryPickImpressions pins the rotation: a day counts once, a pick
// retires after LibraryPickShownDays days or LibraryPickMaxAge.
func TestLibraryPickImpressions(t *testing.T) {
	requireTestDB(t)
	const user = "library-picks-imp@example.com"
	defer DB.Exec(`DELETE FROM library_pick_impressions WHERE user_id = $1`, user)

	if err := RecordLibraryPickImpressions(user, []string{"10.1/A", "10.1/a", " ", "10.1/b"}); err != nil {
		t.Fatal(err)
	}
	// Same day again: no extra day.
	if err := RecordLibraryPickImpressions(user, []string{"10.1/a"}); err != nil {
		t.Fatal(err)
	}
	var days int
	if err := DB.QueryRow(`SELECT shown_days FROM library_pick_impressions WHERE user_id = $1 AND doi = '10.1/a'`, user).Scan(&days); err != nil || days != 1 {
		t.Fatalf("shown_days=%d err=%v, want 1", days, err)
	}
	if r, _ := RetiredLibraryPicks(user); len(r) != 0 {
		t.Fatalf("retired too early: %v", r)
	}

	// Seen on enough earlier days.
	DB.Exec(`UPDATE library_pick_impressions SET shown_days = $2 - 1, last_shown_on = CURRENT_DATE - 1 WHERE user_id = $1 AND doi = '10.1/a'`, user, LibraryPickShownDays)
	if err := RecordLibraryPickImpressions(user, []string{"10.1/a"}); err != nil {
		t.Fatal(err)
	}
	// Around too long.
	DB.Exec(`UPDATE library_pick_impressions SET first_shown_at = NOW() - INTERVAL '30 days' WHERE user_id = $1 AND doi = '10.1/b'`, user)

	r, err := RetiredLibraryPicks(user)
	if err != nil || !r["10.1/a"] || !r["10.1/b"] || len(r) != 2 {
		t.Fatalf("retired=%v err=%v, want both", r, err)
	}
}

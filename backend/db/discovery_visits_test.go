package db

import "testing"

// TestRecordDiscoveryVisit pins how visits are counted: the first has no
// previous visit, reloads within the gap keep the same line, and coming back
// after the gap moves the line to the visit before.
func TestRecordDiscoveryVisit(t *testing.T) {
	requireTestDB(t)
	const user = "visits@example.com"
	defer DB.Exec(`DELETE FROM discovery_visits WHERE user_id = $1`, user)

	prev, err := RecordDiscoveryVisit(user, "Robotics")
	if err != nil || !prev.IsZero() {
		t.Fatalf("first visit: prev=%v err=%v, want none", prev, err)
	}
	if prev, _ = RecordDiscoveryVisit(user, "Robotics"); !prev.IsZero() {
		t.Errorf("a reload within the gap moved the line to %v", prev)
	}
	if _, err := DB.Exec(`UPDATE discovery_visits SET seen_at = '2026-01-01' WHERE user_id = $1`, user); err != nil {
		t.Fatal(err)
	}
	prev, err = RecordDiscoveryVisit(user, "Robotics")
	if err != nil || prev.Year() != 2026 || prev.Month() != 1 {
		t.Fatalf("return visit: prev=%v err=%v, want the January visit", prev, err)
	}
	if again, _ := RecordDiscoveryVisit(user, "Robotics"); !again.Equal(prev) {
		t.Errorf("a reload after returning moved the line from %v to %v", prev, again)
	}
	if got, _ := GetDiscoveryPreviousVisit(user, "Robotics"); !got.Equal(prev) {
		t.Errorf("GetDiscoveryPreviousVisit = %v, want %v", got, prev)
	}
	if other, _ := GetDiscoveryPreviousVisit(user, "Vision"); !other.IsZero() {
		t.Errorf("another collection shares the line: %v", other)
	}
}

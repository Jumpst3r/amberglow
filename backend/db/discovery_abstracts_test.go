package db

import "testing"

// TestAbstractLookups pins what is remembered about abstracts: only whether a
// paper has one. A paper with one is always fetched again (its text is never
// kept), a paper without one is not asked about again for a while, and the
// table has no column a text could be stored in.
func TestAbstractLookups(t *testing.T) {
	requireTestDB(t)
	defer DB.Exec(`DELETE FROM discovery_abstracts WHERE doi LIKE '10.7777/%'`)

	due, err := AbstractsToFetch([]string{"10.7777/A", "10.7777/b", "10.7777/a"})
	if err != nil || len(due) != 2 {
		t.Fatalf("cold: due %v, %v", due, err)
	}
	if err := RecordAbstractLookups(map[string]bool{"10.7777/a": true}, []string{"10.7777/A", "10.7777/b"}); err != nil {
		t.Fatal(err)
	}
	due, err = AbstractsToFetch([]string{"10.7777/a", "10.7777/B"})
	if err != nil || len(due) != 1 || due[0] != "10.7777/a" {
		t.Errorf("warm: due %v (want only the paper that has an abstract), %v", due, err)
	}
	if _, err := DB.Exec(`UPDATE discovery_abstracts SET fetched_at = NOW() - INTERVAL '90 days' WHERE doi = '10.7777/b'`); err != nil {
		t.Fatal(err)
	}
	if due, _ = AbstractsToFetch([]string{"10.7777/b"}); len(due) != 1 {
		t.Errorf("a stale \"no abstract\" is not asked again: %v", due)
	}

	var n int
	if err := DB.QueryRow(`SELECT COUNT(*) FROM information_schema.columns
		WHERE table_name = 'discovery_abstracts' AND data_type IN ('text', 'character varying') AND column_name <> 'doi'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("discovery_abstracts has %d text column(s) besides doi", n)
	}
}

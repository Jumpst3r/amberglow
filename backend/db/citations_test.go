package db

import (
	"database/sql"
	"fmt"
	"testing"
	"time"
)

// TestListDocumentDOIsByUserID pins the index reference enrichment uses to link
// a paper's references to copies already in the library. It has to reach every
// document the user can open — including papers a collaborator uploaded and
// papers in a collection the user merely joined — or a reference the user
// already owns renders as an unlinked external paper.
func TestListDocumentDOIsByUserID(t *testing.T) {
	requireTestDB(t)
	defer seedDiscoveryFixture(t)()

	index, err := ListDocumentDOIsByUserID(discOwner)
	if err != nil {
		t.Fatalf("ListDocumentDOIsByUserID: %v", err)
	}

	for _, tc := range []struct{ doi, docID, why string }{
		{"10.5555/robotics", docRobotics, "a paper the user owns"},
		{"10.5555/robotics-2", docRobotics2, "a collaborator's paper in a collection the user owns"},
		{"10.5555/vision", docVision, "a collaborator's paper in another owned collection"},
		{"10.5555/shared", docShared, "a paper in a collection the user joined"},
		{"10.5555/unfiled", docUnfiled, "an owned paper in no collection"},
	} {
		got, ok := index[tc.doi]
		if !ok {
			t.Errorf("index is missing %s (%s): %v", tc.doi, tc.why, index)
			continue
		}
		if got != tc.docID {
			t.Errorf("index[%s] = %s, want %s (%s)", tc.doi, got, tc.docID, tc.why)
		}
	}
}

// TestListDocumentDOIsByUserIDLowercasesKeys guards the lookup key: upstream
// records spell the same DOI in whatever case the publisher registered, so an
// index keyed on the stored spelling would silently miss the match.
func TestListDocumentDOIsByUserIDLowercasesKeys(t *testing.T) {
	requireTestDB(t)
	defer seedDiscoveryFixture(t)()

	const mixedCaseDoc = "aaaaaaaa-0000-0000-0000-0000000000ff"
	if _, err := DB.Exec(`
		INSERT INTO documents (id, file_name, description, authors, user_id, user_name, doi)
		VALUES ($1, 'Cased.pdf', 'Cased', 'A. Author', $2, 'Test User', '10.5555/MiXeD')`,
		mixedCaseDoc, discOwner); err != nil {
		t.Fatalf("seeding the mixed-case document: %v", err)
	}

	index, err := ListDocumentDOIsByUserID(discOwner)
	if err != nil {
		t.Fatalf("ListDocumentDOIsByUserID: %v", err)
	}
	if got := index["10.5555/mixed"]; got != mixedCaseDoc {
		t.Errorf("index[10.5555/mixed] = %q, want %q", got, mixedCaseDoc)
	}
	if _, ok := index["10.5555/MiXeD"]; ok {
		t.Error("index must not also carry the original spelling")
	}
}

// TestListDocumentDOIsByUserIDExcludesOtherUsers keeps the index scoped: a
// stranger's paper is not in this user's library and must never be linked to.
func TestListDocumentDOIsByUserIDExcludesOtherUsers(t *testing.T) {
	requireTestDB(t)
	defer seedDiscoveryFixture(t)()

	index, err := ListDocumentDOIsByUserID(discFriend)
	if err != nil {
		t.Fatalf("ListDocumentDOIsByUserID: %v", err)
	}
	// The friend owns the Shared collection and uploaded three papers, but the
	// owner's private, unfiled paper is not theirs to see.
	if _, ok := index["10.5555/unfiled"]; ok {
		t.Errorf("index leaked another user's unfiled paper: %v", index)
	}
	if _, ok := index["10.5555/shared"]; !ok {
		t.Errorf("index is missing the friend's own paper: %v", index)
	}
}

// TestListLibraryPaperKeysByUserID covers the index research matches found
// papers against: the same reach as the DOI index, papers with no DOI
// included (they are matched by title), trashed papers left out.
func TestListLibraryPaperKeysByUserID(t *testing.T) {
	requireTestDB(t)
	defer seedDiscoveryFixture(t)()

	const noDOI = "aaaaaaaa-0000-0000-0000-0000000000fe"
	const trashed = "aaaaaaaa-0000-0000-0000-0000000000fd"
	if _, err := DB.Exec(`
		INSERT INTO documents (id, file_name, description, authors, user_id, user_name, pub_year, source_url)
		VALUES ($1, 'nodoi.pdf', 'A Paper Without A DOI', 'A. Author', $3, 'Test User', '2015', 'https://arxiv.org/abs/1502.03167'),
		       ($2, 'gone.pdf', 'A Trashed Paper', 'A. Author', $3, 'Test User', '2015', '')`,
		noDOI, trashed, discOwner); err != nil {
		t.Fatalf("seeding: %v", err)
	}
	if _, err := DB.Exec(`UPDATE documents SET deleted_at = NOW() WHERE id = $1`, trashed); err != nil {
		t.Fatalf("trashing: %v", err)
	}

	keys, err := ListLibraryPaperKeysByUserID(discOwner)
	if err != nil {
		t.Fatalf("ListLibraryPaperKeysByUserID: %v", err)
	}
	byID := map[string]LibraryPaperKey{}
	for _, k := range keys {
		byID[k.ID] = k
	}
	for _, id := range []string{docRobotics, docRobotics2, docVision, docShared, docUnfiled} {
		if _, ok := byID[id]; !ok {
			t.Errorf("missing %s", id)
		}
	}
	if k := byID[noDOI]; k.Title != "A Paper Without A DOI" || k.PubYear != "2015" || k.SourceURL == "" || k.Authors != "A. Author" {
		t.Errorf("paper without a DOI = %+v", k)
	}
	if _, ok := byID[trashed]; ok {
		t.Error("a trashed paper is not in the library")
	}
	friend, err := ListLibraryPaperKeysByUserID(discFriend)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range friend {
		if k.ID == docUnfiled || k.ID == noDOI {
			t.Errorf("another user's private paper leaked: %s", k.ID)
		}
	}
}

// TestUpsertCitingPapersRaisesStaleCount pins the cited-by count to the cached
// citing list: the library column reads the stored count while the detail
// pane shows the larger of the count and the list, so the two must agree. A
// never-fetched count is left for the backfill, and a larger stored count is
// never lowered.
func TestUpsertCitingPapersRaisesStaleCount(t *testing.T) {
	requireTestDB(t)
	const userID = "citing-count-sync@example.com"
	defer seedCitationFixture(t, userID)()

	papers := func(n int) []CitingPaper {
		out := make([]CitingPaper, n)
		for i := range out {
			out[i] = CitingPaper{CitingDOI: fmt.Sprintf("10.9999/citer-%d", i), Title: "Citer"}
		}
		return out
	}
	count := func(id string) *int {
		t.Helper()
		var n sql.NullInt64
		if err := DB.QueryRow(`SELECT citation_count FROM documents WHERE id = $1`, id).Scan(&n); err != nil {
			t.Fatalf("reading count for %s: %v", id, err)
		}
		if !n.Valid {
			return nil
		}
		v := int(n.Int64)
		return &v
	}

	const (
		neverFetched = "dddddddd-0000-0000-0000-000000000001" // count NULL
		stale        = "dddddddd-0000-0000-0000-000000000003" // count 3
	)

	if err := UpsertCitingPapers(stale, papers(7)); err != nil {
		t.Fatalf("UpsertCitingPapers: %v", err)
	}
	if got := count(stale); got == nil || *got != 7 {
		t.Errorf("stale count = %v, want 7 (raised to the citing list)", got)
	}

	// A shorter list does not lower it again.
	if err := UpsertCitingPapers(stale, papers(2)); err != nil {
		t.Fatalf("UpsertCitingPapers: %v", err)
	}
	if got := count(stale); got == nil || *got != 7 {
		t.Errorf("count after a shorter list = %v, want 7 (never lowered)", got)
	}

	if err := UpsertCitingPapers(neverFetched, papers(4)); err != nil {
		t.Fatalf("UpsertCitingPapers: %v", err)
	}
	if got := count(neverFetched); got != nil {
		t.Errorf("never-fetched count = %d, want NULL (left for the backfill)", *got)
	}
}

// TestUpsertCitingPapersRetainsCrowdedOutCiters pins the refresh semantics: a
// citer missing from a new sample stays cached, its first sighting survives
// being re-fetched, and a DOI change drops everything fetched for the old DOI.
func TestUpsertCitingPapersRetainsCrowdedOutCiters(t *testing.T) {
	requireTestDB(t)
	const userID = "citing-retain@example.com"
	defer seedCitationFixture(t, userID)()
	const doc = "dddddddd-0000-0000-0000-000000000003"

	cp := func(doi string) CitingPaper { return CitingPaper{CitingDOI: doi, Title: doi} }
	dois := func() map[string]bool {
		t.Helper()
		rows, err := DB.Query(`SELECT LOWER(citing_doi) FROM citing_papers WHERE document_id = $1`, doc)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		out := map[string]bool{}
		for rows.Next() {
			var d string
			rows.Scan(&d)
			out[d] = true
		}
		return out
	}

	if err := UpsertCitingPapers(doc, []CitingPaper{cp("10.9/a"), cp("10.9/b")}); err != nil {
		t.Fatal(err)
	}
	if _, err := DB.Exec(`UPDATE citing_papers SET first_seen_at = '2020-01-01' WHERE document_id = $1`, doc); err != nil {
		t.Fatal(err)
	}
	if err := UpsertCitingPapers(doc, []CitingPaper{cp("10.9/B"), cp("10.9/c")}); err != nil {
		t.Fatal(err)
	}
	got := dois()
	if len(got) != 3 || !got["10.9/a"] || !got["10.9/b"] || !got["10.9/c"] {
		t.Errorf("after refresh = %v, want a (retained), b, c", got)
	}
	var bSeen, cSeen time.Time
	DB.QueryRow(`SELECT first_seen_at FROM citing_papers WHERE document_id = $1 AND LOWER(citing_doi) = '10.9/b'`, doc).Scan(&bSeen)
	DB.QueryRow(`SELECT first_seen_at FROM citing_papers WHERE document_id = $1 AND citing_doi = '10.9/c'`, doc).Scan(&cSeen)
	if bSeen.Year() != 2020 {
		t.Errorf("re-fetched citer first_seen_at = %v, want its first sighting (2020)", bSeen)
	}
	if cSeen.Year() < 2025 {
		t.Errorf("new citer first_seen_at = %v, want now", cSeen)
	}

	if err := SetDocumentDOI(doc, "10.1000/corrected"); err != nil {
		t.Fatal(err)
	}
	if err := UpsertCitingPapers(doc, []CitingPaper{cp("10.9/d")}); err != nil {
		t.Fatal(err)
	}
	if got := dois(); len(got) != 1 || !got["10.9/d"] {
		t.Errorf("after a DOI change = %v, want only d", got)
	}
}

// An empty cited-by answer is remembered per DOI, so the pane serves it from
// the database instead of asking the sources on every open.
func TestCitedByCheckedSince(t *testing.T) {
	requireTestDB(t)
	const docID = "dddddddd-0000-0000-0000-0000000000c1"
	if _, err := DB.Exec(`
		INSERT INTO documents (id, file_name, description, authors, user_id, user_name, doi)
		VALUES ($1, 'c.pdf', 'C', 'A', 'cited-by-check@example.com', 'C', '10.1234/ABC')`, docID); err != nil {
		t.Fatalf("seeding: %v", err)
	}
	t.Cleanup(func() { DB.Exec(`DELETE FROM documents WHERE id = $1`, docID) })

	hourAgo := time.Now().Add(-time.Hour)
	if fresh, err := CitedByCheckedSince(docID, "10.1234/ABC", hourAgo); err != nil || fresh {
		t.Fatalf("never checked: fresh=%t err=%v", fresh, err)
	}
	if err := MarkCitedByChecked(docID, "10.1234/ABC"); err != nil {
		t.Fatalf("MarkCitedByChecked: %v", err)
	}
	if fresh, _ := CitedByCheckedSince(docID, "10.1234/abc", hourAgo); !fresh {
		t.Error("a check just recorded should be fresh (DOI compared case-insensitively)")
	}
	if fresh, _ := CitedByCheckedSince(docID, "10.1234/other", hourAgo); fresh {
		t.Error("a check for another DOI must not count")
	}
	if fresh, _ := CitedByCheckedSince(docID, "10.1234/ABC", time.Now().Add(time.Hour)); fresh {
		t.Error("a check older than since must not count")
	}
}

// A count fetched below the cached citing list is stored as the list length.
func TestSetDocumentCitationCountKeepsTheCitingListFloor(t *testing.T) {
	requireTestDB(t)
	const docID = "dddddddd-0000-0000-0000-0000000000c2"
	if _, err := DB.Exec(`
		INSERT INTO documents (id, file_name, description, authors, user_id, user_name)
		VALUES ($1, 'f.pdf', 'F', 'A', 'cited-by-floor@example.com', 'F')`, docID); err != nil {
		t.Fatalf("seeding: %v", err)
	}
	t.Cleanup(func() { DB.Exec(`DELETE FROM documents WHERE id = $1`, docID) })
	if _, err := DB.Exec(`INSERT INTO citing_papers (document_id, citing_doi, title) VALUES ($1, '10.9/a', 'A'), ($1, '10.9/b', 'B')`, docID); err != nil {
		t.Fatalf("seeding citers: %v", err)
	}
	read := func() int {
		var n int
		if err := DB.QueryRow(`SELECT citation_count FROM documents WHERE id = $1`, docID).Scan(&n); err != nil {
			t.Fatalf("reading count: %v", err)
		}
		return n
	}
	if err := SetDocumentCitationCount(docID, 0); err != nil {
		t.Fatalf("SetDocumentCitationCount: %v", err)
	}
	if got := read(); got != 2 {
		t.Errorf("count = %d, want 2 (the cached list)", got)
	}
	if err := SetDocumentCitationCount(docID, 9); err != nil {
		t.Fatalf("SetDocumentCitationCount: %v", err)
	}
	if got := read(); got != 9 {
		t.Errorf("count = %d, want 9", got)
	}
}

package db

import (
	"sort"
	"testing"
)

// The map's on-demand questions, asked of the same fixture discovery is tested
// on: two Robotics papers, one Vision paper, a joined collection and an unfiled
// paper, with citers that touch one, two or (by DOI case) the same paper twice.

func citerByDOI(t *testing.T, citers []PaperGraphCiter, doi string) (PaperGraphCiter, bool) {
	t.Helper()
	for _, c := range citers {
		if c.DOI == doi {
			return c, true
		}
	}
	return PaperGraphCiter{}, false
}

func TestPaperGraphCarriesWhatTheFiltersRead(t *testing.T) {
	requireTestDB(t)
	defer seedDiscoveryFixture(t)()

	if _, err := DB.Exec(`
		UPDATE citing_papers SET venue_type = 'repository', cited_by_count = 0
		WHERE LOWER(citing_doi) = '10.1/bridges'`); err != nil {
		t.Fatalf("marking a citer as looked up: %v", err)
	}

	g, err := GetPaperGraph(discOwner, PaperGraphOptions{})
	if err != nil {
		t.Fatalf("GetPaperGraph: %v", err)
	}

	bridge, ok := citerByDOI(t, g.Citers, "10.1/bridges")
	if !ok {
		t.Fatal("the bridging citer is missing from the map")
	}
	if bridge.VenueType != "repository" || bridge.Venue != "ICRA" {
		t.Errorf("venue = %q (%q), want the citer's own", bridge.Venue, bridge.VenueType)
	}
	// A looked-up zero is a fact; it must not be flattened into "unknown".
	if bridge.CitedByCount == nil || *bridge.CitedByCount != 0 {
		t.Errorf("cited_by_count = %v, want a known 0", bridge.CitedByCount)
	}

	plain, ok := citerByDOI(t, g.Citers, "10.1/only-vision")
	if !ok {
		t.Fatal("a single-overlap citer is missing from the map")
	}
	if plain.CitedByCount != nil {
		t.Errorf("cited_by_count = %d for a citer never looked up, want unknown", *plain.CitedByCount)
	}

	for _, p := range g.Papers {
		if p.ID == docRobotics && (p.Authors != "A. Author" || p.DOI != "10.5555/robotics") {
			t.Errorf("library paper carries authors %q and doi %q", p.Authors, p.DOI)
		}
	}
}

func TestGetPaperCitersReturnsEveryCiterOfOnePaper(t *testing.T) {
	requireTestDB(t)
	defer seedDiscoveryFixture(t)()

	citers, total, err := GetPaperCiters(discOwner, docRobotics)
	if err != nil {
		t.Fatalf("GetPaperCiters: %v", err)
	}

	var got []string
	for _, c := range citers {
		got = append(got, c.DOI)
	}
	sort.Strings(got)
	// The paper the library already holds (10.5555/VISION) is an edge on the
	// map, not an outside citer. The DOI recorded in two cases is one paper.
	want := []string{"10.1/MixedCase", "10.1/bridges", "10.1/only-robotics"}
	if len(got) != len(want) {
		t.Fatalf("citers = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("citers = %v, want %v", got, want)
		}
	}
	if total != len(want) {
		t.Errorf("total = %d, want %d", total, len(want))
	}

	// Each comes with all of its edges, not only the one that was asked about,
	// so that drawn on the map it is as connected as it really is.
	bridge, _ := citerByDOI(t, citers, "10.1/bridges")
	if bridge.Reach != 2 || len(bridge.Cites) != 2 {
		t.Errorf("bridging citer reach = %d over %v, want both papers it cites", bridge.Reach, bridge.Cites)
	}
	// Most connected first.
	if citers[len(citers)-1].DOI != "10.1/only-robotics" {
		t.Errorf("order = %v, want the single-overlap citer last", got)
	}
}

func TestGetPaperCitersRespectsAccessAndFeedback(t *testing.T) {
	requireTestDB(t)
	defer seedDiscoveryFixture(t)()

	if citers, _, err := GetPaperCiters("stranger@example.com", docRobotics); err != nil || len(citers) != 0 {
		t.Errorf("a stranger was shown %d citers of a paper they cannot see (err %v)", len(citers), err)
	}

	if err := SetDiscoveryFeedback(discOwner, "Robotics", "10.1/only-robotics", "", DiscoveryHidden); err != nil {
		t.Fatalf("SetDiscoveryFeedback: %v", err)
	}
	citers, total, err := GetPaperCiters(discOwner, docRobotics)
	if err != nil {
		t.Fatalf("GetPaperCiters: %v", err)
	}
	if _, ok := citerByDOI(t, citers, "10.1/only-robotics"); ok {
		t.Error("a paper the reader hid came back when the paper was expanded")
	}
	if total != 2 {
		t.Errorf("total = %d, want 2 with one citer hidden", total)
	}
}

func TestGetCommonCitersIsAnIntersection(t *testing.T) {
	requireTestDB(t)
	defer seedDiscoveryFixture(t)()

	citers, total, err := GetCommonCiters(discOwner, []string{docRobotics, docVision})
	if err != nil {
		t.Fatalf("GetCommonCiters: %v", err)
	}
	if len(citers) != 1 || citers[0].DOI != "10.1/bridges" || total != 1 {
		t.Fatalf("common citers = %+v (total %d), want only the paper citing both", citers, total)
	}

	// Matched across DOI case: the two Robotics papers share a citer recorded
	// once as MixedCase and once as mixedcase.
	citers, _, err = GetCommonCiters(discOwner, []string{docRobotics, docRobotics2})
	if err != nil {
		t.Fatalf("GetCommonCiters: %v", err)
	}
	if len(citers) != 1 || len(citers[0].Cites) != 2 {
		t.Fatalf("common citers = %+v, want the one paper recorded in two cases", citers)
	}

	// Nothing cites all three.
	citers, total, err = GetCommonCiters(discOwner, []string{docRobotics, docVision, docShared})
	if err != nil {
		t.Fatalf("GetCommonCiters: %v", err)
	}
	if len(citers) != 0 || total != 0 {
		t.Errorf("common citers of three unrelated papers = %+v", citers)
	}

	// One paper has no "in common".
	if citers, _, _ := GetCommonCiters(discOwner, []string{docRobotics}); citers != nil {
		t.Errorf("a single paper returned %d common citers", len(citers))
	}
}

func TestGetSharedReferences(t *testing.T) {
	requireTestDB(t)
	defer seedDiscoveryFixture(t)()

	ref := func(docID, doi, title string) {
		if _, err := DB.Exec(`
			INSERT INTO document_citations (document_id, raw_reference, parsed_title, reference_doi)
			VALUES ($1, $2, $2, $3)`, docID, title, doi); err != nil {
			t.Fatalf("seeding reference %q: %v", doi, err)
		}
	}
	ref(docRobotics, "10.9/classic", "A Classic")
	ref(docVision, "10.9/CLASSIC", "A Classic")
	ref(docShared, "10.9/classic", "A Classic")
	ref(docRobotics, "10.9/only-one", "Cited Once")
	// A reference the library holds is an edge on the map already.
	ref(docRobotics, "10.5555/shared", "Fleet Coordination")
	ref(docVision, "10.5555/shared", "Fleet Coordination")

	refs, err := GetSharedReferences(discOwner, []string{docRobotics, docVision})
	if err != nil {
		t.Fatalf("GetSharedReferences: %v", err)
	}
	if len(refs) != 1 || refs[0].Title != "A Classic" {
		t.Fatalf("shared references = %+v, want only the one both cite and the library lacks", refs)
	}
	// All three library papers that cite it, not just the two asked about.
	if len(refs[0].CitedBy) != 3 {
		t.Errorf("cited by %v, want every library paper citing it", refs[0].CitedBy)
	}
}

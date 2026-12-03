package db

import (
	"testing"
)

// TestCitingImpactRoundTrip covers the life of a citation count: cached rows
// start unknown, the heal pass lists them, FillCitingPaperImpact writes the
// count onto every row of a DOI whatever its capitalisation, and the candidate
// query carries it to the ranker — with unknown kept distinct from 0.
func TestCitingImpactRoundTrip(t *testing.T) {
	requireTestDB(t)
	defer seedDiscoveryFixture(t)()

	before := candidatesByDOI(t, discOwner, "Robotics")
	if c := before["10.1/MixedCase"]; c.CitedBy != -1 {
		t.Fatalf("an unlooked-up count reads %d, want -1", c.CitedBy)
	}

	need, err := ListCitingDOIsNeedingCounts(discOwner, 100)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"10.1/mixedcase": false, "10.1/only-robotics": false}
	for _, d := range need {
		if _, ok := want[d]; ok {
			want[d] = true
		}
	}
	for d, seen := range want {
		if !seen {
			t.Errorf("%s not listed as needing a count: %v", d, need)
		}
	}

	if err := FillCitingPaperImpact(
		map[string]CitingImpact{
			"10.1/mixedcase":     {CitedByCount: 321, VenueType: "conference"},
			"10.1/only-robotics": {CitedByCount: 0, VenueType: ""},
		},
		[]string{"10.1/mixedcase", "10.1/only-robotics", "10.1/bridges"},
	); err != nil {
		t.Fatal(err)
	}

	after := candidatesByDOI(t, discOwner, "Robotics")
	mc := after["10.1/MixedCase"]
	if mc.CitedBy != 321 || mc.VenueType != "conference" {
		t.Errorf("mixed-case citer = %d/%q, want 321/conference", mc.CitedBy, mc.VenueType)
	}
	if c := after["10.1/only-robotics"]; c.CitedBy != 0 {
		t.Errorf("a genuine 0 reads %d", c.CitedBy)
	}
	// Attempted but not found: stamped, so it is not re-listed, and still unknown.
	if c := after["10.1/bridges"]; c.CitedBy != -1 {
		t.Errorf("an unresolved DOI reads %d, want -1", c.CitedBy)
	}
	need, err = ListCitingDOIsNeedingCounts(discOwner, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range need {
		if d == "10.1/mixedcase" || d == "10.1/bridges" {
			t.Errorf("%s re-listed inside the refresh interval", d)
		}
	}

	// UpsertCitingPapers round-trips a count and its absence.
	n := 7
	if err := UpsertCitingPapers(docUnfiled, []CitingPaper{
		{CitingDOI: "10.1/with", Title: "W", CitedByCount: &n, VenueType: "journal"},
		{CitingDOI: "10.1/without", Title: "WO"},
	}); err != nil {
		t.Fatal(err)
	}
	rows, err := GetCitingPapersByDocID(docUnfiled)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		switch r.CitingDOI {
		case "10.1/with":
			if r.CitedByCount == nil || *r.CitedByCount != 7 || r.VenueType != "journal" {
				t.Errorf("with = %+v", r)
			}
		case "10.1/without":
			if r.CitedByCount != nil {
				t.Errorf("without = %+v, want nil count", r)
			}
		}
	}
}

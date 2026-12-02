package user

import (
	"context"
	"strings"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/discovery"
	"github.com/Jumpst3r/amberglow/backend/openalex"
)

// TestRefreshCollectionLanes runs a lane refresh against stubbed OpenAlex
// calls and reads the result back through the feed: a recent work sharing
// three of Mainline's references arrives as a coupling row tied to the papers
// that cite them, a related work arrives as a related row, a work sharing too
// few references does not, and a failed lookup leaves the stored lane alone.
func TestRefreshCollectionLanes(t *testing.T) {
	requireTestDB(t)
	defer seedFeedFixture(t)()
	defer db.DB.Exec(`DELETE FROM discovery_lane_items WHERE user_id = $1`, feedUser)
	defer db.DB.Exec(`DELETE FROM discovery_lane_refresh WHERE user_id = $1`, feedUser)

	for i, doc := range []string{docMain1, docMain2} {
		for _, ref := range []string{"10.4/r1", "10.4/r2", "10.4/r3"} {
			if _, err := db.DB.Exec(`INSERT INTO document_citations (document_id, raw_reference, reference_doi) VALUES ($1, $2, $2)`, doc, ref); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := db.DB.Exec(`UPDATE documents SET doi = $1 WHERE id = $2`, []string{"10.4/main1", "10.4/main2"}[i], doc); err != nil {
			t.Fatal(err)
		}
	}

	defer func() { laneResolveIDs, laneCitingAny, laneRelatedIDs, laneWorksByIDs = nil, nil, nil, nil }()
	laneResolveIDs = func(_ context.Context, dois []string) (map[string]string, error) {
		out := map[string]string{}
		for _, d := range dois {
			out[d] = "W" + strings.TrimPrefix(d, "10.4/")
		}
		return out, nil
	}
	laneCitingAny = func(_ context.Context, ids []string, from string, _ int) ([]openalex.CouplingWork, error) {
		if from == "" {
			t.Error("coupling lookup is not limited to recent work")
		}
		return []openalex.CouplingWork{
			{WorkRef: openalex.WorkRef{DOI: "10.4/coupled", Title: "Parallel work", CitedByCount: 3, HasCitedBy: true}, Cites: []string{"Wr1", "Wr2", "Wr3"}},
			{WorkRef: openalex.WorkRef{DOI: "10.4/weak", Title: "Barely"}, Cites: []string{"Wr1"}},
		}, nil
	}
	laneRelatedIDs = func(_ context.Context, dois []string) (map[string][]string, error) {
		return map[string][]string{"10.4/main1": {"W9"}, "10.4/main2": {"W9"}}, nil
	}
	laneWorksByIDs = func(_ context.Context, ids []string) ([]openalex.WorkRef, error) {
		return []openalex.WorkRef{{ID: "W9", DOI: "10.4/related", Title: "Related work"}}, nil
	}

	if !lanesDue(feedUser, "Mainline") {
		t.Fatal("a never-refreshed collection is not due")
	}
	if !refreshCollectionLanes(context.Background(), feedUser, "Mainline") {
		t.Fatal("refresh stored nothing")
	}
	if lanesDue(feedUser, "Mainline") {
		t.Error("a just-refreshed collection is still due")
	}

	feed, resp, err := buildFeed(feedUser, "Mainline")
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]discovery.Item{}
	for _, it := range feed {
		by[it.DOI] = it
	}
	c, ok := by["10.4/coupled"]
	if !ok || c.Lane != db.LaneCoupling || c.Strength != 3 || len(c.Seeds) != 2 || c.CitedBy != 3 {
		t.Errorf("coupling row = %+v (present %v)", c, ok)
	}
	if _, ok := by["10.4/weak"]; ok {
		t.Error("a work sharing one reference was offered")
	}
	r, ok := by["10.4/related"]
	if !ok || r.Lane != db.LaneRelated || r.Overlap != 2 {
		t.Errorf("related row = %+v (present %v)", r, ok)
	}
	if resp.Collection.OtherCandidates < 2 {
		t.Errorf("other candidates = %d", resp.Collection.OtherCandidates)
	}

	// An outage keeps what is stored.
	laneCitingAny = func(context.Context, []string, string, int) ([]openalex.CouplingWork, error) {
		return nil, context.DeadlineExceeded
	}
	refreshCollectionLanes(context.Background(), feedUser, "Mainline")
	if items, _ := db.GetLaneItemCandidates(feedUser, "Mainline"); len(items) != 2 {
		t.Errorf("after a failed lookup the lanes hold %d rows, want 2 kept", len(items))
	}
}

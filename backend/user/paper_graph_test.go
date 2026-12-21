package user

import (
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// nodeByID finds one node in a built map, failing the test when it is missing —
// which is the assertion most of these tests are really making.
func nodeByID(t *testing.T, resp paperMapResponse, id string) paperMapNode {
	t.Helper()
	for _, n := range resp.Nodes {
		if n.ID == id {
			return n
		}
	}
	t.Fatalf("no node %q on the map", id)
	return paperMapNode{}
}

func hasLink(resp paperMapResponse, source, target string) bool {
	for _, l := range resp.Links {
		if l.Source == source && l.Target == target {
			return true
		}
	}
	return false
}

// A library paper is on the map whether or not anything cites it. A paper that
// vanished until someone cited it would be a picture of the citation cache
// rather than of the library.
func TestBuildPaperMapKeepsUncitedPapers(t *testing.T) {
	resp := buildPaperMap(db.PaperGraph{
		Papers: []db.PaperGraphPaper{
			{ID: "a", Title: "Alone", Collection: "Robotics"},
		},
	}, defaultCiterCap)

	if len(resp.Nodes) != 1 {
		t.Fatalf("nodes = %d, want 1", len(resp.Nodes))
	}
	n := nodeByID(t, resp, "a")
	if !n.InLibrary || n.Collection != "Robotics" || n.CitedBy != 0 {
		t.Errorf("node = %+v, want an in-library Robotics paper with no citers", n)
	}
	if len(resp.Links) != 0 {
		t.Errorf("links = %d, want none", len(resp.Links))
	}
}

// The unfiled bucket is a real collection whose name happens to be empty. It
// must not be mistaken for an outside paper, which is what `in_library` is for.
func TestBuildPaperMapUnfiledPaperIsStillInTheLibrary(t *testing.T) {
	resp := buildPaperMap(db.PaperGraph{
		Papers: []db.PaperGraphPaper{{ID: "a", Title: "Unfiled", Collection: ""}},
	}, defaultCiterCap)

	if n := nodeByID(t, resp, "a"); !n.InLibrary {
		t.Errorf("an unfiled paper reported in_library = false")
	}
}

// Direction is the whole content of an edge: source cites target. An outside
// citer points *into* the library, and one library paper points at the paper it
// cites.
func TestBuildPaperMapLinkDirection(t *testing.T) {
	resp := buildPaperMap(db.PaperGraph{
		Papers: []db.PaperGraphPaper{{ID: "a"}, {ID: "b"}},
		Refs:   []db.PaperGraphRef{{From: "a", To: "b"}},
		Citers: []db.PaperGraphCiter{{DOI: "10.1/X", Title: "Outside", Cites: []string{"b"}}},
	}, defaultCiterCap)

	if !hasLink(resp, "a", "b") {
		t.Error("no a→b link: the paper that cites is the source")
	}
	if !hasLink(resp, "doi:10.1/x", "b") {
		t.Error("no citer→b link: an outside citer points into the library")
	}
	if hasLink(resp, "b", "doi:10.1/x") {
		t.Error("a citer edge was drawn backwards")
	}
}

// An outside paper is keyed by its lower-cased DOI, so the same paper cited
// under two casings is one node rather than two.
func TestBuildPaperMapCiterIDIsCaseFolded(t *testing.T) {
	resp := buildPaperMap(db.PaperGraph{
		Papers: []db.PaperGraphPaper{{ID: "a"}},
		Citers: []db.PaperGraphCiter{{DOI: "10.1/ABC", Cites: []string{"a"}}},
	}, defaultCiterCap)

	n := nodeByID(t, resp, "doi:10.1/abc")
	if n.DOI != "10.1/ABC" {
		t.Errorf("doi = %q, want the DOI as upstream wrote it", n.DOI)
	}
	if n.InLibrary {
		t.Error("an outside citer reported in_library = true")
	}
}

// Every edge must land on a node that was actually emitted. A link to a
// document the papers query never returned is what throws a force layout
// apart, so it is dropped rather than drawn.
func TestBuildPaperMapDropsEdgesToUnknownPapers(t *testing.T) {
	resp := buildPaperMap(db.PaperGraph{
		Papers: []db.PaperGraphPaper{{ID: "a"}},
		Refs:   []db.PaperGraphRef{{From: "a", To: "ghost"}, {From: "ghost", To: "a"}},
		Citers: []db.PaperGraphCiter{
			{DOI: "10.1/keep", Cites: []string{"a", "ghost"}},
			{DOI: "10.1/drop", Cites: []string{"ghost"}},
		},
	}, defaultCiterCap)

	for _, l := range resp.Links {
		if l.Source == "ghost" || l.Target == "ghost" {
			t.Errorf("edge %+v points at a paper that is not on the map", l)
		}
	}
	if !hasLink(resp, "doi:10.1/keep", "a") {
		t.Error("a citer's surviving edge was dropped along with its dead one")
	}
	// A citer whose every target vanished has nothing left to explain it.
	for _, n := range resp.Nodes {
		if n.ID == "doi:10.1/drop" {
			t.Error("a citer with no drawn edges was still emitted as a node")
		}
	}
}

// The cap bounds what is drawn, not what is reported. A paper has to keep
// reporting its real citer count, or the hover would quietly understate the
// most-cited papers on the map by however much the cap took off.
func TestBuildPaperMapCountSurvivesTheCap(t *testing.T) {
	resp := buildPaperMap(db.PaperGraph{
		Papers: []db.PaperGraphPaper{{ID: "a", Citers: 900}},
		Citers: []db.PaperGraphCiter{
			{DOI: "10.1/one", Cites: []string{"a"}},
			{DOI: "10.1/two", Cites: []string{"a"}},
		},
	}, 2)

	if n := nodeByID(t, resp, "a"); n.CitedBy != 900 {
		t.Errorf("cited_by = %d, want the uncapped 900", n.CitedBy)
	}
	if resp.CiterCap != 2 {
		t.Errorf("citer_cap = %d, want the cap the map was built under", resp.CiterCap)
	}
}

// The other direction of the same rule: an edge the cache never counted still
// counts. A reference the parser matched to another library paper is a citation
// even when no upstream lookup ever recorded it.
func TestBuildPaperMapCountsInLibraryCitationsTheCacheMissed(t *testing.T) {
	resp := buildPaperMap(db.PaperGraph{
		Papers: []db.PaperGraphPaper{{ID: "a"}, {ID: "b"}, {ID: "c", Citers: 0}},
		Refs:   []db.PaperGraphRef{{From: "a", To: "c"}, {From: "b", To: "c"}},
	}, defaultCiterCap)

	if n := nodeByID(t, resp, "c"); n.CitedBy != 2 {
		t.Errorf("cited_by = %d, want 2 — both in-library citations count", n.CitedBy)
	}
}

// A tooltip that reads as nothing is a node the reader cannot ask about, and
// upstream citation data is missing titles all the time.
func TestCiterTitleFallsBack(t *testing.T) {
	cases := []struct {
		name  string
		citer db.PaperGraphCiter
		want  string
	}{
		{"title wins", db.PaperGraphCiter{DOI: "10.1/x", Title: "  A Real Title ", Authors: "A. Author", Year: "2021"}, "A Real Title"},
		{"authors and year", db.PaperGraphCiter{DOI: "10.1/x", Authors: "A. Author", Year: "2021"}, "A. Author (2021)"},
		{"authors alone", db.PaperGraphCiter{DOI: "10.1/x", Authors: "A. Author"}, "A. Author"},
		{"bare doi", db.PaperGraphCiter{DOI: "10.1/x"}, "10.1/x"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := citerTitle(tc.citer); got != tc.want {
				t.Errorf("citerTitle() = %q, want %q", got, tc.want)
			}
		})
	}
}

// A long title is what a hover is for. The reference-string cleaner truncates
// at 60 characters, and running it over a real title would cut exactly the
// information the tooltip exists to show.
func TestBuildPaperMapKeepsLongTitlesWhole(t *testing.T) {
	long := "Attention Is All You Need for Understanding the Long-Range Structure of Citation Networks"
	resp := buildPaperMap(db.PaperGraph{
		Papers: []db.PaperGraphPaper{{ID: "a", Title: long}},
		Citers: []db.PaperGraphCiter{{DOI: "10.1/x", Title: long, Cites: []string{"a"}}},
	}, defaultCiterCap)

	if n := nodeByID(t, resp, "a"); n.Title != long {
		t.Errorf("library title = %q, want it whole", n.Title)
	}
	if n := nodeByID(t, resp, "doi:10.1/x"); n.Title != long {
		t.Errorf("citer title = %q, want it whole", n.Title)
	}
}

// The response's slices are always allocated, so an empty library serialises as
// [] rather than as null — which a graph library reads as a missing field.
func TestBuildPaperMapEmptyLibrarySerialisesAsLists(t *testing.T) {
	resp := buildPaperMap(db.PaperGraph{}, defaultCiterCap)
	if resp.Nodes == nil || resp.Links == nil {
		t.Fatalf("nodes = %v, links = %v, want empty slices rather than nil", resp.Nodes, resp.Links)
	}
}

func TestBuildPaperMapCarriesUncappedReach(t *testing.T) {
	g := db.PaperGraph{
		Papers: []db.PaperGraphPaper{{ID: "a"}},
		Citers: []db.PaperGraphCiter{{DOI: "10.1/x", Cites: []string{"a"}, Reach: 7}},
	}
	out := buildPaperMap(g, 12)
	for _, n := range out.Nodes {
		if n.ID == "doi:10.1/x" {
			if n.Reach != 7 {
				t.Fatalf("reach = %d, want the uncapped 7", n.Reach)
			}
			return
		}
	}
	t.Fatal("citer node missing")
}

func TestBuildPaperMapDrawsMissingReferences(t *testing.T) {
	g := db.PaperGraph{
		Papers: []db.PaperGraphPaper{{ID: "a"}, {ID: "b"}},
		Missing: []db.PaperGraphReference{
			{DOI: "10.1/Found", Title: "Foundations", CitedBy: []string{"a", "b", "gone"}},
			{DOI: "10.1/orphan", CitedBy: []string{"gone"}},
		},
	}
	out := buildPaperMap(g, 12)

	var found *paperMapNode
	for i := range out.Nodes {
		if out.Nodes[i].ID == "doi:10.1/orphan" {
			t.Fatal("a reference nothing visible cites must not be drawn")
		}
		if out.Nodes[i].ID == "doi:10.1/found" {
			found = &out.Nodes[i]
		}
	}
	if found == nil {
		t.Fatal("missing reference was not drawn")
	}
	if found.InLibrary || found.CitedBy != 2 {
		t.Fatalf("reference = %+v, want outside the library and cited by 2", *found)
	}
	// The edge points the way the citation does: library paper → reference.
	n := 0
	for _, l := range out.Links {
		if l.Target == "doi:10.1/found" && (l.Source == "a" || l.Source == "b") {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("drew %d edges into the reference, want 2", n)
	}
}

func TestBuildPaperMapMergesACiterThatIsAlsoAReference(t *testing.T) {
	g := db.PaperGraph{
		Papers:  []db.PaperGraphPaper{{ID: "a"}, {ID: "b"}},
		Citers:  []db.PaperGraphCiter{{DOI: "10.1/both", Cites: []string{"a"}, Reach: 1}},
		Missing: []db.PaperGraphReference{{DOI: "10.1/BOTH", CitedBy: []string{"a", "b"}}},
	}
	out := buildPaperMap(g, 12)
	n := 0
	for _, node := range out.Nodes {
		if node.ID == "doi:10.1/both" {
			n++
			if node.Reach != 1 || node.CitedBy != 2 {
				t.Fatalf("merged node = %+v", node)
			}
		}
	}
	if n != 1 {
		t.Fatalf("%d nodes for one DOI, want 1", n)
	}
}

// What the map's filters read off an outside paper: where it was published and
// how often it is cited. Both have an "unknown" that must survive the trip.
func TestBuildPaperMapCarriesStatusAndCitations(t *testing.T) {
	zero, many := 0, 240
	resp := buildPaperMap(db.PaperGraph{
		Papers: []db.PaperGraphPaper{{ID: "a", Title: "A", DOI: "10.48550/arXiv.1", Authors: "A. Author"}},
		Citers: []db.PaperGraphCiter{
			{DOI: "10.1/journal", VenueType: "journal", Venue: "Nature", CitedByCount: &many, Cites: []string{"a"}},
			{DOI: "10.1101/preprint", CitedByCount: &zero, Cites: []string{"a"}},
			{DOI: "10.1/unknown", Cites: []string{"a"}},
		},
	}, 12)

	journal := nodeByID(t, resp, "doi:10.1/journal")
	if journal.Status != "published" || journal.Venue != "Nature" {
		t.Errorf("journal citer status = %q venue = %q", journal.Status, journal.Venue)
	}
	if journal.Citations == nil || *journal.Citations != 240 {
		t.Errorf("journal citer citations = %v, want 240", journal.Citations)
	}

	// No venue type, but the DOI registrant only mints preprints.
	preprint := nodeByID(t, resp, "doi:10.1101/preprint")
	if preprint.Status != "preprint" {
		t.Errorf("bioRxiv citer status = %q, want preprint", preprint.Status)
	}
	if preprint.Citations == nil || *preprint.Citations != 0 {
		t.Errorf("a looked-up zero was sent as %v", preprint.Citations)
	}

	unknown := nodeByID(t, resp, "doi:10.1/unknown")
	if unknown.Status != "" || unknown.Citations != nil {
		t.Errorf("never-looked-up citer claims status %q citations %v", unknown.Status, unknown.Citations)
	}

	// The reader's own paper says what it is too, for the same filters.
	own := nodeByID(t, resp, "a")
	if own.Status != "preprint" || own.Authors != "A. Author" {
		t.Errorf("library paper status = %q authors = %q", own.Status, own.Authors)
	}
}

// The on-demand routes merge into a map the client already holds, so they send
// every edge and leave it to the client to drop the ones it has no paper for.
func TestAddOutsidePapersWithoutAKnownSetKeepsEveryEdge(t *testing.T) {
	out := paperMapResponse{}
	added := addOutsidePapers(&out,
		[]db.PaperGraphCiter{{DOI: "10.1/X", Reach: 2, Cites: []string{"a", "b"}}},
		[]db.PaperGraphReference{{DOI: "10.1/ref", Title: "Ref", CitedBy: []string{"a", "b"}}},
		nil,
	)
	if len(added) != 4 || len(out.Links) != 4 || len(out.Nodes) != 2 {
		t.Fatalf("nodes = %d, links = %d, want 2 and 4", len(out.Nodes), len(out.Links))
	}
	if !hasLink(out, "doi:10.1/x", "a") || !hasLink(out, "b", "doi:10.1/ref") {
		t.Errorf("links = %+v, want citer → paper and paper → reference", out.Links)
	}
}

// A library paper carries its own citation count, the one its library pane
// shows, so the map does not give the same paper a second total. A paper never
// looked up sends none rather than a zero.
func TestBuildPaperMapCarriesLibraryCitationCount(t *testing.T) {
	n := 187
	resp := buildPaperMap(db.PaperGraph{
		Papers: []db.PaperGraphPaper{
			{ID: "a", Title: "Counted", Citers: 131, CitationCount: &n},
			{ID: "b", Title: "Never looked up"},
		},
	}, defaultCiterCap)

	if a := nodeByID(t, resp, "a"); a.Citations == nil || *a.Citations != 187 || a.CitedBy != 131 {
		t.Errorf("a = %+v, want citations 187 and cited_by 131", a)
	}
	if b := nodeByID(t, resp, "b"); b.Citations != nil {
		t.Errorf("b.Citations = %d, want none", *b.Citations)
	}
}

package discovery

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// filler returns n plain candidates with similarities spread evenly over
// [lo, hi], so a feed has enough known similarities for its percentiles.
func filler(n int, lo, hi float64) ([]db.DiscoveryCandidate, map[string]float64) {
	var out []db.DiscoveryCandidate
	sims := map[string]float64{}
	for i := 0; i < n; i++ {
		doi := fmt.Sprintf("10.9/fill-%02d", i)
		out = append(out, candidate(doi, 1, "2015"))
		sims[doi] = lo + (hi-lo)*float64(i)/float64(n-1)
	}
	return out, sims
}

func byDOI(items []Item) map[string]Item {
	m := map[string]Item{}
	for _, it := range items {
		m[it.DOI] = it
	}
	return m
}

// TestSemanticScalingFloorsAtZero pins the percentile scaling: a candidate
// below the feed's 20th percentile gains nothing, one at the top gains the
// full weight, and the raw cosine never enters the score directly.
func TestSemanticScalingFloorsAtZero(t *testing.T) {
	cands, sims := filler(20, 0.30, 0.70)
	low, high := candidate("10.1/low", 1, "2015"), candidate("10.1/high", 1, "2015")
	cands = append(cands, low, high)
	sims["10.1/low"], sims["10.1/high"] = 0.05, 0.95

	on := byDOI(Rank(cands, Options{Now: testNow, Limit: 100, Semantic: &Semantic{Mode: SemanticOn, Sims: sims}}))
	off := byDOI(Rank(cands, Options{Now: testNow, Limit: 100}))

	if on["10.1/low"].Semantic != 0 || on["10.1/low"].Score != off["10.1/low"].Score {
		t.Errorf("below the floor gained %v (score %v vs %v)", on["10.1/low"].Semantic, on["10.1/low"].Score, off["10.1/low"].Score)
	}
	if got := on["10.1/high"].Semantic; math.Abs(got-weightSemantic) > 1e-6 {
		t.Errorf("top of the feed gained %v, want %v", got, weightSemantic)
	}
	if !strings.Contains(strings.Join(on["10.1/high"].Signals, "|"), "Close to this collection's subject") {
		t.Errorf("top paper not explained: %v", on["10.1/high"].Signals)
	}
	if strings.Contains(strings.Join(on["10.1/low"].Signals, "|"), "Close to") {
		t.Errorf("low paper claims closeness: %v", on["10.1/low"].Signals)
	}
	if on["10.1/high"].SimilarityRank < 0.95 || on["10.1/low"].SimilarityRank != 0 {
		t.Errorf("ranks: high %v, low %v", on["10.1/high"].SimilarityRank, on["10.1/low"].SimilarityRank)
	}
}

// TestSemanticNeverCrossesAnOverlapTier pins the weight: with everything else
// equal, a paper citing one collection paper with the best similarity in the
// feed still ranks below one citing two with the worst.
func TestSemanticNeverCrossesAnOverlapTier(t *testing.T) {
	cands, sims := filler(20, 0.30, 0.70)
	one, two := candidate("10.1/one", 1, "2020"), candidate("10.1/two", 2, "2020")
	cands = append(cands, one, two)
	sims["10.1/one"], sims["10.1/two"] = 0.99, 0.01

	got := byDOI(Rank(cands, Options{Now: testNow, Limit: 100, Semantic: &Semantic{Mode: SemanticOn, Sims: sims}}))
	if got["10.1/one"].Score >= got["10.1/two"].Score {
		t.Errorf("semantic lifted a one-citation paper (%v) over a two-citation one (%v)",
			got["10.1/one"].Score, got["10.1/two"].Score)
	}
}

// TestWeakLaneFilterDropsOnlyWeakLanes pins the filter: a coupling or related
// row far from the subject is dropped, but a citing paper equally far, a weak
// row the cites lane also found, and a weak row with no vector all stay.
func TestWeakLaneFilterDropsOnlyWeakLanes(t *testing.T) {
	cands, sims := filler(40, 0.30, 0.70)
	weak := func(doi, lane string, lanes ...string) db.DiscoveryCandidate {
		c := candidate(doi, 1, "2024")
		c.Lane, c.Lanes, c.Strength = lane, append([]string{lane}, lanes...), 3
		return c
	}
	cands = append(cands,
		weak("10.1/coupling", db.LaneCoupling),
		weak("10.1/related", db.LaneRelated),
		weak("10.1/cites", db.LaneCites),
		weak("10.1/both", db.LaneCites, db.LaneCoupling),
		weak("10.1/unknown", db.LaneRelated),
	)
	for _, d := range []string{"10.1/coupling", "10.1/related", "10.1/cites", "10.1/both"} {
		sims[d] = 0.01
	}

	on := byDOI(Rank(cands, Options{Now: testNow, Limit: 100, Semantic: &Semantic{Mode: SemanticOn, Sims: sims}}))
	for _, d := range []string{"10.1/coupling", "10.1/related"} {
		if _, ok := on[d]; ok {
			t.Errorf("%s survived the weak-lane filter", d)
		}
	}
	for _, d := range []string{"10.1/cites", "10.1/both", "10.1/unknown"} {
		if _, ok := on[d]; !ok {
			t.Errorf("%s was dropped", d)
		}
	}

	shadow := byDOI(Rank(cands, Options{Now: testNow, Limit: 100, Semantic: &Semantic{Mode: SemanticShadow, Sims: sims}}))
	if _, ok := shadow["10.1/coupling"]; !ok {
		t.Error("shadow mode filtered the feed")
	}
}

// TestShadowModeReportsWithoutScoring pins shadow mode: items carry their
// similarity (the sort and the pane use it) but scores are untouched.
func TestShadowModeReportsWithoutScoring(t *testing.T) {
	cands, sims := filler(20, 0.30, 0.70)
	shadow := Rank(cands, Options{Now: testNow, Limit: 100, Semantic: &Semantic{Mode: SemanticShadow, Sims: sims}})
	off := byDOI(Rank(cands, Options{Now: testNow, Limit: 100}))
	for _, it := range shadow {
		if it.Similarity < 0 || it.SimilarityRank < 0 {
			t.Fatalf("%s has no similarity in shadow mode", it.DOI)
		}
		if it.Score != off[it.DOI].Score || it.Semantic != 0 {
			t.Fatalf("%s was scored in shadow mode", it.DOI)
		}
	}
	rep := CompareSemantic(cands, Options{Now: testNow, Semantic: &Semantic{Mode: SemanticShadow, Sims: sims}})
	if rep.Known != 20 || rep.Candidates != 20 {
		t.Errorf("shadow report = %+v", rep)
	}
}

// TestSemanticNeedsASample pins the sample floor: with too few known
// similarities the percentiles mean nothing, so nothing is scored or dropped.
func TestSemanticNeedsASample(t *testing.T) {
	c := candidate("10.1/rel", 1, "2024")
	c.Lane, c.Lanes = db.LaneRelated, []string{db.LaneRelated}
	items := Rank([]db.DiscoveryCandidate{c, candidate("10.1/x", 1, "2024")},
		Options{Now: testNow, Semantic: &Semantic{Mode: SemanticOn, Sims: map[string]float64{"10.1/rel": 0, "10.1/x": 0.9}}})
	if len(items) != 2 {
		t.Fatalf("got %d items", len(items))
	}
	for _, it := range items {
		if it.Semantic != 0 || it.SimilarityRank != -1 {
			t.Errorf("%s scored on a sample of two: %+v", it.DOI, it)
		}
	}
}

func unit(xs ...float32) []float32 { return Normalize(append([]float32(nil), xs...)) }

// TestCentresFindBothHalves pins the medoids: a collection about two things
// gets a centre in each, so a candidate squarely in one half is close to the
// collection even though it is far from the centroid between them.
func TestCentresFindBothHalves(t *testing.T) {
	var docs [][]float32
	for i := 0; i < 6; i++ {
		d := float32(i) * 0.01
		docs = append(docs, unit(1, d, 0), unit(0, d, 1))
	}
	cs := Centres(docs)
	if len(cs) < 3 {
		t.Fatalf("got %d centres, want the centroid and a medoid per half", len(cs))
	}
	inHalf := unit(1, 0, 0)
	if centroidOnly := Dot(inHalf, cs[0]); Similarity(inHalf, cs) <= centroidOnly+0.1 {
		t.Errorf("medoids did not help: best %v, centroid %v", Similarity(inHalf, cs), centroidOnly)
	}
	if again := Centres(docs); len(again) != len(cs) || Dot(again[1], cs[1]) < 0.9999 {
		t.Error("centres are not deterministic")
	}
	if small := Centres(docs[:4]); len(small) != 1 {
		t.Errorf("a small collection got %d centres, want its centroid", len(small))
	}
}

// TestEmbeddingTextNeedsAnAbstract pins the text a vector is made from.
func TestEmbeddingTextNeedsAnAbstract(t *testing.T) {
	if EmbeddingText("A title", "  ") != "" {
		t.Error("a title alone was embedded")
	}
	got := EmbeddingText("  A   title ", strings.Repeat("é", 2000))
	if !strings.HasPrefix(got, "A title\n\n") || len(got) > len("A title\n\n")+EmbeddingTextLimit {
		t.Errorf("text = %q…", got[:20])
	}
	if !strings.HasSuffix(got, "é") {
		t.Error("cut inside a rune")
	}
	if TextHash("a") == TextHash("b") {
		t.Error("hash collides")
	}
}

func TestSemanticModeFromEnv(t *testing.T) {
	for v, want := range map[string]SemanticMode{"": SemanticShadow, "1": SemanticOn, "on": SemanticOn, "off": SemanticOff, "shadow": SemanticShadow} {
		t.Setenv("DISCOVERY_SEMANTIC", v)
		if got := SemanticModeFromEnv(); got != want {
			t.Errorf("%q = %v, want %v", v, got, want)
		}
	}
}

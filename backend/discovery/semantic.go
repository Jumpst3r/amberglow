package discovery

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"math"
	"os"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// ── Semantic matching ───────────────────────────────────────────────────────
//
// Every other signal in the deterministic pass says how a candidate is tied to
// the collection. None says what it is about, so without this a coupling or
// related paper that shares the collection's vocabulary but not its subject
// would take a slot in the model's window as easily as one that fits.
// Similarity is that missing measure: each candidate's "title + abstract"
// vector against the collection's centres (its centroid and a few medoids),
// computed by the ranking worker and read here as a plain number per DOI.
//
// The raw cosine is never scored directly. Collections differ in how tight
// they are — a focused one has every candidate at 0.6, a broad one at 0.35 —
// so the term is scaled between the feed's own 20th and 95th percentiles. It
// is a nudge on the scale of impact: it can lift a paper within its tier and
// settle close calls, never carry a paper across an overlap tier on its own.

const (
	// weightSemantic is the most the semantic term adds, for a candidate at or
	// above the feed's 95th percentile. One cited collection paper is 24 and
	// two are 38, so a full semantic bonus cannot bridge that step.
	weightSemantic = 13.0

	// semanticFloorPct and semanticCeilPct bound the scaling; below the floor
	// the term is 0.
	semanticFloorPct = 0.20
	semanticCeilPct  = 0.95
	// semanticSignalPct is where a row starts saying so.
	semanticSignalPct = 0.80
	// weakLanePct is the similarity below which a row only the weak lanes
	// (shared references, related) found is dropped.
	weakLanePct = 0.10
	// minSemanticSample is how many candidates must have a similarity before
	// the percentiles mean anything. Below it the term is not applied at all.
	minSemanticSample = 12

	// EmbeddingTextLimit is how much of an abstract goes into a vector. The
	// opening states the problem and approach, which is what "about" means.
	EmbeddingTextLimit = 1500

	// MaxCentres bounds the medoids kept beside the centroid.
	MaxCentres = 5
	// medoidMinDocs is how many document vectors a collection needs before it
	// is split into clusters; a small one is described by its centroid.
	medoidMinDocs = 8
	kmeansRounds  = 12
)

// SemanticMode says what the semantic signal does to a feed.
type SemanticMode int

const (
	// SemanticOff ignores similarities entirely.
	SemanticOff SemanticMode = iota
	// SemanticShadow reports similarities on each item (the sort and the
	// detail pane use them) but leaves scores and the feed untouched, so the
	// rank changes it would cause can be logged before it is switched on.
	SemanticShadow
	// SemanticOn scores on similarity and drops weak-lane rows far from the
	// collection's subject.
	SemanticOn
)

// SemanticModeFromEnv reads DISCOVERY_SEMANTIC: "1"/"on"/"true" applies the
// signal, "0"/"off"/"false" ignores it, and anything else (the default) runs
// it in shadow mode.
func SemanticModeFromEnv() SemanticMode {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("DISCOVERY_SEMANTIC"))) {
	case "1", "on", "true", "yes":
		return SemanticOn
	case "0", "off", "false", "no":
		return SemanticOff
	default:
		return SemanticShadow
	}
}

// Semantic is the similarity of a feed's candidates to their collection.
type Semantic struct {
	Mode SemanticMode
	// Sims maps a lower-cased DOI to its best cosine against the collection's
	// centres. A candidate absent from it has no vector yet.
	Sims map[string]float64
}

// semanticScale is the feed-relative scale similarities are read on.
type semanticScale struct {
	sorted []float64 // every known similarity in the feed, ascending
	floor  float64
	ceil   float64
	signal float64
	weak   float64
}

func newSemanticScale(s *Semantic, keys []string) *semanticScale {
	if s == nil || s.Mode == SemanticOff || len(s.Sims) == 0 {
		return nil
	}
	var vals []float64
	for _, k := range keys {
		if v, ok := s.Sims[k]; ok {
			vals = append(vals, v)
		}
	}
	if len(vals) < minSemanticSample {
		return nil
	}
	sort.Float64s(vals)
	sc := &semanticScale{
		sorted: vals,
		floor:  percentile(vals, semanticFloorPct),
		ceil:   percentile(vals, semanticCeilPct),
		signal: percentile(vals, semanticSignalPct),
		weak:   percentile(vals, weakLanePct),
	}
	return sc
}

// term is the score the semantic signal adds for one similarity.
func (sc *semanticScale) term(sim float64) float64 {
	if sc == nil {
		return 0
	}
	span := sc.ceil - sc.floor
	if span <= 1e-9 {
		return 0
	}
	return weightSemantic * clamp01((sim-sc.floor)/span)
}

// rank is the fraction of the feed's known similarities below sim, 0-1.
func (sc *semanticScale) rank(sim float64) float64 {
	if sc == nil || len(sc.sorted) == 0 {
		return -1
	}
	i := sort.SearchFloat64s(sc.sorted, sim)
	return math.Round(float64(i)/float64(len(sc.sorted))*100) / 100
}

// percentile is the value at fraction p of an ascending list, interpolated.
func percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	pos := p * float64(len(sorted)-1)
	lo := int(math.Floor(pos))
	hi := int(math.Ceil(pos))
	if lo == hi {
		return sorted[lo]
	}
	f := pos - float64(lo)
	return sorted[lo]*(1-f) + sorted[hi]*f
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// weakLaneOnly reports whether a candidate was found only by the lanes most
// prone to vocabulary overlap without topical fit.
func weakLaneOnly(lanes []string) bool {
	if len(lanes) == 0 {
		return false
	}
	for _, l := range lanes {
		if l != db.LaneCoupling && l != db.LaneRelated {
			return false
		}
	}
	return true
}

// ── Vectors ─────────────────────────────────────────────────────────────────

// EmbeddingText is the text a candidate or a library document is embedded
// from: its title, then the opening of its abstract. "" when there is no
// abstract: a title alone is too thin to place a paper, and a missing vector
// scores 0, never a penalty.
func EmbeddingText(title, abstract string) string {
	a := strings.Join(strings.Fields(abstract), " ")
	if a == "" {
		return ""
	}
	if len(a) > EmbeddingTextLimit {
		n := EmbeddingTextLimit
		for n > 0 && !utf8.RuneStart(a[n]) {
			n--
		}
		a = a[:n]
	}
	t := strings.Join(strings.Fields(title), " ")
	if t == "" {
		return a
	}
	return t + "\n\n" + a
}

// TextHash fingerprints the text a vector was made from.
func TextHash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:12])
}

// Normalize scales v to unit length in place and returns it. A zero vector is
// returned unchanged.
func Normalize(v []float32) []float32 {
	var n float64
	for _, x := range v {
		n += float64(x) * float64(x)
	}
	if n == 0 {
		return v
	}
	inv := 1 / math.Sqrt(n)
	for i := range v {
		v[i] = float32(float64(v[i]) * inv)
	}
	return v
}

// Dot is the dot product of two vectors, the cosine when both are unit
// length. Vectors of different lengths are incomparable and score 0.
func Dot(a, b []float32) float64 {
	if len(a) != len(b) {
		return 0
	}
	var s float64
	for i := range a {
		s += float64(a[i]) * float64(b[i])
	}
	return s
}

// WeightedMean is the normalised weighted mean of vectors of one length;
// a nil weights treats them equally. nil when there is nothing to average.
func WeightedMean(vectors [][]float32, weights []float64) []float32 {
	if len(vectors) == 0 {
		return nil
	}
	dims := len(vectors[0])
	acc := make([]float64, dims)
	var total float64
	for i, v := range vectors {
		if len(v) != dims {
			continue
		}
		w := 1.0
		if weights != nil && i < len(weights) {
			w = weights[i]
		}
		if w <= 0 {
			continue
		}
		total += w
		for j, x := range v {
			acc[j] += w * float64(x)
		}
	}
	if total == 0 {
		return nil
	}
	out := make([]float32, dims)
	for j := range acc {
		out[j] = float32(acc[j] / total)
	}
	return Normalize(out)
}

// Similarity is a candidate vector's best cosine against a collection's
// centres.
func Similarity(v []float32, centres [][]float32) float64 {
	best := math.Inf(-1)
	for _, c := range centres {
		if s := Dot(v, c); s > best {
			best = s
		}
	}
	if math.IsInf(best, -1) {
		return 0
	}
	return math.Round(best*10000) / 10000
}

// Centres describes a collection by its normalised document vectors: the
// centroid first, then, for a collection large enough to have parts, the
// medoid of each of up to MaxCentres k-means clusters (the real document
// nearest each cluster's mean, so a centre is always something the collection
// actually holds). Deterministic: the same vectors give the same centres.
func Centres(docs [][]float32) [][]float32 {
	var vecs [][]float32
	for _, d := range docs {
		if len(d) > 0 && (len(vecs) == 0 || len(d) == len(vecs[0])) {
			vecs = append(vecs, d)
		}
	}
	centroid := WeightedMean(vecs, nil)
	if centroid == nil {
		return nil
	}
	out := [][]float32{centroid}
	if len(vecs) < medoidMinDocs {
		return out
	}
	k := len(vecs) / 10
	if k < 2 {
		k = 2
	}
	if k > MaxCentres {
		k = MaxCentres
	}

	// Farthest-point seeding from the centroid: deterministic, and it puts the
	// first seeds on the collection's distinct parts rather than its middle.
	means := make([][]float32, 0, k)
	far := func(from [][]float32) int {
		best, at := math.Inf(1), -1
		for i, v := range vecs {
			near := math.Inf(-1)
			for _, m := range from {
				if s := Dot(v, m); s > near {
					near = s
				}
			}
			if near < best {
				best, at = near, i
			}
		}
		return at
	}
	seeds := [][]float32{centroid}
	for len(means) < k {
		i := far(seeds)
		if i < 0 {
			break
		}
		m := append([]float32(nil), vecs[i]...)
		means = append(means, m)
		seeds = append(seeds, m)
	}

	assign := make([]int, len(vecs))
	for round := 0; round < kmeansRounds; round++ {
		changed := false
		for i, v := range vecs {
			best, at := math.Inf(-1), 0
			for j, m := range means {
				if s := Dot(v, m); s > best {
					best, at = s, j
				}
			}
			if assign[i] != at {
				changed = true
				assign[i] = at
			}
		}
		for j := range means {
			var members [][]float32
			for i, a := range assign {
				if a == j {
					members = append(members, vecs[i])
				}
			}
			if m := WeightedMean(members, nil); m != nil {
				means[j] = m
			}
		}
		if !changed && round > 0 {
			break
		}
	}

	used := map[int]bool{}
	for j, m := range means {
		best, at := math.Inf(-1), -1
		size := 0
		for i, v := range vecs {
			if assign[i] != j {
				continue
			}
			size++
			if s := Dot(v, m); s > best {
				best, at = s, i
			}
		}
		// A cluster of one is an outlier, not a part of the collection.
		if at < 0 || size < 2 || used[at] {
			continue
		}
		used[at] = true
		out = append(out, vecs[at])
	}
	return out
}

// VectorsFingerprint hashes a set of vectors, independent of their order, so
// centres are only recomputed when the documents behind them change.
func VectorsFingerprint(ids []string, model string) string {
	sorted := append([]string(nil), ids...)
	sort.Strings(sorted)
	h := sha256.New()
	h.Write([]byte(model))
	var n [8]byte
	binary.LittleEndian.PutUint64(n[:], uint64(len(sorted)))
	h.Write(n[:])
	for _, id := range sorted {
		h.Write([]byte(id))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil)[:12])
}

// ShadowReport is what switching the semantic signal on would do to the top
// of one feed: how many of today's top ten would stay in it, how far the one
// moved most went, and how many weak-lane rows the filter would drop.
type ShadowReport struct {
	Known      int // candidates with a similarity
	TopKept    int // of the top 10 without the signal, how many stay in the top 10
	MaxMove    int // the largest position change within the top 10
	WeakDrops  int // weak-lane rows the filter would drop
	Candidates int
}

// CompareSemantic ranks the same candidates with the semantic signal off and
// on, for shadow-mode logging. It never changes a feed.
func CompareSemantic(candidates []db.DiscoveryCandidate, opts Options) ShadowReport {
	rep := ShadowReport{Candidates: len(candidates)}
	if opts.Semantic == nil {
		return rep
	}
	off, on := opts, opts
	offSem, onSem := *opts.Semantic, *opts.Semantic
	offSem.Mode, onSem.Mode = SemanticShadow, SemanticOn
	off.Semantic, on.Semantic = &offSem, &onSem
	off.Limit, on.Limit = len(candidates)+1, len(candidates)+1
	before, after := Rank(candidates, off), Rank(candidates, on)
	for _, it := range before {
		if it.Similarity >= 0 {
			rep.Known++
		}
	}
	rep.WeakDrops = len(before) - len(after)
	pos := make(map[string]int, len(after))
	for i, it := range after {
		pos[strings.ToLower(it.DOI)] = i
	}
	for i, it := range before[:min(10, len(before))] {
		j, ok := pos[strings.ToLower(it.DOI)]
		if ok && j < 10 {
			rep.TopKept++
		}
		if !ok {
			continue
		}
		move := j - i
		if move < 0 {
			move = -move
		}
		if move > rep.MaxMove {
			rep.MaxMove = move
		}
	}
	return rep
}

// SimilarityFloor is the similarity below which a topic-watch match is too
// far from its collection to keep: the 20th percentile of the collection's
// known candidate similarities, the same floor the score is scaled from.
// false when too few are known for a percentile to mean anything.
func SimilarityFloor(sims map[string]float64) (float64, bool) {
	if len(sims) < minSemanticSample {
		return 0, false
	}
	vals := make([]float64, 0, len(sims))
	for _, v := range sims {
		vals = append(vals, v)
	}
	sort.Float64s(vals)
	return percentile(vals, semanticFloorPct), true
}

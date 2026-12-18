// Package discovery turns the citation signal behind one collection into a
// ranked reading feed for that collection.
//
// A collection is a thematic segment of a library, so discovery answers a
// question that is asked once per collection: of everything citing *these*
// papers, what should be read next? Nothing about another collection may enter
// that answer — not as a scoring signal, not as prompt context, not as a filter
// the reader has to undo.
//
// Ranking happens in two passes:
//
//  1. A deterministic pass (this file) scores every candidate from signals that
//     are always available — how many of the collection's papers it cites, how
//     recent it is, whether the papers it builds on are ones the user actually
//     reads, and how complete its metadata is. It is fast, it needs no network,
//     and it is what the page renders first.
//
//  2. An LLM pass (llm.go) reranks the top slice of that feed against a short
//     description of the collection and writes the one-line "why this matters"
//     each recommendation carries. It runs on the light model, is reused while
//     it still covers the window (Ranking.Covers), and is strictly additive:
//     when it fails or is disabled the deterministic feed still stands.
package discovery

import (
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// Signal weights. They are expressed on a common 0-100-ish scale so a change to
// one is legible against the others; the absolute total is never shown to the
// user, only the ordering it produces.
const (
	// weightOverlap scales log2(1+overlap). One shared citation is already
	// meaningful (24), five is much stronger (62), fifty is not 50x better.
	// Overlap is the strongest signal in the feed by design: it is the only one
	// grounded in the collection itself rather than in the citing paper.
	weightOverlap = 24.0

	// Recency of the citing paper. Discovery's promise is "newer work building
	// on what you have", so a 2-year-old citer beats a 15-year-old one.
	// Recency lifts a paper within its overlap tier rather than across tiers:
	// a 2005 paper citing three of the collection's papers still outranks a
	// 2026 one citing a single paper.
	recencyFresh   = 18.0 // published within the last year
	recencyRecent  = 13.0 // within 3 years
	recencyMid     = 7.0  // within 6 years
	recencyOld     = 3.0  // within 10 years
	recencyUnknown = 2.0  // no year at all: don't reward, don't bury

	// Seed affinity: signals that the papers being cited are ones the user is
	// actually working with, rather than dormant entries in the collection.
	affinityReadLater = 8.0
	affinityOpened    = 6.0
	affinityFreshSeed = 8.0 // a seed added in the last 30 days
	affinityWarmSeed  = 4.0 // a seed added in the last 90 days

	// Metadata completeness. An untitled row is nearly unusable in a feed, so
	// the title carries real weight; venue and authors are smaller nudges.
	completeTitle   = 8.0
	completeAuthors = 3.0
	completeVenue   = 4.0

	// Citation impact: the candidate's own standing in the field, measured as
	// citations per year since publication so a two-year-old paper is not
	// judged against a twenty-year-old one's lifetime total. log2 keeps it
	// sub-linear (1/yr = 4, 3/yr = 8, 7/yr = 12) and the cap keeps a landmark
	// paper from jumping an overlap tier on fame alone: impact can lift a
	// paper within its tier and settle close calls between tiers, but the
	// collection itself stays the strongest voice in the ranking.
	weightImpact = 4.0
	impactCap    = 14.0

	// Venue. A peer-reviewed venue is a small, broad nudge over a preprint
	// server. A venue the researcher follows, or one this collection's own
	// papers appeared in, is a much stronger hint of topical fit — the same
	// community reviewed it — and the two are not stacked.
	venuePeerReviewed = 3.0
	venueFollowed     = 7.0
	venueInCollection = 6.0
)

// Venue-match kinds carried on an Item, so the LLM prompt and the UI can say
// *why* the venue mattered.
const (
	VenueMatchFollowed   = "followed"
	VenueMatchCollection = "collection"
)

// Item is a scored discovery candidate: everything the API returns for one
// recommended paper.
type Item struct {
	db.DiscoveryCandidate

	// Score is the deterministic relevance score, higher is better.
	Score float64 `json:"score"`
	// Signals are short human-readable labels for why this paper ranks where
	// it does. They are what the UI shows when no LLM reason is available.
	Signals []string `json:"signals"`

	// Reason is the LLM's one-line case for this paper, "" when the ranking
	// pass has not run or did not pick it.
	Reason string `json:"reason,omitempty"`
	// LLMRelevance is the model's own 0-100 rating, -1 when unrated.
	LLMRelevance int `json:"llm_relevance"`

	// CitationsPerYear is CitedBy spread over the paper's age (at least one
	// year), -1 when the count is unknown.
	CitationsPerYear float64 `json:"citations_per_year"`
	// PeerReviewed is true for journal and conference venues, false for
	// preprint servers and unknown venues.
	PeerReviewed bool `json:"peer_reviewed"`
	// Preprint is true when the venue is a repository (arXiv, bioRxiv, ...).
	Preprint bool `json:"preprint"`
	// VenueMatch is VenueMatchFollowed, VenueMatchCollection or "".
	VenueMatch string `json:"venue_match,omitempty"`

	// Abstract is filled for the papers a ranking pass is about to show the
	// model, so it can judge topical fit from more than a title. It is not
	// sent to the page, which looks abstracts up for the paper it opens.
	Abstract string `json:"-"`

	// IsNew marks a paper discovery first learnt of after the reader's
	// previous visit to this collection. Set by the feed handler.
	IsNew bool `json:"is_new,omitempty"`

	// Similarity is the paper's best cosine against the collection's centres,
	// -1 when it has no vector yet. SimilarityRank is where that sits in this
	// feed, 0-1 (0.9: closer than 90% of the feed's papers), -1 when unknown
	// or when too few of the feed's papers have vectors to say.
	Similarity     float64 `json:"similarity"`
	SimilarityRank float64 `json:"similarity_rank"`
	// Semantic is the score the similarity added, 0 unless the signal is on.
	Semantic float64 `json:"semantic,omitempty"`

	// IssueYear is the year the paper's sources gave when it lies ahead of
	// the clock: the cover date of a journal issue not out yet. PubYear then
	// holds the current year, since a paper found citing the library is out
	// already. Empty otherwise.
	IssueYear string `json:"issue_year,omitempty"`
}

// Options bound how large a feed to build.
type Options struct {
	// Now is the clock used for recency scoring. Zero means time.Now().
	Now time.Time
	// Limit caps the returned feed.
	Limit int
	// FollowedVenues are the venues the researcher follows (names or
	// abbreviations).
	FollowedVenues []string
	// CollectionVenues are the venues this collection's own papers appeared
	// in. Nothing from another collection belongs here.
	CollectionVenues []string
	// Feedback is what the reader's verdicts in this collection teach, nil
	// when they have given none.
	Feedback *Feedback
	// Semantic is the candidates' similarity to this collection, nil when
	// none is known.
	Semantic *Semantic
}

func (o Options) withDefaults() Options {
	if o.Now.IsZero() {
		o.Now = time.Now()
	}
	if o.Limit <= 0 {
		o.Limit = 120
	}
	return o
}

// Rank scores every candidate and returns the best `Limit` of them, sorted
// best-first. Every candidate is tied to the same collection, so score order is
// the whole answer; there are no quotas.
func Rank(candidates []db.DiscoveryCandidate, opts Options) []Item {
	opts = opts.withDefaults()

	vc := venueContext{
		followed:   newVenueSet(opts.FollowedVenues),
		collection: newVenueSet(opts.CollectionVenues),
	}
	keys := make([]string, len(candidates))
	for i, c := range candidates {
		keys[i] = strings.ToLower(strings.TrimSpace(c.DOI))
	}
	sem := newSemanticScale(opts.Semantic, keys)
	apply := sem != nil && opts.Semantic.Mode == SemanticOn

	items := make([]Item, 0, len(candidates))
	for i, c := range candidates {
		sim, known := -1.0, false
		if opts.Semantic != nil && opts.Semantic.Mode != SemanticOff {
			sim, known = opts.Semantic.Sims[keys[i]]
			if !known {
				sim = -1
			}
		}
		// The lanes most prone to vocabulary overlap without topical fit lose
		// the rows furthest from the collection's subject before they can take
		// a slot in the model's window.
		if apply && known && weakLaneOnly(c.Lanes) && sim < sem.weak {
			continue
		}
		it := score(c, opts.Now, vc, opts.Feedback)
		it.Similarity, it.SimilarityRank = sim, -1
		if known {
			it.SimilarityRank = sem.rank(sim)
		}
		if apply && known {
			if t := sem.term(sim); t > 0 {
				it.Semantic = math.Round(t*100) / 100
				it.Score = math.Round((it.Score+t)*100) / 100
			}
			if sim >= sem.signal {
				it.Signals = append(it.Signals, "Close to this collection's subject")
			}
		}
		items = append(items, it)
	}
	sortItems(items)
	if len(items) > opts.Limit {
		items = items[:opts.Limit]
	}
	if items == nil {
		return []Item{}
	}
	return items
}

// score turns one candidate into a scored item. It is deterministic: the same
// candidate and clock always produce the same score and signal list.
func score(c db.DiscoveryCandidate, now time.Time, vc venueContext, fb *Feedback) Item {
	it := Item{DiscoveryCandidate: c, LLMRelevance: -1, CitationsPerYear: -1, Similarity: -1, SimilarityRank: -1}
	if issue, ok := futureYear(c.PubYear, now); ok {
		it.IssueYear = issue
		it.PubYear = strconv.Itoa(now.Year())
	}

	var s float64
	var signals []string

	if tie, signal := laneScore(c); tie > 0 {
		s += tie
		signals = append(signals, signal)
	}
	if extra := alsoFound(c); len(extra) > 0 {
		s += laneBonus * float64(len(extra))
		signals = append(signals, extra...)
	}

	age, known := paperAge(c.PubYear, now)
	switch {
	case c.Lane == db.LaneFoundation:
		// A foundation is wanted because the collection keeps building on
		// it, which is usually because it is not new. Age neither lifts nor
		// buries it.
		s += recencyMid
	case !known:
		s += recencyUnknown
	case age <= 1:
		s += recencyFresh
		signals = append(signals, "Published this year")
	case age <= 3:
		s += recencyRecent
		signals = append(signals, "Published in the last 3 years")
	case age <= 6:
		s += recencyMid
	case age <= 10:
		s += recencyOld
	}

	if c.SeedReadLater {
		s += affinityReadLater
		signals = append(signals, "Builds on a paper in your Read Later list")
	}
	if c.SeedOpened {
		s += affinityOpened
		signals = append(signals, "Builds on a paper you have been reading")
	}
	if !c.NewestSeedAt.IsZero() {
		switch d := now.Sub(c.NewestSeedAt); {
		case d <= 30*24*time.Hour:
			s += affinityFreshSeed
			signals = append(signals, "Follows a paper you added recently")
		case d <= 90*24*time.Hour:
			s += affinityWarmSeed
		}
	}

	if c.CitedBy >= 0 {
		years := 1
		if known && age > 0 {
			years = age
		} else if !known {
			// No year: assume a middle-aged paper rather than crediting the
			// whole lifetime count to a single year.
			years = 5
		}
		perYear := float64(c.CitedBy) / float64(years)
		it.CitationsPerYear = math.Round(perYear*10) / 10
		s += math.Min(impactCap, weightImpact*math.Log2(1+perYear))
		switch {
		case c.CitedBy >= 100:
			signals = append(signals, "Widely cited ("+formatCount(c.CitedBy)+" citations)")
		case known && age <= 3 && perYear >= 10:
			signals = append(signals, "Gaining citations quickly ("+formatCount(c.CitedBy)+" so far)")
		case c.CitedBy >= 25:
			signals = append(signals, "Cited "+formatCount(c.CitedBy)+" times")
		}
	}

	kind := venueKind(c.VenueType, c.DOI)
	it.PeerReviewed = kind == venuePeer
	it.Preprint = kind == venuePreprint
	if it.PeerReviewed {
		s += venuePeerReviewed
	}
	switch {
	case vc.followed.matches(c.Venue):
		s += venueFollowed
		it.VenueMatch = VenueMatchFollowed
		signals = append(signals, "Published in a venue you follow")
	case vc.collection.matches(c.Venue):
		s += venueInCollection
		it.VenueMatch = VenueMatchCollection
		signals = append(signals, "Same venue as papers in this collection")
	}

	if d, signal := fb.adjust(c); d != 0 {
		s += d
		if signal != "" {
			signals = append(signals, signal)
		}
	}

	if strings.TrimSpace(c.Title) != "" {
		s += completeTitle
	}
	if strings.TrimSpace(c.Authors) != "" {
		s += completeAuthors
	}
	if strings.TrimSpace(c.Venue) != "" {
		s += completeVenue
	}

	it.Score = math.Round(s*100) / 100
	it.Signals = signals
	return it
}

// paperAge returns how many years old a four-digit publication year is. The
// second result is false when the year is missing or not plausible, so callers
// can distinguish "old" from "unknown".
func paperAge(pubYear string, now time.Time) (int, bool) {
	y, err := strconv.Atoi(strings.TrimSpace(pubYear))
	if err != nil || y < 1500 || y > now.Year()+2 {
		return 0, false
	}
	age := now.Year() - y
	if age < 0 {
		age = 0
	}
	return age, true
}

// futureYear reports a plausible publication year later than now's, as
// written. Journals date an issue ahead of its release and papers published
// online first carry that date; a list showing "2027" in 2026 reads as a bug.
// A year further out than paperAge accepts is noise, not an issue date, and is
// left alone.
func futureYear(pubYear string, now time.Time) (string, bool) {
	y, err := strconv.Atoi(strings.TrimSpace(pubYear))
	if err != nil || y <= now.Year() || y > now.Year()+2 {
		return "", false
	}
	return strconv.Itoa(y), true
}

// sortItems orders items best-first, with deterministic tie-breaking so equal
// scores do not shuffle between requests.
func sortItems(items []Item) {
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		if a.Overlap != b.Overlap {
			return a.Overlap > b.Overlap
		}
		if a.PubYear != b.PubYear {
			return a.PubYear > b.PubYear
		}
		return a.DOI < b.DOI
	})
}

// formatCount renders a count with thousands separators ("1,234").
func formatCount(n int) string {
	str := strconv.Itoa(n)
	if n < 1000 {
		return str
	}
	var b strings.Builder
	pre := len(str) % 3
	if pre > 0 {
		b.WriteString(str[:pre])
	}
	for i := pre; i < len(str); i += 3 {
		if b.Len() > 0 {
			b.WriteByte(',')
		}
		b.WriteString(str[i : i+3])
	}
	return b.String()
}

type venueClass int

const (
	venueUnknown venueClass = iota
	venuePeer
	venuePreprint
)

// preprintDOIPrefixes are DOI registrants that only ever mint preprints, used
// when OpenAlex has not told us the venue type: arXiv, bioRxiv/medRxiv,
// Research Square, SSRN, Preprints.org, ChemRxiv.
var preprintDOIPrefixes = []string{
	"10.48550/", "10.1101/", "10.21203/", "10.2139/", "10.20944/", "10.26434/",
}

// venueKind classifies a venue from its OpenAlex source type, falling back to
// the DOI registrant for known preprint servers.
func venueKind(venueType, doi string) venueClass {
	switch strings.ToLower(strings.TrimSpace(venueType)) {
	case "journal", "conference", "book series":
		return venuePeer
	case "repository":
		return venuePreprint
	}
	d := strings.ToLower(strings.TrimSpace(doi))
	for _, p := range preprintDOIPrefixes {
		if strings.HasPrefix(d, p) {
			return venuePreprint
		}
	}
	return venueUnknown
}

// The publication status a surface outside ranking can show for a paper.
const (
	StatusPublished = "published"
	StatusPreprint  = "preprint"
)

// VenueStatus says whether a paper is peer-reviewed, a preprint, or neither is
// known — the empty string, which is a real answer: most citers have not been
// looked up yet, and calling them either would be a guess.
func VenueStatus(venueType, doi string) string {
	switch venueKind(venueType, doi) {
	case venuePeer:
		return StatusPublished
	case venuePreprint:
		return StatusPreprint
	}
	return ""
}

type venueContext struct {
	followed   venueSet
	collection venueSet
}

// venueSet matches a free-text venue name against a list of venues the way a
// researcher would: "Proceedings of the IEEE/CVF Conference on Computer Vision
// and Pattern Recognition (CVPR)" is the same venue as "CVPR". Full names
// match on their normalised form; acronyms match as a whole word inside the
// candidate's venue name.
type venueSet struct {
	names    map[string]struct{}
	acronyms map[string]struct{}
}

func newVenueSet(venues []string) venueSet {
	vs := venueSet{names: map[string]struct{}{}, acronyms: map[string]struct{}{}}
	for _, v := range venues {
		n := normaliseVenue(v)
		if n == "" {
			continue
		}
		vs.names[n] = struct{}{}
		if t := strings.TrimSpace(v); isAcronym(t) {
			vs.acronyms[strings.ToLower(t)] = struct{}{}
		}
		// A parenthesised acronym in a full name, "... Recognition (CVPR)".
		if i, j := strings.LastIndex(v, "("), strings.LastIndex(v, ")"); i >= 0 && j > i {
			if a := strings.TrimSpace(v[i+1 : j]); isAcronym(a) {
				vs.acronyms[strings.ToLower(a)] = struct{}{}
			}
		}
	}
	return vs
}

func (vs venueSet) matches(venue string) bool {
	if len(vs.names) == 0 {
		return false
	}
	n := normaliseVenue(venue)
	if n == "" {
		return false
	}
	if _, ok := vs.names[n]; ok {
		return true
	}
	for _, tok := range strings.Fields(n) {
		if _, ok := vs.acronyms[tok]; ok {
			return true
		}
	}
	return false
}

// normaliseVenue lower-cases a venue and reduces it to space-separated
// alphanumeric words, dropping years so "NeurIPS 2023" matches "NeurIPS".
func normaliseVenue(v string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(v) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r > 127 {
			b.WriteRune(r)
		} else {
			b.WriteByte(' ')
		}
	}
	words := strings.Fields(b.String())
	out := words[:0]
	for _, w := range words {
		if len(w) == 4 && (strings.HasPrefix(w, "19") || strings.HasPrefix(w, "20")) {
			if _, err := strconv.Atoi(w); err == nil {
				continue
			}
		}
		out = append(out, w)
	}
	return strings.Join(out, " ")
}

// isAcronym reports whether s looks like a venue acronym: 3-10 characters,
// no spaces, mostly upper-case letters ("CVPR", "NeurIPS", "ICML", "TPAMI").
func isAcronym(s string) bool {
	if len(s) < 3 || len(s) > 10 || strings.ContainsAny(s, " \t") {
		return false
	}
	upper := 0
	for _, r := range s {
		if r >= 'A' && r <= 'Z' {
			upper++
		} else if !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9') {
			return false
		}
	}
	return upper >= 2
}

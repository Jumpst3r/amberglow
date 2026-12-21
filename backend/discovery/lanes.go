package discovery

import (
	"math"
	"strconv"
	"strings"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// ── Lanes ───────────────────────────────────────────────────────────────────
//
// Papers that cite the collection are the obvious candidates, but they alone
// miss parallel work that has not found the collection yet, the classics
// the collection keeps citing without the reader owning them, and new work by
// the people the reader follows. Each of those is a lane (db.Lane*), and a
// feed is the union of its lanes, ranked together.
//
// Lanes are not equally strong evidence, and the weights say so. Citing the
// collection is a direct link from the paper to the reader's reading list. A
// reference several of the collection's papers cite is the same link in the
// other direction, and nearly as strong. Sharing references, being listed as
// related, or being by a followed author are indirect, so they need more of
// it to compete: a paper sharing five references ranks with one citing a
// single collection paper, not above it.

const (
	weightFoundation = 20.0 // log2(1+citers in the collection); 2 citers = 32
	weightCoupling   = 10.0 // log2(1+references shared); 3 = 20, 7 = 30
	weightRelated    = 11.0 // log2(1+collection papers related to); 1 = 11
	weightAuthor     = 16.0 // flat: a followed author's new paper
	// weightWatch scales a topic-watch match by its rank (Strength 100 for
	// the best match). Weaker than sharing three references: the only tie is
	// a query string, which is why semantic similarity matters most here.
	weightWatch = 14.0
	// laneBonus rewards a paper several lanes found independently.
	laneBonus = 5.0
)

// lanePriority orders lanes for a paper found by several: the strongest names
// the row.
var lanePriority = map[string]int{
	db.LaneCites:      0,
	db.LaneFoundation: 1,
	db.LaneCoupling:   2,
	db.LaneRelated:    3,
	db.LaneAuthor:     4,
	db.LaneWatch:      5,
}

// MergeLanes unions candidate lists from several lanes into one list with a
// row per paper (DOIs compared case-insensitively). A paper found by several
// lanes is labelled with the strongest, keeps that lane's seeds and strength,
// lists every lane it was found by, and takes any metadata the strongest lane
// lacked from the others.
func MergeLanes(lists ...[]db.DiscoveryCandidate) []db.DiscoveryCandidate {
	at := map[string]int{}
	var out []db.DiscoveryCandidate
	for _, list := range lists {
		for _, c := range list {
			key := strings.ToLower(strings.TrimSpace(c.DOI))
			if key == "" {
				continue
			}
			if c.Lane == "" {
				c.Lane = db.LaneCites
			}
			if len(c.Lanes) == 0 {
				c.Lanes = []string{c.Lane}
			}
			i, seen := at[key]
			if !seen {
				at[key] = len(out)
				out = append(out, c)
				continue
			}
			cur := &out[i]
			lanes := unionLanes(cur.Lanes, c.Lanes)
			if lanePriority[c.Lane] < lanePriority[cur.Lane] {
				fillCandidateGaps(&c, *cur)
				*cur = c
			} else {
				fillCandidateGaps(cur, c)
			}
			cur.Lanes = lanes
			cur.Watches = unionLanes(cur.Watches, c.Watches)
			if len(cur.Watches) == 0 {
				cur.Watches = nil
			}
		}
	}
	return out
}

func unionLanes(a, b []string) []string {
	out := append([]string{}, a...)
	for _, l := range b {
		found := false
		for _, x := range out {
			if x == l {
				found = true
				break
			}
		}
		if !found {
			out = append(out, l)
		}
	}
	return out
}

// fillCandidateGaps copies bibliographic fields src has and dst lacks.
func fillCandidateGaps(dst *db.DiscoveryCandidate, src db.DiscoveryCandidate) {
	if strings.TrimSpace(dst.Title) == "" {
		dst.Title = src.Title
	}
	if strings.TrimSpace(dst.Authors) == "" {
		dst.Authors = src.Authors
	}
	if dst.PubYear == "" {
		dst.PubYear = src.PubYear
	}
	if dst.Venue == "" {
		dst.Venue = src.Venue
	}
	if dst.VenueType == "" {
		dst.VenueType = src.VenueType
	}
	if dst.CitedBy < 0 {
		dst.CitedBy = src.CitedBy
	}
	if len(dst.FollowedAuthors) == 0 {
		dst.FollowedAuthors = src.FollowedAuthors
	}
	if dst.FirstSeenAt.IsZero() || (!src.FirstSeenAt.IsZero() && src.FirstSeenAt.Before(dst.FirstSeenAt)) {
		dst.FirstSeenAt = src.FirstSeenAt
	}
}

// laneScore is a candidate's tie-to-the-collection term and the signal that
// explains it, by lane; for the cites lane it is the overlap term.
func laneScore(c db.DiscoveryCandidate) (float64, string) {
	n := c.Overlap
	switch c.Lane {
	case db.LaneFoundation:
		return weightFoundation * math.Log2(1+float64(n)),
			"Cited by " + strconv.Itoa(n) + " papers in this collection, and not in your library"
	case db.LaneCoupling:
		return weightCoupling * math.Log2(1+float64(c.Strength)),
			"Shares " + plural(c.Strength, "reference") + " with this collection"
	case db.LaneRelated:
		return weightRelated * math.Log2(1+float64(n)),
			"Related to " + plural(n, "paper") + " in this collection"
	case db.LaneAuthor:
		who := "an author you follow"
		if len(c.FollowedAuthors) > 0 {
			who = strings.Join(c.FollowedAuthors, ", ") + ", whom you follow"
		}
		return weightAuthor, "New work by " + who
	case db.LaneWatch:
		return weightWatch * float64(c.Strength) / 100, "Matches your watch " + watchList(c.Watches)
	default:
		if n <= 0 {
			return 0, ""
		}
		return weightOverlap * math.Log2(1+specificOverlap(c)), "Cites " + plural(n, "paper") + " in this collection"
	}
}

// seedCitationScale is the citation count at which citing a library paper
// starts to count for less: below a few hundred citations a paper is a
// particular piece of work, and citing it says the candidate is about it.
const seedCitationScale = 1000.0

// seedWeight is how much citing one library paper says about a candidate:
// 1 for a niche paper (or one whose count is unknown), falling with how
// widely the paper is cited. Citing a 100k-citation classic counts about a
// sixth; almost everything in the field cites it.
//
//	1/log2(2 + citations/1000): 100 → 0.93, 1k → 0.63, 10k → 0.28, 100k → 0.15
func seedWeight(citations *int) float64 {
	if citations == nil || *citations <= 0 {
		return 1
	}
	return math.Min(1, 1/math.Log2(2+float64(*citations)/seedCitationScale))
}

// specificOverlap is the cites lane's overlap with each library paper
// weighted by seedWeight, so a paper citing two famous classics is not
// scored as building on the collection twice over. A candidate without seed
// rows counts its plain overlap.
func specificOverlap(c db.DiscoveryCandidate) float64 {
	if len(c.Seeds) == 0 {
		return float64(c.Overlap)
	}
	var sum float64
	for _, s := range c.Seeds {
		sum += seedWeight(s.Citations)
	}
	return sum
}

// alsoFound names the other lanes that found a paper, as row signals.
func alsoFound(c db.DiscoveryCandidate) []string {
	var out []string
	for _, l := range c.Lanes {
		if l == c.Lane {
			continue
		}
		switch l {
		case db.LaneCites:
			out = append(out, "Also cites this collection")
		case db.LaneFoundation:
			out = append(out, "Also cited by this collection's papers")
		case db.LaneCoupling:
			out = append(out, "Also shares references with this collection")
		case db.LaneRelated:
			out = append(out, "Also listed as related to this collection")
		case db.LaneAuthor:
			out = append(out, "Also by an author you follow")
		case db.LaneWatch:
			out = append(out, "Also matches your watch "+watchList(c.Watches))
		}
	}
	return out
}

// laneLine describes a candidate's tie to the collection for the prompt.
func laneLine(it Item) string {
	switch it.Lane {
	case db.LaneFoundation:
		return "cited by " + plural(it.Overlap, "paper") + " in this collection (the researcher does not have it)"
	case db.LaneCoupling:
		return "shares " + plural(it.Strength, "reference") + " with this collection's papers (does not cite them)"
	case db.LaneRelated:
		return "listed by OpenAlex as related to " + plural(it.Overlap, "paper") + " in this collection"
	case db.LaneAuthor:
		if len(it.FollowedAuthors) > 0 {
			return "new work by followed author(s): " + strings.Join(it.FollowedAuthors, ", ")
		}
		return "new work by an author the researcher follows"
	case db.LaneWatch:
		return "matches the researcher's topic watch " + watchList(it.Watches) + " (found by search; no citation tie)"
	default:
		return "cites " + plural(it.Overlap, "paper") + " in this collection"
	}
}

// seedLabel is how the prompt introduces a candidate's collection papers.
func seedLabel(lane string) string {
	switch lane {
	case db.LaneFoundation:
		return "cited by"
	case db.LaneCoupling:
		return "shares references with"
	case db.LaneRelated:
		return "related to"
	case db.LaneAuthor:
		return "same author as"
	case db.LaneWatch:
		return "watched for"
	default:
		return "builds on"
	}
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return strconv.Itoa(n) + " " + noun + "s"
}

// watchList quotes a paper's matched watch queries for a signal or the prompt.
func watchList(queries []string) string {
	if len(queries) == 0 {
		return "a topic you watch"
	}
	q := make([]string, 0, len(queries))
	for _, w := range queries[:min(len(queries), 2)] {
		q = append(q, "“"+w+"”")
	}
	out := strings.Join(q, ", ")
	if len(queries) > 2 {
		out += " and " + strconv.Itoa(len(queries)-2) + " more"
	}
	return out
}

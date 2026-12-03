package discovery

import (
	"strings"
	"unicode"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/dedup"
)

// ── The author lane ─────────────────────────────────────────────────────────
//
// A followed author's new paper belongs in a collection's feed when the
// collection is where the reader followed them from, or when one of the
// collection's papers is theirs. Library author strings are free text ("Ada
// Lovelace", "Lovelace, A.", "A. Lovelace"), so a paper is "theirs" when a
// listed author has the same surname and first initial: loose enough for the
// forms a byline takes, tight enough that two Lis are not one Li.

// nameKey reduces a person's name to (surname, first initial), both lower
// case, handling "Last, First" and "First Last". ok is false when there is
// nothing usable.
func nameKey(name string) (surname string, initial rune, ok bool) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", 0, false
	}
	var first string
	if i := strings.Index(name, ","); i >= 0 {
		surname, first = name[:i], name[i+1:]
	} else {
		parts := strings.Fields(name)
		surname = parts[len(parts)-1]
		if len(parts) > 1 {
			first = parts[0]
		}
	}
	surname = strings.ToLower(strings.TrimFunc(surname, func(r rune) bool { return !unicode.IsLetter(r) }))
	for _, r := range strings.ToLower(first) {
		if unicode.IsLetter(r) {
			initial = r
			break
		}
	}
	return surname, initial, surname != ""
}

// SameAuthor reports whether two free-text names plausibly name one person.
// A missing first name on either side matches on the surname alone.
func SameAuthor(a, b string) bool {
	sa, ia, okA := nameKey(a)
	sb, ib, okB := nameKey(b)
	if !okA || !okB || sa != sb {
		return false
	}
	return ia == 0 || ib == 0 || ia == ib
}

// AuthorLane turns the reader's followed authors' recent works into candidates
// for one collection's feed. papers are the collection's own papers.
func AuthorLane(collection string, works []db.FollowedAuthorWork, papers []db.CollectionPaper) []db.DiscoveryCandidate {
	at := map[string]int{}
	var out []db.DiscoveryCandidate
	for _, w := range works {
		var seeds []db.DiscoverySeed
		for _, p := range papers {
			for _, a := range dedup.SplitAuthors(p.Authors) {
				if SameAuthor(a, w.AuthorName) {
					seeds = append(seeds, db.DiscoverySeed{DocID: p.ID, Title: p.Title})
					break
				}
			}
		}
		followedHere := w.FollowCollection != nil && inSubtree(*w.FollowCollection, collection)
		if len(seeds) == 0 && !followedHere {
			continue
		}
		key := strings.ToLower(w.DOI)
		if i, ok := at[key]; ok {
			out[i].FollowedAuthors = appendUnique(out[i].FollowedAuthors, w.AuthorName)
			for _, s := range seeds {
				out[i].Seeds = appendSeed(out[i].Seeds, s)
			}
			out[i].Overlap = len(out[i].Seeds)
			continue
		}
		if seeds == nil {
			seeds = []db.DiscoverySeed{}
		}
		at[key] = len(out)
		out = append(out, db.DiscoveryCandidate{
			DOI: w.DOI, Title: w.Title, Authors: w.Authors, PubYear: w.PubYear,
			Venue: w.Venue, VenueType: w.VenueType, CitedBy: w.CitedBy,
			Seeds: seeds, Overlap: len(seeds), FirstSeenAt: w.FirstSeenAt,
			Lane: db.LaneAuthor, Lanes: []string{db.LaneAuthor}, Strength: 1,
			FollowedAuthors: []string{w.AuthorName},
		})
	}
	return out
}

// inSubtree reports whether path is collection or one of its descendants.
// The unfiled bucket ("") has no descendants.
func inSubtree(path, collection string) bool {
	if collection == "" {
		return path == ""
	}
	return path == collection || strings.HasPrefix(path, collection+"/")
}

func appendUnique(list []string, s string) []string {
	for _, x := range list {
		if x == s {
			return list
		}
	}
	return append(list, s)
}

func appendSeed(list []db.DiscoverySeed, s db.DiscoverySeed) []db.DiscoverySeed {
	for _, x := range list {
		if x.DocID == s.DocID {
			return list
		}
	}
	return append(list, s)
}

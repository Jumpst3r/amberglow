package user

import (
	"strings"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/dedup"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
)

// ── Papers the reader already holds ─────────────────────────────────────────
//
// Every candidate query drops a recommendation whose DOI is in the library.
// That is enough for a paper imported from the feed (it arrives under the DOI
// it was recommended by) but not for one the reader brought in themselves: a
// PDF dropped on the library may carry the preprint's DOI where discovery
// knows the publisher's, or no DOI at all until its metadata resolves. Its
// title is then the only thing that says it is the same paper, so the feed and
// the library's strip both also drop a recommendation whose title matches a
// paper the reader holds.

// heldTitleMinWords is how many words a normalised title needs before a match
// on it alone counts. "Introduction" or a file name stand for nothing.
const heldTitleMinWords = 4

// heldPapers is what the reader holds, keyed the way recommendations are
// compared against it.
type heldPapers struct {
	dois   map[string]bool
	titles map[string]bool
}

func heldTitleKey(title string) string {
	t := dedup.NormaliseTitle(title)
	if len(strings.Fields(t)) < heldTitleMinWords {
		return ""
	}
	return t
}

func newHeldPapers(papers []db.HeldPaper) *heldPapers {
	h := &heldPapers{dois: map[string]bool{}, titles: map[string]bool{}}
	for _, p := range papers {
		if d := strings.ToLower(strings.TrimSpace(p.DOI)); d != "" {
			h.dois[d] = true
		}
		if t := heldTitleKey(p.Title); t != "" {
			h.titles[t] = true
		}
	}
	return h
}

// loadHeldPapers reads what the reader holds. Nil when it cannot be read: the
// candidate queries' own DOI check still stands, so the cost of a failed read
// is only a paper that lingers.
func loadHeldPapers(userID string) *heldPapers {
	papers, err := db.ListHeldPapers(userID)
	if err != nil {
		logging.Errorf("[discovery] papers held by %s: %v", logsafe.User(userID), err)
		return nil
	}
	return newHeldPapers(papers)
}

// holds reports whether the reader already has this paper, by DOI or title.
func (h *heldPapers) holds(doi, title string) bool {
	if h == nil {
		return false
	}
	if d := strings.ToLower(strings.TrimSpace(doi)); d != "" && h.dois[d] {
		return true
	}
	if t := heldTitleKey(title); t != "" && h.titles[t] {
		return true
	}
	return false
}

// dropHeldCandidates removes the candidates the reader already holds.
func dropHeldCandidates(h *heldPapers, cands []db.DiscoveryCandidate) []db.DiscoveryCandidate {
	if h == nil {
		return cands
	}
	out := cands[:0]
	for _, c := range cands {
		if !h.holds(c.DOI, c.Title) {
			out = append(out, c)
		}
	}
	return out
}

// dropHeldPicks removes the picks the reader has since brought into the
// library, into a new slice: the input may be a cached strip.
func dropHeldPicks(h *heldPapers, picks []libraryPick) []libraryPick {
	out := make([]libraryPick, 0, len(picks))
	for _, p := range picks {
		if !h.holds(p.DOI, p.Title) {
			out = append(out, p)
		}
	}
	return out
}

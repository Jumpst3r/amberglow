package conversation

import (
	"context"
	"strings"
	"unicode"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
)

// maxListFocusDocs bounds how many papers a lexical match adds to a "which
// papers" question's focus.
const maxListFocusDocs = 15

// listFocusDocs returns the papers whose title, authors, venue or abstract
// name everything the question names, for a list_papers question.
//
// Passage search ranks passages, and a paper that is squarely on the
// question can lose every one of its passages to papers that discuss the
// topic at length in their background or related work, so that a paper whose
// abstract names the system asked about is missing from the list while other
// papers' related-work sections take the places. Searched as focus papers,
// such papers' best passages join the fusion; the reranker still decides.
//
// Only the question's named terms are matched (see salientTerms), all of
// them: generic words such as "attack" would match most of a library.
func listFocusDocs(ctx context.Context, userID, question string) []string {
	terms := salientTerms(question)
	if len(terms) == 0 {
		return nil
	}
	hits, err := db.SearchLibraryMetadata(userID, strings.Join(terms, " "), maxListFocusDocs)
	if err != nil {
		logging.Ctx(ctx).Warnf("[retrieval] lexical match for a list question failed (continuing without): %v", err)
		return nil
	}
	ids := make([]string, 0, len(hits))
	for _, h := range hits {
		ids = append(ids, h.ID)
	}
	return ids
}

// salientTerms picks the words of a question that name something: acronyms
// and other words with a capital past their first letter ("BERT", "RISC-V",
// "eBPF"), words mixing letters and digits ("ARMv9"), and capitalised words that do not
// open the question ("Postgres", "Lamport"). Ordinary words, capitalised only
// because they start the question, are left out.
func salientTerms(question string) []string {
	var out []string
	seen := map[string]bool{}
	for i, w := range strings.Fields(question) {
		w = strings.TrimFunc(w, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
		if len([]rune(w)) < 2 {
			continue
		}
		runes := []rune(w)
		named, letters, digits := false, false, false
		for j, r := range runes {
			letters = letters || unicode.IsLetter(r)
			digits = digits || unicode.IsDigit(r)
			if j > 0 && unicode.IsUpper(r) {
				named = true
			}
		}
		if !letters {
			// A bare number is a year or a count: the metadata filter reads
			// years, and in an abstract a number matches anything.
			continue
		}
		named = named || digits
		if !named && i > 0 && unicode.IsUpper(runes[0]) {
			named = true
		}
		if !named || seen[strings.ToLower(w)] {
			continue
		}
		seen[strings.ToLower(w)] = true
		out = append(out, w)
	}
	return out
}

// mergeIDs appends to a the ids of b it does not hold.
func mergeIDs(a, b []string) []string {
	if len(b) == 0 {
		return a
	}
	seen := make(map[string]bool, len(a))
	for _, id := range a {
		seen[id] = true
	}
	out := append([]string(nil), a...)
	for _, id := range b {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

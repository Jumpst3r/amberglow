package user

import (
	"unicode/utf8"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// clip cuts s to at most n runes, so a value a client sent cannot grow a
// column past what the library shows.
func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n])
}

// researchPaperFor says whether an entry the owner typed by hand is one the
// paper indexes are asked about, and whether the type settles it at all: a
// paper type is, a book, standard or web page is not, and a report may be
// either, so it leaves the flag as it was.
func researchPaperFor(itemType string) (paper, settled bool) {
	switch {
	case itemType == "" || itemType == "report":
		return false, false
	case db.IsPaperItemType(itemType):
		return true, true
	default:
		return false, true
	}
}

package conversation

import (
	"strconv"
	"strings"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/dedup"
	"github.com/Jumpst3r/amberglow/backend/oafetch"
)

// libraryIndex recognises a paper research found outside (an OpenAlex work)
// as one the library already holds. A DOI alone misses too often: a paper
// added from its PDF or from arXiv frequently has no DOI, or the preprint's
// where OpenAlex has the venue's. So a work also matches a library paper on
// its arXiv id, or on its title with the first author's surname and the year
// agreeing where both sides know them.
//
// A false match costs little (the paper is searched in the library, where it
// is), a missed one a lot: the answer calls a paper the reader has "not in
// your library" and offers to add it again.
type libraryIndex struct {
	dois   map[string]string // normalised DOI → document id
	arxiv  map[string]string // arXiv id → document id
	papers []indexedPaper
	exact  map[string][]int // normalised title → indexes into papers
}

type indexedPaper struct {
	id, title, authors string
	year               int
}

// minMatchTitleRunes is the shortest normalised title matched on its own: a
// shorter one ("Introduction", "Deep learning") names too many works.
const minMatchTitleRunes = 12

// titleMatchSimilarity is the token-set similarity two titles need to count
// as the same paper, the bar the import de-duplication uses.
const titleMatchSimilarity = 0.92

// maxYearGap is how far apart the years may be: a preprint and its venue
// version are often a year or two apart.
const maxYearGap = 2

func newLibraryIndex(keys []db.LibraryPaperKey) *libraryIndex {
	ix := &libraryIndex{dois: map[string]string{}, arxiv: map[string]string{}, exact: map[string][]int{}}
	for _, k := range keys {
		// Keys come in priority order (the user's own copy first): the first
		// paper to claim a key keeps it.
		if d := normaliseDOI(k.DOI); d != "" {
			if _, ok := ix.dois[d]; !ok {
				ix.dois[d] = k.ID
			}
		}
		for _, s := range []string{k.DOI, k.SourceURL, k.FileName} {
			if a := normaliseArxivID(oafetch.ArxivID(s)); a != "" {
				if _, ok := ix.arxiv[a]; !ok {
					ix.arxiv[a] = k.ID
				}
			}
		}
		if t := dedup.NormaliseTitle(k.Title); len([]rune(t)) >= minMatchTitleRunes {
			ix.exact[t] = append(ix.exact[t], len(ix.papers))
			ix.papers = append(ix.papers, indexedPaper{id: k.ID, title: t, authors: k.Authors, year: parseYear(k.PubYear)})
		}
	}
	return ix
}

// match returns the library document that is the described work, if any.
// authors is the work's author list ("; "- or ","-separated display names).
func (ix *libraryIndex) match(doi, title, authors, year string) (string, bool) {
	if ix == nil {
		return "", false
	}
	if d := normaliseDOI(doi); d != "" {
		if id, ok := ix.dois[d]; ok {
			return id, true
		}
		if a := normaliseArxivID(oafetch.ArxivID(d)); a != "" {
			if id, ok := ix.arxiv[a]; ok {
				return id, true
			}
		}
	}
	t := dedup.NormaliseTitle(title)
	if len([]rune(t)) < minMatchTitleRunes {
		return "", false
	}
	first := firstAuthorSurname(authors)
	y := parseYear(year)
	agrees := func(p indexedPaper) bool {
		if first != "" && strings.TrimSpace(p.authors) != "" && !surnameIn(first, p.authors) {
			return false
		}
		if y != 0 && p.year != 0 && abs(y-p.year) > maxYearGap {
			return false
		}
		return true
	}
	for _, i := range ix.exact[t] {
		if agrees(ix.papers[i]) {
			return ix.papers[i].id, true
		}
	}
	for _, p := range ix.papers {
		if p.title != t && dedup.TitleSimilarity(t, p.title) >= titleMatchSimilarity && agrees(p) {
			return p.id, true
		}
	}
	return "", false
}

// normaliseDOI lower-cases a DOI and strips a resolver prefix.
func normaliseDOI(s string) string {
	d := strings.ToLower(strings.Join(strings.Fields(s), ""))
	for _, p := range []string{"https://doi.org/", "http://doi.org/", "https://dx.doi.org/", "http://dx.doi.org/", "doi:"} {
		d = strings.TrimPrefix(d, p)
	}
	return d
}

func normaliseArxivID(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// firstAuthorSurname is the surname of the first name in an author list as
// OpenAlex gives it ("Sergey Ioffe; Christian Szegedy") or as the sources
// carry it ("Sergey Ioffe, Christian Szegedy").
func firstAuthorSurname(authors string) string {
	first := authors
	if i := strings.IndexAny(first, ";,"); i >= 0 {
		first = first[:i]
	}
	if i := strings.Index(first, " and "); i >= 0 {
		first = first[:i]
	}
	parts := strings.Fields(dedup.NormaliseTitle(first))
	if len(parts) == 0 {
		return ""
	}
	return parts[len(parts)-1]
}

// surnameIn reports whether a normalised surname is one of the words of an
// author list, in whatever format the library holds it ("Ioffe, Sergey and
// Szegedy, Christian", "S. Ioffe, C. Szegedy").
func surnameIn(surname, authors string) bool {
	for _, w := range strings.Fields(dedup.NormaliseTitle(authors)) {
		if w == surname {
			return true
		}
	}
	return false
}

func parseYear(s string) int {
	s = strings.TrimSpace(s)
	if len(s) > 4 {
		s = s[:4]
	}
	y, err := strconv.Atoi(s)
	if err != nil || y < 1000 {
		return 0
	}
	return y
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

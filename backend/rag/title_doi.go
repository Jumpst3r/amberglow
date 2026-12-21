package rag

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/Jumpst3r/amberglow/backend/crossref"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/openalex"
)

// ── Finding a paper's DOI from its title ──────────────────────
//
// A paper DBLP does not cover (anything outside computer science) and whose
// first page prints no DOI (a scan, a cover sheet, an author's preprint) would
// get no upstream metadata, since every other source is keyed by DOI. So
// Crossref's reference matcher, then OpenAlex's search, are asked for the
// paper by its title and authors, and a hit is accepted only when it is
// verifiably the same work.
//
// Both services always return something for a query, ranked by a relevance
// score that is only meaningful within one result list, so the score is never
// trusted on its own. A hit has to agree with what the paper itself says: the
// title nearly verbatim, at least one shared author surname, and the year
// within one (a journal's issue date and a preprint's posting date routinely
// differ by a year).

// TitleMatch is a DOI found for a paper by searching for its title, with the
// evidence it was accepted on.
type TitleMatch struct {
	DOI    string `json:"doi"`
	Source string `json:"source"` // "crossref" or "openalex"
	Title  string `json:"title"`  // the matched record's title
	Year   string `json:"year,omitempty"`
	Type   string `json:"type,omitempty"`
	// TitleSimilarity is 1 − normalised edit distance between the two titles.
	TitleSimilarity float64 `json:"title_similarity"`
	// AuthorsMatched of AuthorsCompared of the paper's surnames appear on the
	// record. AuthorsCompared is 0 when either side lists nobody.
	AuthorsMatched  int `json:"authors_matched"`
	AuthorsCompared int `json:"authors_compared"`
	// SubtitleOnly is true when one title is the other minus a subtitle.
	SubtitleOnly bool `json:"subtitle_only,omitempty"`
}

// Describe renders the match as one line for logs and the backfill change log.
func (m TitleMatch) Describe() string {
	src := "Crossref"
	if m.Source == "openalex" {
		src = "OpenAlex"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s title match → %s: %q", src, m.DOI, m.Title)
	if m.Year != "" {
		fmt.Fprintf(&b, " (%s)", m.Year)
	}
	fmt.Fprintf(&b, "; title similarity %.2f", m.TitleSimilarity)
	if m.SubtitleOnly {
		b.WriteString(" (subtitle differs)")
	}
	if m.AuthorsCompared > 0 {
		fmt.Fprintf(&b, "; %d/%d authors matched", m.AuthorsMatched, m.AuthorsCompared)
	} else {
		b.WriteString("; no authors to compare")
	}
	return b.String()
}

// HasAuthoritativeRecord reports whether a paper's metadata already comes from
// a record that a title search must not second-guess: a DBLP match, or a typed
// BibTeX entry (anything but the @misc placeholder). Such papers are complete
// without a DOI, and a title search for one tends to find its preprint.
func HasAuthoritativeRecord(d *db.Document) bool {
	if strings.TrimSpace(d.DblpRec) != "" {
		return true
	}
	raw := strings.TrimSpace(d.RawBibtex)
	return raw != "" && !IsPlaceholderBibtex(raw)
}

// TitleQuery is what a paper says about itself, as the title search sees it.
type TitleQuery struct {
	Title    string
	Surnames []string // lower-cased, accent-free
	Year     string
	// ArxivID is the paper's arXiv identifier when it is known to be an arXiv
	// preprint (a page-1 stamp, an arxiv.org address, an arXiv file name).
	// Its first four digits date the work far more reliably than a year read
	// off the pages, which is often the date of the latest version.
	ArxivID string
}

// TitleQueryFor builds the query from a document row: the exact family names
// when the paper has structured creators, otherwise the surnames read out of
// its author string.
func TitleQueryFor(d *db.Document) TitleQuery {
	q := TitleQuery{Title: strings.TrimSpace(d.Description), Year: strings.TrimSpace(d.PubYear), ArxivID: ArxivIDOfDocument(d)}
	for _, c := range d.Creators {
		if c.Role != "" && c.Role != db.RoleAuthor {
			continue
		}
		if f := normSurname(c.Family); f != "" {
			q.Surnames = append(q.Surnames, f)
		}
	}
	if len(q.Surnames) == 0 {
		q.Surnames = extractSurnames(d.Authors)
	}
	return q
}

// minTitleSimilarity is how close two titles must be to count as the same.
// It allows the odd OCR slip, a ligature or a dash read differently in a
// hundred-character title, but not a different word in a short one.
const minTitleSimilarity = 0.9

// minUnattributedTitleLen is how long a title must be, normalised, before it is
// matched on the title alone. A paper with no readable author list can still be
// identified by "The Duality of Technology: Rethinking the Concept of
// Technology in Organizations"; it cannot by "Introduction".
const minUnattributedTitleLen = 40

// minSubtitleStemLen is the shortest main title a subtitle-only difference is
// accepted for.
const minSubtitleStemLen = 25

// rejectedTypes are record types that share a work's title without being it.
var rejectedTypes = map[string]bool{
	// Crossref
	"peer-review": true, "component": true, "dataset": true, "grant": true,
	"journal": true, "journal-issue": true, "journal-volume": true,
	"book-series": true, "book-set": true, "proceedings": true,
	"proceedings-series": true, "report-series": true, "standard": true,
	"database": true,
	// OpenAlex
	"paratext": true, "erratum": true, "retraction": true, "editorial": true,
	"letter": true, "supplementary-materials": true,
}

// candidate is a search hit from either source, flattened for verification.
type candidate struct {
	DOI      string
	Title    string
	Year     string
	Type     string
	Surnames []string
}

// verify checks a hit against the query and returns the match, or ok=false.
func verify(q TitleQuery, c candidate) (TitleMatch, bool) {
	m := TitleMatch{DOI: normalizeRefDOI(c.DOI), Title: strings.TrimSpace(c.Title), Year: c.Year, Type: c.Type}
	if m.DOI == "" || m.Title == "" || rejectedTypes[strings.ToLower(c.Type)] {
		return m, false
	}

	a, b := NormalizeTitle(q.Title), NormalizeTitle(c.Title)
	m.TitleSimilarity = titleSimilarity(a, b)
	if m.TitleSimilarity < minTitleSimilarity {
		m.SubtitleOnly = isSubtitleVariant(q.Title, c.Title)
		if !m.SubtitleOnly {
			return m, false
		}
	}

	// The arXiv DOI of the very preprint the paper is: its identifier already
	// says which work it is, so the title is all there is left to check.
	sameArxiv := q.ArxivID != "" && sameArxivID(arxivIDFromDOI(m.DOI), q.ArxivID)

	m.AuthorsMatched, m.AuthorsCompared = surnameOverlap(q.Surnames, c.Surnames)
	switch {
	case m.AuthorsCompared > 0 && m.AuthorsMatched < authorsNeeded(m.AuthorsCompared, distinctSurnames(c.Surnames)):
		// One shared surname out of several is what an unrelated record with
		// the same title and a common name looks like.
		return m, false
	case m.AuthorsCompared == 0:
		// A preprint's authors are known to arXiv: a record that names nobody
		// (or a paper whose names could not be read) is not evidence enough
		// to replace its identity with another.
		if q.ArxivID != "" && !sameArxiv {
			return m, false
		}
		// Nothing to cross-check: only an unmistakable title will do, and never
		// one that differs by its subtitle.
		if m.SubtitleOnly || m.TitleSimilarity < 0.97 || len(a) < minUnattributedTitleLen {
			return m, false
		}
	}

	switch {
	case sameArxiv:
		// The preprint's own record: its date is its first version's, which
		// a year read off the latest version's pages need not match.
	case q.ArxivID != "":
		// A preprint's published version follows it within a few years. A
		// record of the same title a decade later is a reprint, a copy or
		// another work. The posting date is the yardstick, not the paper's
		// year, which is often its latest version's.
		if !followsPreprint(q.ArxivID, c.Year) {
			return m, false
		}
	case !yearsAgree(q.Year, c.Year):
		return m, false
	}
	return m, true
}

// authorsNeeded is how many of the paper's surnames a record must share to
// count as the same work, given how many were compared and how many distinct
// names the record lists: a majority of the shorter list, and at least two
// when both lists name two or more people. A miss here only leaves the paper
// without a DOI; a false match puts a stranger's DOI in every citation of it.
func authorsNeeded(compared, theirs int) int {
	n := min(compared, theirs)
	if n <= 1 {
		return 1
	}
	return max(2, (n+1)/2)
}

func distinctSurnames(names []string) int {
	seen := map[string]bool{}
	for _, s := range names {
		if s = normSurname(s); s != "" {
			seen[s] = true
		}
	}
	return len(seen)
}

// maxPreprintToPublicationYears is how long after its arXiv posting a
// preprint's formally published version is still taken for it.
const maxPreprintToPublicationYears = 3

// followsPreprint reports whether a record dated year can be the published
// version of the arXiv preprint id: from the year before its posting (an
// accepted paper posted late) to a few years after. An undated record, or an
// id with no date in it, has nothing to contradict.
func followsPreprint(id, year string) bool {
	ay := arxivYear(id)
	cy, err := strconv.Atoi(strings.TrimSpace(year))
	if ay == 0 || err != nil || cy == 0 {
		return true
	}
	return cy >= ay-1 && cy <= ay+maxPreprintToPublicationYears
}

// better reports whether match x should be preferred over y when both verify.
// A published version beats a preprint, then the closer title, then the
// stronger author agreement; ties keep the source's own ranking.
func better(x, y TitleMatch) bool {
	if px, py := isPreprintType(x.Type), isPreprintType(y.Type); px != py {
		return !px
	}
	if math.Abs(x.TitleSimilarity-y.TitleSimilarity) > 0.02 {
		return x.TitleSimilarity > y.TitleSimilarity
	}
	return x.AuthorsMatched > y.AuthorsMatched
}

func isPreprintType(t string) bool {
	switch strings.ToLower(t) {
	case "posted-content", "preprint":
		return true
	}
	return false
}

// best returns the preferred verified match among the candidates, if any.
func best(q TitleQuery, cands []candidate, source string) (TitleMatch, bool) {
	var top TitleMatch
	found := false
	for _, c := range cands {
		m, ok := verify(q, c)
		if !ok {
			continue
		}
		m.Source = source
		if !found || better(m, top) {
			top, found = m, true
		}
	}
	return top, found
}

// titleSearchCrossref and titleSearchOpenAlex are the upstream calls,
// swappable in tests.
var (
	titleSearchCrossref = func(ctx context.Context, citation string) ([]crossref.Work, error) {
		return crossref.DefaultClient.SearchBibliographic(ctx, citation, 5)
	}
	titleSearchOpenAlex = func(ctx context.Context, query string) ([]openalex.SearchHit, error) {
		return openalex.DefaultClient.SearchWorks(ctx, query, 5)
	}
)

// FindDOIByTitle looks a paper up by its title on Crossref, then OpenAlex, and
// returns the first verified match.
//
// Crossref goes first because it is the registry: its DOIs are canonical and
// its record is what the citation pipeline caches anyway. OpenAlex is the
// fallback for works whose DOI another agency registered (DataCite: arXiv,
// Zenodo, many repositories), which Crossref does not hold.
//
// err is non-nil only when every enabled source failed to answer, so a caller
// can tell "nobody knows this paper" (record the lookup) from "ask again later".
func FindDOIByTitle(ctx context.Context, q TitleQuery, useCrossref, useOpenAlex bool) (TitleMatch, bool, error) {
	if NormalizeTitle(q.Title) == "" {
		return TitleMatch{}, false, nil
	}
	var errs []string
	answered := false

	if useCrossref {
		citation := q.Title
		for i, s := range q.Surnames {
			if i == 3 {
				break
			}
			citation += " " + s
		}
		if q.Year != "" {
			citation += " " + q.Year
		}
		works, err := titleSearchCrossref(ctx, citation)
		if err != nil {
			errs = append(errs, err.Error())
		} else {
			answered = true
			cands := make([]candidate, 0, len(works))
			for _, w := range works {
				c := candidate{DOI: w.DOI, Title: w.Title, Type: w.Type}
				if w.Year > 0 {
					c.Year = strconv.Itoa(w.Year)
				}
				for _, n := range w.Creators {
					if f := normSurname(n.Family); f != "" {
						c.Surnames = append(c.Surnames, f)
					}
				}
				cands = append(cands, c)
			}
			if m, ok := best(q, cands, "crossref"); ok {
				return m, true, nil
			}
		}
	}

	if useOpenAlex {
		hits, err := titleSearchOpenAlex(ctx, q.Title)
		if err != nil {
			errs = append(errs, err.Error())
		} else {
			answered = true
			cands := make([]candidate, 0, len(hits))
			for _, h := range hits {
				c := candidate{DOI: h.DOI, Title: h.Title, Year: h.PubYear, Type: h.Type}
				// OpenAlex gives display names only; the last word is the
				// surname for the overwhelming majority, and a miss only makes
				// the check stricter.
				c.Surnames = extractSurnames(h.Authors)
				cands = append(cands, c)
			}
			if m, ok := best(q, cands, "openalex"); ok {
				return m, true, nil
			}
		}
	}

	if !answered && len(errs) > 0 {
		return TitleMatch{}, false, fmt.Errorf("title search: %s", strings.Join(errs, "; "))
	}
	return TitleMatch{}, false, nil
}

// AdoptDOI stores a DOI found for a paper that had none and fills what the
// citation sources know about it, exactly as for a DOI read off the first page:
// the title is replaced by the indexed one, every other field only where empty.
// The Crossref record is the caller's next step, since both callers gate it on
// the owner's Crossref preference.
func AdoptDOI(ctx context.Context, tag, docID, doi string, useOC, useOA bool) error {
	if err := db.SetDocumentDOI(docID, doi); err != nil {
		return err
	}
	if useOC || useOA {
		factsCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		facts := LookupPaperFacts(factsCtx, doi, useOC, useOA)
		cancel()
		applyPaperFacts(tag, docID, facts)
	}
	return nil
}

// ── Matching helpers ──────────────────────────────────────────

func normSurname(s string) string {
	return strings.TrimRight(stripAccents(strings.ToLower(strings.TrimSpace(s))), ".,;:")
}

// surnameOverlap counts how many of the paper's surnames appear on the record.
// compared is 0 when either side has none.
func surnameOverlap(ours, theirs []string) (matched, compared int) {
	if len(ours) == 0 || len(theirs) == 0 {
		return 0, 0
	}
	set := make(map[string]bool, len(theirs))
	for _, s := range theirs {
		// A compound surname ("van der Aalst", "García Márquez") is matched by
		// any of its words, since the author string may carry only the last.
		for _, w := range strings.Fields(normSurname(s)) {
			set[w] = true
		}
	}
	seen := map[string]bool{}
	for _, s := range ours {
		s = normSurname(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		compared++
		for _, w := range strings.Fields(s) {
			if set[w] {
				matched++
				break
			}
		}
	}
	return matched, compared
}

func yearsAgree(a, b string) bool {
	ya, ea := strconv.Atoi(strings.TrimSpace(a))
	yb, eb := strconv.Atoi(strings.TrimSpace(b))
	if ea != nil || eb != nil || ya == 0 || yb == 0 {
		return true // nothing to contradict
	}
	d := ya - yb
	return d >= -1 && d <= 1
}

// isSubtitleVariant reports whether one title is the other with its subtitle
// dropped: "Attention Is All You Need" against "Attention Is All You Need: A
// Study". Extractors often stop at the colon or line break; records sometimes
// omit the subtitle the PDF prints.
func isSubtitleVariant(x, y string) bool {
	main := func(t string) string {
		if i := strings.IndexAny(t, ":?!—–"); i > 0 {
			return t[:i]
		}
		return t
	}
	nx, ny := NormalizeTitle(x), NormalizeTitle(y)
	if nx == ny {
		return false
	}
	mx, my := NormalizeTitle(main(x)), NormalizeTitle(main(y))
	switch {
	case mx == ny && len(ny) >= minSubtitleStemLen:
		return true
	case my == nx && len(nx) >= minSubtitleStemLen:
		return true
	}
	return false
}

// titleSimilarity is 1 − Levenshtein distance / length of the longer string,
// over runes of already-normalised titles.
func titleSimilarity(a, b string) float64 {
	if a == b {
		if a == "" {
			return 0
		}
		return 1
	}
	ra, rb := []rune(a), []rune(b)
	if len(ra) == 0 || len(rb) == 0 {
		return 0
	}
	longer := len(ra)
	if len(rb) > longer {
		longer = len(rb)
	}
	// Two titles whose lengths already differ by more than the allowance cannot
	// clear the bar; skip the quadratic work.
	if diff := len(ra) - len(rb); float64(abs(diff)) > (1-minTitleSimilarity)*float64(longer)+1 {
		return 1 - float64(abs(diff))/float64(longer)
	}
	prev := make([]int, len(rb)+1)
	curr := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		curr[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			curr[j] = min(prev[j]+1, curr[j-1]+1, prev[j-1]+cost)
		}
		prev, curr = curr, prev
	}
	return 1 - float64(prev[len(rb)])/float64(longer)
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// logTitleMatch is the one log line every caller writes for a lookup.
func logTitleMatch(ctx context.Context, tag, docID string, q TitleQuery, m TitleMatch, ok bool, err error) {
	switch {
	case err != nil:
		logging.Ctx(ctx).Warnf("[%s] doc %s: title search failed for %q: %v", tag, docID, q.Title, err)
	case ok:
		logging.Ctx(ctx).Infof("[%s] doc %s: %s", tag, docID, m.Describe())
	default:
		logging.Ctx(ctx).Infof("[%s] doc %s: no verified title match for %q", tag, docID, q.Title)
	}
}

// LookupDOIByTitle is FindDOIByTitle with the standard log line.
func LookupDOIByTitle(ctx context.Context, tag, docID string, q TitleQuery, useCrossref, useOpenAlex bool) (TitleMatch, bool, error) {
	m, ok, err := FindDOIByTitle(ctx, q, useCrossref, useOpenAlex)
	logTitleMatch(ctx, tag, docID, q, m, ok, err)
	return m, ok, err
}

// findAndAdoptDOIByTitle is the ingest step: search for the paper's DOI by
// title and, on a verified match, store it and the citation sources' metadata.
// Returns the adopted DOI, or "". A lookup that got an answer, match or not, is
// recorded, so the backfill does not repeat it for nothing.
//
// page1Text is the first page's text, read for an arXiv stamp the row does not
// record anywhere else.
func findAndAdoptDOIByTitle(ctx context.Context, jobID, docID, page1Text string, useCrossref, useOC, useOA bool) string {
	doc, err := db.GetDocument(docID)
	if err != nil || doc == nil {
		logging.Ctx(ctx).Errorf("[enrich %s] reload doc %s for title search: %v", jobID, docID, err)
		return ""
	}
	if HasAuthoritativeRecord(doc) {
		return ""
	}
	q := TitleQueryFor(doc)
	if q.ArxivID == "" {
		q.ArxivID = ArxivIDFromStamp(page1Text)
	}
	sctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	m, ok, err := LookupDOIByTitle(sctx, "enrich "+jobID, docID, q, useCrossref, useOA)
	cancel()
	if err != nil {
		return ""
	}
	if err := db.MarkDOILookup(docID); err != nil {
		logging.Ctx(ctx).Errorf("[enrich %s] record title search for doc %s: %v", jobID, docID, err)
	}
	if !ok {
		return ""
	}
	if err := AdoptDOI(ctx, jobID, docID, m.DOI, useOC, useOA); err != nil {
		logging.Ctx(ctx).Errorf("[enrich %s] set DOI %s for doc %s: %v", jobID, m.DOI, docID, err)
		return ""
	}
	return m.DOI
}

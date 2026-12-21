// Package bibgen turns a stored document row into bibliographic output.
//
// The document row is the single source of truth. Everything the product emits
// as a citation — BibTeX, RIS, and the CSL-JSON the browser renders styled
// references (APA, IEEE, …) from — is built from the columns the user can see
// and edit in the UI, so an edit in the detail pane is reflected everywhere
// immediately.
//
// A cached upstream record (documents.raw_bibtex, from DBLP or Crossref) is
// still used, but only in two narrow roles:
//
//   - it supplies the cite key, so \cite commands in a user's existing LaTeX
//     documents keep resolving;
//   - it back-fills fields the row leaves empty, so an import that captured a
//     publisher or an ISBN does not lose it just because the column is blank.
//
// Nothing is ever dropped for want of metadata: a document with only a
// filename still renders as a @misc entry.
package bibgen

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// Author is one creator of a work.
//
// A personal name fills First and Last (Last is always populated; First is
// empty for a mononym). An institutional name — "World Health Organization" —
// fills Literal instead and leaves both empty, so no formatter splits it into
// a surname and initials or reorders it as "Organization, World Health".
type Author struct {
	First string
	// Last is the surname including any lowercase particle ("van Beethoven"),
	// which is how the creators table stores it and how BibTeX reads it.
	Last    string
	Literal string
	// Suffix is a generational suffix ("Jr.", "III"). It is kept apart from the
	// surname so "King Jr." is not alphabetised, initialised or keyed as one.
	Suffix string
	// Role is the creator role (db.RoleAuthor, …); empty reads as author.
	Role string
}

// IsLiteral reports whether the name is an institutional one, to be rendered
// whole.
func (a Author) IsLiteral() bool { return strings.TrimSpace(a.Literal) != "" }

// Full renders the name as it reads in running text: the literal as stored, or
// "First Last Suffix".
func (a Author) Full() string {
	if a.IsLiteral() {
		return strings.TrimSpace(a.Literal)
	}
	return strings.TrimSpace(strings.TrimSpace(a.First+" "+a.Last) + " " + a.Suffix)
}

// Sortable is the name a reference list orders by: the surname, or the whole
// institutional name.
func (a Author) Sortable() string {
	if a.IsLiteral() {
		return strings.TrimSpace(a.Literal)
	}
	return a.Last
}

// Inverted renders "Last, First, Suffix" — the form RIS and the leading name of
// MLA and Chicago want. A literal name is never inverted.
func (a Author) Inverted() string {
	if a.IsLiteral() {
		return strings.TrimSpace(a.Literal)
	}
	out := a.Last
	if strings.TrimSpace(a.First) != "" {
		out += ", " + a.First
	}
	if a.Suffix != "" {
		out += ", " + a.Suffix
	}
	return out
}

// bibtexName renders a personal name in BibTeX's own order, which puts the
// suffix second: "King, Jr., Martin Luther". Written as RIS's "Last, First,
// Suffix", BibTeX would read "Martin Luther" as the suffix.
func (a Author) bibtexName() string {
	if a.Suffix == "" || strings.TrimSpace(a.First) == "" {
		return a.Inverted()
	}
	return a.Last + ", " + a.Suffix + ", " + a.First
}

// creatorsToAuthors converts stored creator rows into bibgen authors, keeping
// the roles so editors are emitted as editors.
//
// The creators table has no suffix column, so a suffix travels at the end of
// the family name ("King, Jr."), which also reads right wherever the row is
// displayed whole. It is split back out here.
func creatorsToAuthors(creators []db.Creator) []Author {
	out := make([]Author, 0, len(creators))
	for _, c := range creators {
		last, suffix := splitSuffix(c.Family)
		a := Author{First: c.Given, Last: last, Suffix: suffix, Literal: c.Literal, Role: c.Role}
		if a.Role == "" {
			a.Role = db.RoleAuthor
		}
		if a.Full() == "" {
			continue
		}
		out = append(out, a)
	}
	return out
}

// storedFamily is the family column value for a parsed name: the surname, with
// any suffix carried after a comma (see creatorsToAuthors).
func (a Author) storedFamily() string {
	if a.Suffix == "" {
		return a.Last
	}
	return a.Last + ", " + a.Suffix
}

// withRole selects the creators playing one role.
func withRole(authors []Author, role string) []Author {
	var out []Author
	for _, a := range authors {
		r := a.Role
		if r == "" {
			r = db.RoleAuthor
		}
		if r == role {
			out = append(out, a)
		}
	}
	return out
}

// Reference is the canonical, format-independent view of one library entry.
type Reference struct {
	Key     string // BibTeX cite key
	Type    string // article | inproceedings | book | phdthesis | misc
	Title   string
	Authors []Author
	// Editors are the creators of an edited volume. They are kept apart from
	// Authors because every format has a separate field for them, and emitting
	// them as authors misattributes the work.
	Editors []Author
	// Translators and Contributors are the remaining creator roles. Only the
	// formats with a field for them (CSL-JSON, biblatex) emit them.
	Translators  []Author
	Contributors []Author
	Year         string
	Month        int    // 1–12, or 0 when unknown
	Day          int    // 1–31, or 0 when unknown (always 0 when Month is)
	Venue        string // journal name or proceedings title
	Volume       string
	Number       string // issue, or the report number of a techreport
	Pages        string
	Publisher    string
	DOI          string
	URL          string
	Abstract     string
	Note         string

	// The fields below have no document column and come only from the cached
	// upstream entry, so a book or report keeps what its import captured.
	ISBN    string
	ISSN    string
	Edition string
	Place   string // publisher's city (BibTeX "address")
	Series  string
	// EprintID is a preprint server's identifier, e.g. "2106.09685" for arXiv.
	EprintID string
	// PrimaryClass is an arXiv preprint's primary subject class, e.g. "cs.CR".
	PrimaryClass string
	// VenueShort is the venue's abbreviation ("Nature Commun."), from the
	// cached CSL record; styles such as IEEE print it in place of the full name.
	VenueShort string
	// Repository names the server a preprint was posted to, when the cached
	// CSL record says the work is one (see preprintServer).
	Repository string

	// WebKind is the item type of a web page ("webpage", "blogPost",
	// "forumPost"; see db.WebItemTypes), whose Type is then TypeOnline, and
	// whose Venue is the site, blog or forum it is on.
	WebKind string
	// Accessed is the day a web page was read, or an online document
	// cited at its address.
	Accessed Date

	// ItemType is the library's item type for the work ("report",
	// "standard", "book"; see db.ItemTypes), "" when the row has none. For a
	// work that is not a paper it decides the type each format writes.
	ItemType string
	// Genre is the kind of report or thesis ("Technical report", "PhD
	// thesis"), printed beside the number.
	Genre string
	// Event and EventPlace are where a talk was given.
	Event      string
	EventPlace string
	// Version is a software, dataset, standard or report's version.
	Version string
	// Medium is the format of a recording or artwork.
	Medium string
}

// TypeOnline is the entry type of a web page. Each format writes it its own
// way: BibTeX as @misc with the address in howpublished, RIS as ELEC (or
// BLOG), CSL as webpage (or post-weblog, post).
const TypeOnline = "online"

// IsOnline reports whether the reference is a web page.
func (r Reference) IsOnline() bool { return r.Type == TypeOnline }

// FromDocument builds a Reference from a document row, back-filling from the
// cached raw BibTeX where the row is silent.
func FromDocument(d db.Document) Reference {
	cached := parseEntry(d.RawBibtex)
	csl := parseCSL(d.RawCSL)

	// pick takes the row's value, then the cached BibTeX's, then (via or) the
	// cached CSL record's: the DBLP entry is the more specific source for the
	// computer-science papers it covers, and Crossref fills in the rest.
	pick := func(rowValue string, cachedFields ...string) string {
		if v := strings.TrimSpace(rowValue); v != "" {
			return v
		}
		for _, f := range cachedFields {
			if v := strings.TrimSpace(cached.fields[f]); v != "" {
				return v
			}
		}
		return ""
	}
	or := func(v string, fallback flexString) string {
		if v != "" {
			return v
		}
		return strings.TrimSpace(string(fallback))
	}
	cslYear, cslMonth := csl.date()

	r := Reference{
		Title:        or(pick(d.Description, "title"), csl.Title),
		Year:         or(pick(d.PubYear, "year"), flexString(cslYear)),
		Volume:       or(pick(d.Volume, "volume"), csl.Volume),
		Number:       or(pick(d.Number, "number", "issue"), csl.Issue),
		Pages:        normalizePages(or(pick(d.Pages, "pages"), csl.Page)),
		Publisher:    or(pick(d.Publisher, "publisher", "school", "institution"), csl.Publisher),
		DOI:          normalizeDOI(or(pick(d.DOI, "doi"), csl.DOI)),
		Abstract:     pick(d.Abstract, "abstract"),
		ISBN:         or(pick(d.WorkFields["ISBN"], "isbn"), csl.ISBN),
		ISSN:         or(pick("", "issn"), csl.ISSN),
		Edition:      or(pick(d.WorkFields["edition"], "edition"), csl.Edition),
		Place:        or(pick(d.WorkFields["publisher-place"], "address", "location"), csl.PublisherPlace),
		Series:       or(pick(d.WorkFields["collection-title"], "series"), csl.CollectionTitle),
		EprintID:     pick("", "eprint"),
		PrimaryClass: or(pick("", "primaryclass"), csl.PrimaryClass),

		VenueShort: strings.TrimSpace(string(csl.ContainerTitleShort)),
	}
	// A month only counts when it belongs to the year being cited: a row whose
	// year was corrected by hand must not inherit an upstream month.
	switch {
	case cached.fields["month"] != "" && (strings.TrimSpace(d.PubYear) == "" || strings.TrimSpace(d.PubYear) == strings.TrimSpace(cached.fields["year"])):
		r.Month = parseMonth(cached.fields["month"])
	case cslMonth > 0 && r.Year == cslYear:
		r.Month = cslMonth
	}
	if csl.isPreprint() {
		r.Repository = strings.TrimSpace(string(csl.Publisher))
	}
	// The full publication date, while it is the date of the year cited:
	// a year corrected by hand leaves a stale date behind, as it does a month.
	if pd := ParseDate(d.PubDate); pd.Year > 0 && strings.TrimSpace(r.Year) == fmt.Sprint(pd.Year) {
		if pd.Month > 0 {
			r.Month, r.Day = pd.Month, pd.Day
		}
	}

	// A document that never matched an upstream record still needs a title,
	// so its filename stands in for one.
	if r.Title == "" {
		r.Title = strings.TrimSpace(strings.TrimSuffix(d.FileName, ".pdf"))
	}

	venue := or(pick(d.Venue, "journal", "booktitle"), csl.ContainerTitle)
	r.Type = entryType(d.VenueType, or(cached.entryType, flexString(entryTypeFromCSL(string(csl.Type)))), venue)
	r.Venue = or(pick(d.Venue, venueField(r.Type), "journal", "booktitle"), csl.ContainerTitle)
	// The DOI's own record names the venue as its publisher does
	// ("Proceedings of the AAAI Conference on Artificial Intelligence"),
	// where DBLP's booktitle can list co-located events, a place and dates
	// ("…, AAAI 2022, …, IAAI 2022, … Virtual Event, February 22 - March 1,
	// 2022") and its journal names are abbreviated. It wins over every
	// venue but the owner's.
	if v := strings.TrimSpace(string(csl.ContainerTitle)); v != "" && !csl.isPreprint() &&
		d.FieldSources["venue"] != db.FieldSourceUser && normalizeDOI(string(csl.DOI)) == r.DOI {
		r.Venue = v
	}
	// Structured creators are exact. Without them, the upstream record's name
	// list is next best, and the author string is a heuristic re-parse that
	// only stands in for documents neither has reached.
	if creators := creatorsToAuthors(d.Creators); len(creators) > 0 {
		r.Authors = withRole(creators, db.RoleAuthor)
		r.Editors = withRole(creators, db.RoleEditor)
		r.Translators = withRole(creators, db.RoleTranslator)
		r.Contributors = withRole(creators, db.RoleContributor)
	} else if cached.fields["author"] == "" && cached.fields["editor"] == "" && len(csl.Author)+len(csl.Editor) > 0 {
		r.Authors = csl.names(csl.Author, db.RoleAuthor)
		r.Editors = csl.names(csl.Editor, db.RoleEditor)
		r.Translators = csl.names(csl.Translator, db.RoleTranslator)
	} else {
		r.Authors = ParseAuthors(pick(d.Authors, "author"))
		r.Editors = ParseAuthors(cached.fields["editor"])
		// A cached entry that names editors and no authors is an edited volume;
		// older rows also hold that editor list in the authors column. Both
		// belong in the editor role: the column wins, because it is the one a
		// correction lands in.
		if len(r.Editors) > 0 && strings.TrimSpace(cached.fields["author"]) == "" {
			if len(r.Authors) > 0 {
				r.Editors = r.Authors
			}
			r.Authors = nil
		}
	}

	switch {
	case d.IsWebPage() && webURL(d.SourceURL) != "":
		// A web page is cited at its own address, whatever DOI it has.
		r.URL = webURL(d.SourceURL)
	case r.DOI != "":
		r.URL = "https://doi.org/" + r.DOI
	default:
		// Documents imported from a local file:// tab stored that path as their
		// source; it is not a citable location.
		r.URL = webURL(pick(d.SourceURL, "url"))
	}

	if d.IsWebPage() {
		// A web page is one whatever an upstream lookup made of its title, and
		// its venue is the site it is on, not a journal or proceedings.
		r.Type = TypeOnline
		r.WebKind = d.ItemType
		r.Venue = strings.TrimSpace(d.Venue)
		r.Accessed = ParseDate(d.AccessDate)
		if r.Accessed.Day == 0 {
			r.Accessed = Date{}
		}
	}

	if info, ok := db.LookupItemType(d.ItemType); ok {
		r.applyItemType(d, info, cached.entryType)
	}

	// The stored key wins: it is what the user's LaTeX already cites. Before
	// one is assigned, an imported entry's key is kept so existing \cite
	// commands keep resolving, and only a paper with neither gets a new one.
	// A key that is not safe to write into a .bib file (one set before keys
	// were checked, or through a path that does not check them) is passed
	// over: a brace or comma in it would end the entry's header and let the
	// rest of the key write fields or entries of its own.
	switch {
	case ValidCitationKey(strings.TrimSpace(d.CitationKey)):
		r.Key = strings.TrimSpace(d.CitationKey)
	case ValidCitationKey(cached.key):
		r.Key = cached.key
	default:
		r.Key = BuildKey(r.credit(), r.Year, r.Title)
	}
	return r
}

// applyItemType writes what a typed row says about its kind of work over
// what the BibTeX entry type alone would make of it. A paper keeps the entry
// type its record gave it unless that said nothing ("misc"); every other
// type is written as itself (a report as @techreport and CSL "report",
// software as CSL "software"). Web pages were settled above.
func (r *Reference) applyItemType(d db.Document, info db.ItemTypeInfo, cachedType string) {
	if info.Kind == db.KindWeb {
		return
	}
	r.ItemType = info.ID
	f := itemFormats[info.ID]
	switch {
	case info.Kind != db.KindPaper:
		r.Type = f.bibtex
	case r.Type == "misc" && f.bibtex != "misc":
		r.Type = f.bibtex
	}
	// A master's thesis imported as one stays one.
	if info.ID == "thesis" && strings.EqualFold(strings.TrimSpace(cachedType), "mastersthesis") {
		r.Type = "mastersthesis"
	}
	if info.ID == "bookSection" || info.ID == "encyclopediaArticle" || info.ID == "dictionaryEntry" {
		// A chapter's venue is the book it is in.
		r.Venue = strings.TrimSpace(d.Venue)
	}
	wf := d.WorkFields
	r.Genre = strings.TrimSpace(wf["genre"])
	r.Event = strings.TrimSpace(wf["event-title"])
	r.EventPlace = strings.TrimSpace(wf["event-place"])
	r.Medium = strings.TrimSpace(wf["medium"])
	if info.Kind == db.KindDocument || info.Kind == db.KindMedia {
		r.Version = strings.TrimSpace(d.Version)
	}
	// An online report or dataset is cited with the day it was read, as a
	// web page is; a paper or a book is not.
	if info.Kind != db.KindPaper && info.Kind != db.KindBook && r.URL != "" {
		if a := ParseDate(d.AccessDate); a.Day > 0 {
			r.Accessed = a
		}
	}
}

// webURL is u when it is an http(s) address, else "".
func webURL(u string) string {
	u = strings.TrimSpace(u)
	if low := strings.ToLower(u); strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://") {
		return u
	}
	return ""
}

// credit is the name list a reference is known by: its authors, or its editors
// when it has none — an edited volume is cited and alphabetised under the people
// who edited it.
func (r Reference) credit() []Author {
	if len(r.Authors) > 0 {
		return r.Authors
	}
	return r.Editors
}

// venueField names the BibTeX field a venue belongs in for a given entry type.
func venueField(entryType string) string {
	switch entryType {
	case "inproceedings", "incollection", "inbook":
		return "booktitle"
	default:
		return "journal"
	}
}

func entryType(rowVenueType, cachedType, venue string) string {
	switch strings.ToLower(strings.TrimSpace(rowVenueType)) {
	case "journal":
		return "article"
	case "conference":
		return "inproceedings"
	case "book":
		return "book"
	case "thesis", "phdthesis":
		return "phdthesis"
	}
	// The row said nothing; trust the imported entry type when there was one.
	switch t := strings.ToLower(strings.TrimSpace(cachedType)); t {
	case "article", "inproceedings", "incollection", "inbook", "book", "phdthesis", "mastersthesis", "techreport":
		return t
	}
	if strings.TrimSpace(venue) != "" {
		return "article"
	}
	return "misc"
}

// ── Author parsing ────────────────────────────────────────────

var (
	authorSplit = regexp.MustCompile(`(?i)\s+(?:and|&)\s+|\s*;\s*`)
	// oxfordList is the ", and" / ", &" that closes a comma-separated list of
	// names: "A. Smith, B. Jones, and C. White" or APA's "Smith, J., & Doe, K.".
	oxfordList = regexp.MustCompile(`(?i),\s*(?:and|&)\s+`)
	// etAlSuffix is the "et al." (or "and others", BibTeX's own spelling)
	// that closes an abbreviated author list: "Rosinol et al.".
	etAlSuffix = regexp.MustCompile(`(?i)[\s,;]*(?:\bet\.?\s*al\b\.?|\band\s+others\b\.?)\s*$`)
)

// StripEtAl removes a trailing "et al." or "and others" from an author string
// and reports whether there was one. The names before it are real; the
// abbreviation says the list is incomplete, so enrichment may replace it with
// the full one, and none of it is a name in its own right.
func StripEtAl(raw string) (string, bool) {
	loc := etAlSuffix.FindStringIndex(raw)
	if loc == nil {
		return raw, false
	}
	return strings.TrimSpace(raw[:loc[0]]), true
}

// ParseAuthors splits an author string into personal names. It accepts the
// shapes the ingestion paths and hand edits produce: BibTeX "A and B",
// OpenAlex and Zotero "A; B", comma lists of full names ("Alice Smith, Bob
// Jones"), reference-list style inverted lists ("Smith, J., Doe, K."), and a
// bare single name. Within a name, "Last, First", "Last, Jr., First" and
// "First von Last Jr." are all understood.
//
// Affiliations are dropped: an author block copied off a paper's first page
// reads "Louis Jannett, Ruhr University Bochum; Andreas Mayer, …", and without
// that the affiliation would be taken for a given name. A string that names
// nothing but institutions is parsed as it stands, since an institution can
// be an author.
func ParseAuthors(raw string) []Author {
	raw, _ = StripEtAl(strings.TrimSpace(raw))
	if raw == "" {
		return nil
	}
	if out := parseAuthorList(raw, true); len(out) > 0 {
		return out
	}
	return parseAuthorList(raw, false)
}

func parseAuthorList(raw string, withoutAffiliations bool) []Author {
	clean := func(s string) string {
		if withoutAffiliations {
			return dropAffiliations(s)
		}
		return s
	}

	var names []string
	if oxfordList.MatchString(raw) {
		names = splitCommaList(clean(oxfordList.ReplaceAllString(raw, ", ")))
	} else {
		var parts []string
		for _, p := range authorSplit.Split(raw, -1) {
			if p = clean(p); strings.TrimSpace(p) != "" {
				parts = append(parts, p)
			}
		}
		// A comma inside a part means "Last, First" in a BibTeX list, where
		// every part is inverted. When it is the only part with a comma, it is
		// more likely a comma list whose last name was joined by "and".
		withComma := 0
		for _, p := range parts {
			if strings.Contains(p, ",") {
				withComma++
			}
		}
		for _, p := range parts {
			if withComma == 1 && strings.Contains(p, ",") {
				names = append(names, splitCommaList(p)...)
			} else {
				names = append(names, p)
			}
		}
	}

	var out []Author
	for _, n := range names {
		if a, ok := parseName(n); ok {
			out = append(out, a)
		}
	}
	return out
}

// splitCommaList splits a comma-separated string into names. A comma is
// ambiguous — it separates names in "Alice Smith, Bob Jones" and surname from
// given name in "Knuth, Donald E." — so the segments' shapes decide.
func splitCommaList(s string) []string {
	var segs []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			segs = append(segs, p)
		}
	}
	switch {
	case len(segs) <= 1:
		return []string{s}
	case len(segs) == 2:
		// "Alice Smith, Bob Jones" is two people; "Knuth, Donald E." and
		// "Smith, J. R." are one.
		if twoFullNames(segs[0], segs[1]) {
			return segs
		}
		return []string{s}
	case len(segs) == 3 && isSuffix(segs[1]) && !twoFullNames(segs[0], segs[2]),
		len(segs) == 3 && isSuffix(segs[2]) && !twoFullNames(segs[0], segs[1]):
		// One inverted name with a suffix: "King, Jr., Martin Luther" or
		// "King, Martin Luther, Jr." — unlike "Martin Luther King, Jr., Ann
		// Lee", whose first segment is a whole name.
		return []string{s}
	case len(segs)%2 == 0 && alternatesWithInitials(segs):
		// "Smith, J., Doe, K." — surname, initials, surname, initials.
		out := make([]string, 0, len(segs)/2)
		for i := 0; i < len(segs); i += 2 {
			out = append(out, segs[i]+", "+segs[i+1])
		}
		return out
	}
	// A list of full names. A bare suffix belongs to the name before it.
	var out []string
	for _, seg := range segs {
		if isSuffix(seg) && len(out) > 0 {
			out[len(out)-1] += " " + seg
			continue
		}
		out = append(out, seg)
	}
	return out
}

// twoFullNames reports whether "a, b" reads as two names rather than one
// inverted name: both halves have a given name and a surname, the second is
// not a run of initials, and the first does not open with a surname particle
// ("de la Cruz, Juan Carlos").
func twoFullNames(a, b string) bool {
	wa, wb := strings.Fields(a), strings.Fields(b)
	return len(wa) >= 2 && len(wb) >= 2 && !isInitials(b) && !isSuffix(b) && !isParticle(wa[0])
}

func alternatesWithInitials(segs []string) bool {
	for i, seg := range segs {
		if isInitials(seg) != (i%2 == 1) {
			return false
		}
	}
	return true
}

// isInitials reports whether s is only initials: "J.", "J. R.", "J.-P.", "JR".
func isInitials(s string) bool {
	tokens := strings.FieldsFunc(s, func(r rune) bool { return r == ' ' || r == '.' || r == '-' })
	if len(tokens) == 0 {
		return false
	}
	for _, t := range tokens {
		rs := []rune(t)
		if len(rs) > 2 {
			return false
		}
		for _, r := range rs {
			if !unicode.IsUpper(r) {
				return false
			}
		}
	}
	return true
}

// suffixes are the generational suffixes recognised in a name. Matching is
// exact: "V" is far more often an initial than a fifth, and "JR" an initial
// pair than "Jr.".
var suffixes = map[string]bool{"Jr.": true, "Jr": true, "Sr.": true, "Sr": true, "II": true, "III": true, "IV": true}

func isSuffix(s string) bool { return suffixes[strings.TrimSpace(s)] }

// splitSuffix separates a trailing suffix from a surname: "King, Jr." and
// "King Jr." both give ("King", "Jr.").
func splitSuffix(family string) (last, suffix string) {
	family = strings.TrimSpace(family)
	if i := strings.LastIndex(family, ","); i > 0 && isSuffix(family[i+1:]) {
		return strings.TrimSpace(family[:i]), strings.TrimSpace(family[i+1:])
	}
	if words := strings.Fields(family); len(words) > 1 && isSuffix(words[len(words)-1]) {
		return strings.Join(words[:len(words)-1], " "), words[len(words)-1]
	}
	return family, ""
}

// particles are the lowercase surname prefixes BibTeX calls the "von part".
// Only these start a surname early: a lowercase word in general can be part of
// a given name.
var particles = map[string]bool{
	"van": true, "von": true, "der": true, "den": true, "de": true, "del": true,
	"della": true, "dei": true, "degli": true, "di": true, "da": true, "dal": true,
	"dos": true, "das": true, "do": true, "du": true, "des": true, "la": true,
	"le": true, "ter": true, "ten": true, "zu": true, "zum": true, "zur": true,
	"af": true, "av": true, "bin": true, "ibn": true, "al": true, "el": true,
}

func isParticle(w string) bool { return particles[w] }

func parseName(s string) (Author, bool) {
	s = strings.Join(strings.Fields(strings.ReplaceAll(s, "{", "")), " ")
	s = strings.TrimSpace(strings.ReplaceAll(s, "}", ""))
	if s == "" {
		return Author{}, false
	}
	if strings.Contains(s, ",") {
		var parts []string
		for _, p := range strings.Split(s, ",") {
			if p = strings.TrimSpace(p); p != "" {
				parts = append(parts, p)
			}
		}
		if len(parts) == 0 {
			return Author{}, false
		}
		var a Author
		switch n := len(parts); {
		case n >= 3 && isSuffix(parts[1]):
			// BibTeX's "von Last, Jr, First".
			a = Author{Last: parts[0], Suffix: parts[1], First: strings.Join(parts[2:], ", ")}
		case n >= 3 && isSuffix(parts[n-1]):
			// RIS's "Last, First, Suffix".
			a = Author{Last: parts[0], First: strings.Join(parts[1:n-1], ", "), Suffix: parts[n-1]}
		default:
			a = Author{Last: parts[0], First: strings.Join(parts[1:], ", ")}
		}
		if a.Suffix == "" {
			a.Last, a.Suffix = splitSuffix(a.Last)
		}
		return a, true
	}

	words := strings.Fields(s)
	var suffix string
	if len(words) > 1 && isSuffix(words[len(words)-1]) {
		suffix, words = words[len(words)-1], words[:len(words)-1]
	}
	if len(words) == 1 {
		return Author{Last: words[0], Suffix: suffix}, true
	}
	// The surname starts at the first particle ("Ludwig van Beethoven"), or is
	// the last word.
	split := len(words) - 1
	for i := 1; i < len(words)-1; i++ {
		if isParticle(words[i]) {
			split = i
			break
		}
	}
	return Author{
		First:  strings.Join(words[:split], " "),
		Last:   strings.Join(words[split:], " "),
		Suffix: suffix,
	}, true
}

// ── Cite key ──────────────────────────────────────────────────

// BuildKey produces a stable "<surname><year><firsttitleword>" cite key for
// documents that arrived without one.
func BuildKey(authors []Author, year, title string) string {
	surname := "anon"
	if len(authors) > 0 {
		if s := asciiWord(authors[0].Sortable()); s != "" {
			surname = s
		}
	}
	word := ""
	for _, w := range strings.Fields(title) {
		if s := asciiWord(w); len(s) > 2 && !stopWords[s] {
			word = s
			break
		}
	}
	key := surname + asciiWord(year) + word
	if key == "" {
		return "untitled"
	}
	return key
}

var stopWords = map[string]bool{
	"the": true, "and": true, "for": true, "with": true, "from": true,
	"into": true, "via": true, "using": true, "how": true, "why": true,
}

// asciiWord lowercases a word and strips everything that is not a letter or
// digit, so cite keys stay safe to paste into a .tex file.
func asciiWord(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// ── Normalisation ─────────────────────────────────────────────

var pageRangeDash = regexp.MustCompile(`(\d)\s*[-–—]\s*(\d)`)

// normalizePages converts a single-dash page range to BibTeX's double dash.
func normalizePages(pages string) string {
	p := strings.TrimSpace(pages)
	if p == "" || strings.Contains(p, "--") {
		return p
	}
	return pageRangeDash.ReplaceAllString(p, "$1--$2")
}

var monthNames = map[string]int{
	"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6,
	"jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12,
}

// parseMonth reads a BibTeX month — the "jan" macro, a full or abbreviated
// name, or a number — as 1–12, or 0 when it is none of those.
func parseMonth(s string) int {
	s = strings.ToLower(strings.Trim(strings.TrimSpace(s), "."))
	if len(s) >= 3 {
		if m, ok := monthNames[s[:3]]; ok {
			return m
		}
	}
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0
		}
		n = n*10 + int(r-'0')
	}
	if n < 1 || n > 12 {
		return 0
	}
	return n
}

// normalizeDOI strips the resolver prefixes people paste in alongside a DOI so
// the stored value is always the bare "10.x/y" form the formatters expect.
func normalizeDOI(doi string) string {
	d := strings.TrimSpace(doi)
	for _, prefix := range []string{"https://doi.org/", "http://doi.org/", "https://dx.doi.org/", "http://dx.doi.org/", "doi:"} {
		if len(d) >= len(prefix) && strings.EqualFold(d[:len(prefix)], prefix) {
			d = d[len(prefix):]
			break
		}
	}
	d = strings.TrimSpace(d)
	// DOIs are case-insensitive, but an arXiv DOI is registered, and written,
	// as 10.48550/arXiv.<id>; OpenAlex hands it back lowercased.
	if len(d) > len(arxivDOIPrefix) && strings.EqualFold(d[:len(arxivDOIPrefix)], arxivDOIPrefix) {
		d = "10.48550/arXiv." + d[len(arxivDOIPrefix):]
	}
	return d
}

const arxivDOIPrefix = "10.48550/arxiv."

// ── Minimal BibTeX reader ─────────────────────────────────────

type parsedEntry struct {
	entryType string
	key       string
	fields    map[string]string
}

var headerRe = regexp.MustCompile(`@(\w+)\s*\{\s*([^,\s]*)\s*,`)

// parseEntry reads the entry type, cite key and fields out of a raw BibTeX
// entry. It is deliberately forgiving: a malformed entry yields whatever could
// be read rather than an error, because the row already carries the data that
// matters and this is only ever a back-fill.
func parseEntry(raw string) parsedEntry {
	e := parsedEntry{fields: map[string]string{}}
	// Only a string opening with an entry header is a bibtex entry. Rows
	// written before the fetcher validated its responses can hold an HTML
	// error page, and headerRe is happy to mine a cite key out of one.
	if !strings.HasPrefix(strings.TrimSpace(raw), "@") {
		return e
	}
	m := headerRe.FindStringSubmatchIndex(raw)
	if m == nil {
		return e
	}
	e.entryType = strings.ToLower(raw[m[2]:m[3]])
	e.key = strings.TrimSpace(raw[m[4]:m[5]])

	body := raw[m[1]:]
	for i := 0; i < len(body); {
		// name
		for i < len(body) && (body[i] == ',' || unicode.IsSpace(rune(body[i]))) {
			i++
		}
		start := i
		for i < len(body) && (body[i] == '_' || unicode.IsLetter(rune(body[i]))) {
			i++
		}
		name := strings.ToLower(body[start:i])
		if name == "" {
			break
		}
		for i < len(body) && unicode.IsSpace(rune(body[i])) {
			i++
		}
		if i >= len(body) || body[i] != '=' {
			break
		}
		i++
		for i < len(body) && unicode.IsSpace(rune(body[i])) {
			i++
		}
		if i >= len(body) {
			break
		}

		var value string
		switch body[i] {
		case '{':
			depth, vs := 0, i+1
			for ; i < len(body); i++ {
				if body[i] == '{' {
					depth++
				} else if body[i] == '}' {
					depth--
					if depth == 0 {
						break
					}
				}
			}
			value = body[vs:min(i, len(body))]
			i++
		case '"':
			i++
			vs := i
			for i < len(body) && body[i] != '"' {
				i++
			}
			value = body[vs:min(i, len(body))]
			i++
		default:
			vs := i
			for i < len(body) && body[i] != ',' && body[i] != '}' {
				i++
			}
			value = body[vs:i]
		}
		e.fields[name] = cleanValue(name, value)
	}
	return e
}

// verbatimFields hold identifiers rather than text: a "~" in a URL is a tilde,
// not a TeX tie, and nothing in them is an accent.
var verbatimFields = map[string]bool{"url": true, "doi": true, "eprint": true, "file": true}

// cleanValue collapses whitespace and turns BibTeX markup into the plain text
// the UI shows: accent macros become the accented letters, and brace
// protection and escapes are dropped.
func cleanValue(field, v string) string {
	v = strings.Join(strings.Fields(v), " ")
	if verbatimFields[field] {
		v = strings.NewReplacer("{", "", "}", "", "\\", "").Replace(v)
	} else {
		v = decodeLaTeX(v)
	}
	return strings.TrimSpace(v)
}

// FromDocuments maps a document slice to references, preserving input order.
func FromDocuments(docs []db.Document) []Reference {
	refs := make([]Reference, 0, len(docs))
	for _, d := range docs {
		refs = append(refs, FromDocument(d))
	}
	return DisambiguateKeys(refs)
}

// DisambiguateKeys appends a, b, c… to cite keys that collide, so a generated
// .bib file never contains two entries BibTeX cannot tell apart. A suffixed key
// is checked against every key in the set, so a second "smith2020" never turns
// into a "smith2020a" that another entry already carries.
func DisambiguateKeys(refs []Reference) []Reference {
	taken := make(map[string]bool, len(refs))
	for _, r := range refs {
		taken[r.Key] = true
	}
	seen := make(map[string]bool, len(refs))
	for i := range refs {
		k := refs[i].Key
		if !seen[k] {
			seen[k] = true
			continue
		}
		for n := 0; ; n++ {
			candidate := k + keySuffix(n)
			if !taken[candidate] {
				refs[i].Key = candidate
				taken[candidate] = true
				seen[candidate] = true
				break
			}
		}
	}
	return refs
}

// KeyWithSuffix is the nth candidate for a cite key: the key itself, then
// with a, b, … appended. It is how a key is made unique within a library.
func KeyWithSuffix(key string, n int) string {
	if n <= 0 {
		return key
	}
	return key + keySuffix(n-1)
}

// validKey is what a hand-entered cite key may contain: characters BibTeX,
// biblatex and pandoc all accept in a key, with no spaces, commas or braces.
var validKey = regexp.MustCompile(`^[A-Za-z0-9_:.+/-]{1,100}$`)

// ValidCitationKey reports whether a user-supplied cite key is safe to write
// into a .bib file.
func ValidCitationKey(key string) bool { return validKey.MatchString(key) }

// keySuffix is a, b, … z, then aa, ab, … — letters only, so the key stays a
// valid BibTeX key and reads like the year suffixes styles use.
func keySuffix(n int) string {
	if n < 26 {
		return string(rune('a' + n))
	}
	return keySuffix(n/26-1) + keySuffix(n%26)
}

// CreatorsFromAuthorString turns a stored author string into creator rows via
// ParseAuthors. It is lossy and meant only for a document no more
// authoritative source has spoken for: the rows can then be corrected by hand,
// and a later DBLP or Crossref match overwrites them.
func CreatorsFromAuthorString(raw, source string) []db.Creator {
	parsed := ParseAuthors(raw)
	out := make([]db.Creator, 0, len(parsed))
	for i, a := range parsed {
		c := db.Creator{
			Position: i,
			Role:     db.RoleAuthor,
			Given:    a.First,
			Family:   a.storedFamily(),
			Source:   source,
		}
		// A one-word name could be a mononym or an institution, and the string
		// does not say which. It is carried as a family name, which every
		// formatter renders whole either way.
		if c.Given == "" && c.Family == "" {
			continue
		}
		out = append(out, c)
	}
	return out
}

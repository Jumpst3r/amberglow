package bibgen

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// Format names one of the bibliography formats the export endpoints serve.
//
// These are the data formats only. Styled reference lists (APA, IEEE, …) are
// rendered in the browser by a CSL processor from the CSL-JSON served here.
type Format string

const (
	FormatBibTeX Format = "bibtex"
	FormatRIS    Format = "ris"
	FormatCSL    Format = "csl"
)

// SupportedFormats lists the values ParseFormat accepts, for error messages.
const SupportedFormats = "bibtex, ris, csl"

// ParseFormat resolves a ?format= query value, defaulting to BibTeX.
func ParseFormat(s string) (Format, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "bibtex", "bib":
		return FormatBibTeX, true
	case "ris":
		return FormatRIS, true
	case "csl", "csl-json", "csljson", "json":
		return FormatCSL, true
	}
	return "", false
}

// ContentType is the MIME type a response carrying this format should declare.
func (f Format) ContentType() string {
	switch f {
	case FormatBibTeX:
		return "application/x-bibtex; charset=utf-8"
	case FormatRIS:
		return "application/x-research-info-systems; charset=utf-8"
	default:
		return "application/json; charset=utf-8"
	}
}

// Extension is the file extension for a download of this format.
func (f Format) Extension() string {
	switch f {
	case FormatBibTeX:
		return "bib"
	case FormatRIS:
		return "ris"
	default:
		return "json"
	}
}

// Render writes a whole bibliography in the requested format.
func Render(refs []Reference, f Format) (string, error) {
	switch f {
	case FormatBibTeX:
		return joinEntries(refs, Reference.BibTeX, "\n"), nil
	case FormatRIS:
		return joinEntries(refs, Reference.RIS, ""), nil
	case FormatCSL:
		items := make([]CSLItem, 0, len(refs))
		for _, r := range refs {
			items = append(items, r.CSL())
		}
		b, err := json.MarshalIndent(items, "", "  ")
		if err != nil {
			return "", err
		}
		return string(b) + "\n", nil
	}
	return "", fmt.Errorf("unsupported format %q", f)
}

func joinEntries(refs []Reference, render func(Reference) string, sep string) string {
	var b strings.Builder
	for _, r := range refs {
		out := render(r)
		if out == "" {
			continue
		}
		b.WriteString(out)
		if !strings.HasSuffix(out, "\n") {
			b.WriteString("\n")
		}
		b.WriteString(sep)
	}
	return b.String()
}

// ── BibTeX ────────────────────────────────────────────────────

// BibTeX renders the reference as a BibTeX entry. Every reference renders;
// one with thin metadata falls back to @misc rather than being dropped.
func (r Reference) BibTeX() string {
	if r.IsOnline() {
		return r.onlineBibTeX()
	}
	var b strings.Builder
	fmt.Fprintf(&b, "@%s{%s,\n", r.Type, r.Key)

	field := func(name, value string) {
		if v := strings.TrimSpace(value); v != "" {
			fmt.Fprintf(&b, "  %-9s = {%s},\n", name, escapeBibTeX(v))
		}
	}

	// The name lists are pre-escaped so an institutional name can keep the
	// extra braces that stop BibTeX reading it as "Organization, World Health";
	// field() would escape those braces away.
	raw := func(name, value string) {
		if v := strings.TrimSpace(value); v != "" {
			fmt.Fprintf(&b, "  %-9s = {%s},\n", name, v)
		}
	}
	raw("author", bibtexAuthors(r.Authors))
	raw("editor", bibtexAuthors(r.Editors))
	// biblatex reads translator; classic BibTeX ignores the field.
	raw("translator", bibtexAuthors(r.Translators))
	// Double braces protect the title's capitalisation from BibTeX styles that
	// would otherwise lowercase acronyms like TCP or GPU.
	if t := strings.TrimSpace(r.Title); t != "" {
		fmt.Fprintf(&b, "  %-9s = {{%s}},\n", "title", escapeBibTeX(t))
	}
	// A journal or proceedings title is only a field of the entry types that
	// have one. A typed talk, dataset or report keeps its venue elsewhere
	// (howpublished, publisher), not as a journal no style prints for it.
	if r.ItemType == "" || db.IsPaperItemType(r.ItemType) || venueEntryTypes[r.Type] {
		field(venueField(r.Type), r.bibtexVenue())
	}
	field("year", r.Year)
	if r.Month > 0 {
		// The three-letter macros are predefined by every BibTeX style and
		// localised by biblatex, which a braced number or name is not.
		// Unbraced: a braced {jul} is the literal text "jul", not the macro.
		fmt.Fprintf(&b, "  %-9s = %s,\n", "month", monthMacros[r.Month-1])
	}
	field("volume", r.Volume)
	field("number", r.Number)
	field("pages", r.Pages)
	field("edition", r.Edition)
	field("series", r.Series)
	// A report is issued by an institution and a thesis awarded by a
	// school: the fields their entry types require, which a style prints
	// where it would a publisher.
	switch r.Type {
	case "techreport":
		field("institution", r.Publisher)
		field("type", r.bibtexGenre())
	case "phdthesis", "mastersthesis":
		field("school", r.Publisher)
		field("type", r.Genre)
	default:
		// A preprint's repository is named by archiveprefix; as the
		// publisher of an @article it would print as though it were one.
		if server := r.preprintServer(); server == "" || !strings.EqualFold(strings.TrimSpace(r.Publisher), server) {
			field("publisher", r.Publisher)
		}
	}
	// A talk's event is what a @misc entry prints of where it was given.
	if r.Type == "misc" && r.ItemType == "presentation" {
		field("howpublished", joinNonEmpty(", ", firstNonEmptyStr(r.Event, r.Venue), r.EventPlace))
	} else if r.Type == "misc" && r.Event != "" {
		field("howpublished", joinNonEmpty(", ", r.Event, r.EventPlace))
	}
	field("address", r.Place)
	field("isbn", r.ISBN)
	field("issn", r.ISSN)
	field("doi", r.DOI)
	if id := r.eprint(); id != "" {
		field("eprint", id)
		if server := r.preprintServer(); server != "" {
			field("archiveprefix", server)
			if server == "arXiv" {
				field("primaryclass", r.PrimaryClass)
			}
		}
	}
	field("url", r.URL)
	// biblatex prints both; classic styles skip fields they do not know.
	field("version", r.Version)
	if a := r.Accessed.ISO(); a != "" && r.URL != "" {
		field("urldate", a)
	}
	field("note", r.Note)

	return strings.TrimRight(b.String(), ",\n") + "\n}\n"
}

// bibtexGenre is the type field of a @techreport: what kind of report it
// is, or "Standard" for a standard, which classic BibTeX has no entry for.
func (r Reference) bibtexGenre() string {
	if r.Genre != "" {
		return r.Genre
	}
	if r.ItemType == "standard" {
		return "Standard"
	}
	return ""
}

// joinNonEmpty joins the non-empty parts with sep.
func joinNonEmpty(sep string, parts ...string) string {
	var out []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, sep)
}

// onlineBibTeX renders a web page the way classic BibTeX styles (plain, IEEEtran,
// natbib's) and biblatex all print it: @misc, with the address as a \url in
// howpublished and the day it was read in the note. A url field as well would
// be printed twice by the styles that know it. \url needs the url or
// hyperref package, which any document citing web pages loads.
func (r Reference) onlineBibTeX() string {
	var b strings.Builder
	fmt.Fprintf(&b, "@misc{%s,\n", r.Key)
	field := func(name, value string) {
		if v := strings.TrimSpace(value); v != "" {
			fmt.Fprintf(&b, "  %-12s = {%s},\n", name, escapeBibTeX(v))
		}
	}
	raw := func(name, value string) {
		if v := strings.TrimSpace(value); v != "" {
			fmt.Fprintf(&b, "  %-12s = {%s},\n", name, v)
		}
	}
	raw("author", bibtexAuthors(r.Authors))
	raw("editor", bibtexAuthors(r.Editors))
	if t := strings.TrimSpace(r.Title); t != "" {
		fmt.Fprintf(&b, "  %-12s = {{%s}},\n", "title", escapeBibTeX(t))
	}
	if r.URL != "" {
		raw("howpublished", `\url{`+bibtexURL(r.URL)+`}`)
	}
	field("year", r.Year)
	if r.Month > 0 {
		fmt.Fprintf(&b, "  %-12s = %s,\n", "month", monthMacros[r.Month-1])
	}
	field("organization", r.Publisher)
	var note []string
	// The site, unless the page is credited to it already ("GNSS-SDR" by
	// "GNSS-SDR") or it only repeats the title.
	if site := strings.TrimSpace(r.Venue); site != "" && !strings.EqualFold(site, strings.TrimSpace(r.Title)) && !creditedTo(r.Authors, site) {
		note = append(note, site)
	}
	if r.Note != "" {
		note = append(note, r.Note)
	}
	if a := r.Accessed.ISO(); a != "" && r.URL != "" {
		note = append(note, "Accessed: "+a)
	}
	field("note", strings.Join(note, ". "))
	// biblatex prints urldate only alongside url; it is carried for tools that
	// read it (Zotero, JabRef) and ignored by everything else.
	if a := r.Accessed.ISO(); a != "" && r.URL != "" {
		field("urldate", a)
	}
	return strings.TrimRight(b.String(), ",\n") + "\n}\n"
}

// creditedTo reports whether name is one of the authors, as an institution or
// a person.
func creditedTo(authors []Author, name string) bool {
	for _, a := range authors {
		if strings.EqualFold(strings.TrimSpace(a.Full()), name) {
			return true
		}
	}
	return false
}

// bibtexURL readies an address for \url{} inside a .bib field. \url prints its
// argument verbatim, so the usual escaping would print the backslashes; only
// what would end the field or start a comment in the surrounding TeX is
// escaped, and braces, which \url cannot balance, are percent-encoded.
var bibtexURLEscaper = strings.NewReplacer(
	`{`, `%7B`,
	`}`, `%7D`,
	`\`, `%5C`,
)

func bibtexURL(u string) string {
	u = bibtexURLEscaper.Replace(strings.TrimSpace(u))
	// After the braces became %7B, every % is escaped for TeX.
	return strings.NewReplacer(`%`, `\%`, `#`, `\#`).Replace(u)
}

var monthMacros = [12]string{"jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"}

// bibtexAuthors renders a name list as BibTeX's " and "-separated field value,
// already escaped.
//
// An institutional name is wrapped in a second pair of braces. Without them
// BibTeX treats the value as a personal name and reorders "World Health
// Organization" into "Organization, World Health" — the braces tell it the
// whole string is one indivisible name.
func bibtexAuthors(authors []Author) string {
	parts := make([]string, 0, len(authors))
	for _, a := range authors {
		// A mononym with a suffix ("Plato II") has no given name to anchor
		// BibTeX's name parts, so it is kept whole too.
		if a.IsLiteral() || (a.Suffix != "" && strings.TrimSpace(a.First) == "") {
			parts = append(parts, "{"+escapeBibTeX(a.Full())+"}")
			continue
		}
		parts = append(parts, escapeBibTeX(a.bibtexName()))
	}
	return strings.Join(parts, " and ")
}

// escapeBibTeX escapes the characters that would otherwise start a macro, or
// close the field early, when the entry is read back by a TeX toolchain.
// NewReplacer substitutes in a single pass, so the backslashes it introduces
// are not themselves re-escaped.
var bibtexEscaper = strings.NewReplacer(
	`\`, `\textbackslash{}`,
	`{`, `\{`,
	`}`, `\}`,
	`&`, `\&`,
	`%`, `\%`,
	`$`, `\$`,
	`#`, `\#`,
	`_`, `\_`,
	`~`, `\textasciitilde{}`,
	`^`, `\textasciicircum{}`,
)

func escapeBibTeX(s string) string { return bibtexEscaper.Replace(s) }

// ── RIS ───────────────────────────────────────────────────────

// RIS renders the reference in the line-oriented RIS format that EndNote,
// Mendeley and Zotero all read.
func (r Reference) RIS() string {
	var b strings.Builder
	tag := func(t, v string) {
		if v = strings.TrimSpace(risLine(v)); v != "" {
			fmt.Fprintf(&b, "%s  - %s\n", t, v)
		}
	}

	if r.IsOnline() {
		r.risOnline(tag)
		b.WriteString("ER  - \n\n")
		return b.String()
	}
	ty := risType(r.Type)
	if f, ok := r.typedItem(); ok {
		ty = f.ris
	}
	tag("TY", ty)
	for _, a := range r.Authors {
		tag("AU", a.Inverted())
	}
	// ED is RIS's editor tag (A3 is the series editor); emitting an editor as
	// AU would credit them with having written the volume.
	for _, a := range r.Editors {
		tag("ED", a.Inverted())
	}
	tag("TI", r.Title)
	switch {
	case ty == "SLIDE":
		// Zotero reads a presentation's meeting from T2.
		tag("T2", joinNonEmpty(", ", firstNonEmptyStr(r.Event, r.Venue), r.EventPlace))
	case r.Type == "inproceedings" || r.Type == "incollection" || r.Type == "inbook":
		tag("BT", r.Venue)
	default:
		tag("JO", r.Venue)
	}
	// The kind of report or thesis.
	tag("M3", r.Genre)
	tag("PY", r.Year)
	if y := parseYear(r.Year); y > 0 && r.Month > 0 {
		tag("DA", risDate(Date{Year: y, Month: r.Month, Day: r.Day}))
	}
	tag("VL", r.Volume)
	tag("IS", r.Number)
	if sp, ep, ok := splitPages(r.Pages); ok {
		tag("SP", sp)
		tag("EP", ep)
	} else {
		tag("SP", r.Pages)
	}
	tag("PB", r.Publisher)
	tag("CY", r.Place)
	// ET is a book's edition and, as Zotero writes it, software's version.
	tag("ET", firstNonEmptyStr(r.Edition, r.Version))
	tag("T3", r.Series)
	// SN carries either identifier; a book's is its ISBN.
	if r.ISBN != "" {
		tag("SN", r.ISBN)
	} else {
		tag("SN", r.ISSN)
	}
	tag("DO", r.DOI)
	tag("UR", r.URL)
	if r.Accessed.Year > 0 && r.URL != "" {
		tag("Y2", risDate(r.Accessed))
	}
	tag("AB", r.Abstract)
	b.WriteString("ER  - \n\n")
	return b.String()
}

// firstNonEmptyStr is the first of vs that is not blank.
func firstNonEmptyStr(vs ...string) string {
	for _, v := range vs {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

// risOnline writes a web page as Zotero writes one: the site as T2, the
// day it was read as Y2, its full date as DA.
func (r Reference) risOnline(tag func(t, v string)) {
	if r.WebKind == "blogPost" {
		tag("TY", "BLOG")
	} else {
		tag("TY", "ELEC")
	}
	for _, a := range r.Authors {
		tag("AU", a.Inverted())
	}
	for _, a := range r.Editors {
		tag("ED", a.Inverted())
	}
	tag("TI", r.Title)
	tag("T2", r.Venue)
	tag("PY", r.Year)
	if y := parseYear(r.Year); y > 0 && r.Month > 0 {
		tag("DA", risDate(Date{Year: y, Month: r.Month, Day: r.Day}))
	}
	tag("PB", r.Publisher)
	tag("UR", r.URL)
	if r.Accessed.Year > 0 {
		tag("Y2", risDate(r.Accessed))
	}
	tag("AB", r.Abstract)
	tag("N1", r.Note)
}

// risLine puts a value on one line: RIS is a tag per line, so a line break in
// a title or abstract would start a line of its own that a reader takes as
// another tag ("ER  - " ends the record and lets the rest forge more).
func risLine(v string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case '\n', '\r', '\v', '\f', '\u0085', '\u2028', '\u2029':
			return ' '
		}
		return r
	}, v)
}

// risDate writes RIS's "YYYY/MM/DD/" form, with the parts it lacks empty.
func risDate(d Date) string {
	out := fmt.Sprintf("%04d/", d.Year)
	if d.Month > 0 {
		out += fmt.Sprintf("%02d/", d.Month)
		if d.Day > 0 {
			return out + fmt.Sprintf("%02d/", d.Day)
		}
		return out + "/"
	}
	return out + "//"
}

func risType(entryType string) string {
	switch entryType {
	case "article":
		return "JOUR"
	case "inproceedings":
		return "CPAPER"
	case "incollection", "inbook":
		return "CHAP"
	case "book":
		return "BOOK"
	case "phdthesis", "mastersthesis":
		return "THES"
	case "techreport":
		return "RPRT"
	default:
		return "GEN"
	}
}

func splitPages(pages string) (start, end string, ok bool) {
	p := strings.TrimSpace(pages)
	if p == "" {
		return "", "", false
	}
	for _, sep := range []string{"--", "–", "—", "-"} {
		if i := strings.Index(p, sep); i > 0 {
			return strings.TrimSpace(p[:i]), strings.TrimSpace(p[i+len(sep):]), true
		}
	}
	return "", "", false
}

// ── CSL-JSON ──────────────────────────────────────────────────

// CSLName is one creator in CSL-JSON's name shape.
type CSLName struct {
	Family              string `json:"family,omitempty"`
	Given               string `json:"given,omitempty"`
	NonDroppingParticle string `json:"non-dropping-particle,omitempty"`
	Suffix              string `json:"suffix,omitempty"`
	Literal             string `json:"literal,omitempty"`
}

// CSLDate carries a year, or a year and month, in CSL-JSON's date-parts shape.
type CSLDate struct {
	DateParts [][]int `json:"date-parts,omitempty"`
}

// CSLItem is one CSL-JSON bibliography item — the interchange format Zotero,
// Word and Google Docs all consume, and the input a CSL processor renders
// styles from. Field names follow CSL 1.0.2.
type CSLItem struct {
	ID             string    `json:"id"`
	Type           string    `json:"type"`
	CitationKey    string    `json:"citation-key,omitempty"`
	Title          string    `json:"title,omitempty"`
	Author         []CSLName `json:"author,omitempty"`
	Editor         []CSLName `json:"editor,omitempty"`
	Translator     []CSLName `json:"translator,omitempty"`
	Contributor    []CSLName `json:"contributor,omitempty"`
	ContainerTitle string    `json:"container-title,omitempty"`
	// ContainerShort is CSL's "container-title-short".
	ContainerShort  string   `json:"container-title-short,omitempty"`
	CollectionTitle string   `json:"collection-title,omitempty"`
	Volume          string   `json:"volume,omitempty"`
	Issue           string   `json:"issue,omitempty"`
	Number          string   `json:"number,omitempty"`
	Page            string   `json:"page,omitempty"`
	Edition         string   `json:"edition,omitempty"`
	Genre           string   `json:"genre,omitempty"`
	Publisher       string   `json:"publisher,omitempty"`
	PublisherPlace  string   `json:"publisher-place,omitempty"`
	ISBN            string   `json:"ISBN,omitempty"`
	ISSN            string   `json:"ISSN,omitempty"`
	DOI             string   `json:"DOI,omitempty"`
	URL             string   `json:"URL,omitempty"`
	Abstract        string   `json:"abstract,omitempty"`
	Note            string   `json:"note,omitempty"`
	Issued          *CSLDate `json:"issued,omitempty"`
	// Accessed is the day a web page was read, which styles print beside
	// its URL ("Accessed: Dec. 7, 2021" in IEEE).
	Accessed *CSLDate `json:"accessed,omitempty"`
	// EventTitle is where a talk was given (CSL 1.0.2); Event is the same
	// under the name CSL 1.0.1 styles read.
	EventTitle string `json:"event-title,omitempty"`
	Event      string `json:"event,omitempty"`
	EventPlace string `json:"event-place,omitempty"`
	Version    string `json:"version,omitempty"`
	Medium     string `json:"medium,omitempty"`
}

// CSL renders the reference as a CSL-JSON item.
func (r Reference) CSL() CSLItem {
	item := CSLItem{
		ID:              r.Key,
		Type:            cslType(r.Type),
		CitationKey:     r.Key,
		Title:           r.Title,
		ContainerTitle:  r.Venue,
		ContainerShort:  r.VenueShort,
		CollectionTitle: r.Series,
		Volume:          r.Volume,
		Issue:           r.Number,
		Page:            strings.ReplaceAll(r.Pages, "--", "-"),
		Edition:         r.Edition,
		Publisher:       r.Publisher,
		PublisherPlace:  r.Place,
		ISBN:            r.ISBN,
		ISSN:            r.ISSN,
		DOI:             r.DOI,
		URL:             r.URL,
		Abstract:        r.Abstract,
		Note:            r.Note,
	}
	item.Author = cslNames(r.Authors)
	item.Editor = cslNames(r.Editors)
	item.Translator = cslNames(r.Translators)
	item.Contributor = cslNames(r.Contributors)

	switch r.Type {
	case "techreport":
		// A report's number is its report number, not a journal issue.
		item.Number, item.Issue = r.Number, ""
	case "phdthesis":
		item.Genre = "PhD thesis"
	case "mastersthesis":
		item.Genre = "Master's thesis"
	}
	if f, ok := r.typedItem(); ok {
		item.Type = f.csl
		// Only a periodical's number is an issue; a standard's, a patent's
		// or a dataset's is its own.
		if !articleCSLTypes[item.Type] {
			item.Number, item.Issue = r.Number, ""
		}
		// A talk's meeting is its event, not a container.
		if item.Type == "speech" {
			if r.Event == "" {
				item.EventTitle = r.Venue
			}
			item.ContainerTitle, item.ContainerShort = "", ""
		}
	}
	if r.Genre != "" {
		item.Genre = r.Genre
	}
	if r.Event != "" {
		item.EventTitle = r.Event
	}
	item.Event = item.EventTitle
	item.EventPlace = r.EventPlace
	item.Version = r.Version
	item.Medium = r.Medium
	if parts := r.Accessed.Parts(); parts != nil && r.URL != "" {
		item.Accessed = &CSLDate{DateParts: [][]int{parts}}
	}

	// A preprint is CSL's "article": no journal, the repository as publisher,
	// and the repository's identifier as its number. DBLP files arXiv papers as
	// journal articles in "CoRR" with a volume of "abs/<id>", which a style
	// would otherwise print as a journal citation.
	if server := r.preprintServer(); server != "" {
		item.Type = "article"
		item.Genre = "Preprint"
		item.ContainerTitle, item.ContainerShort, item.Issue, item.Page = "", "", "", ""
		if strings.HasPrefix(item.Volume, "abs/") {
			item.Volume = ""
		}
		// The repository, not the company that registered the DOI (Cold
		// Spring Harbor Laboratory for bioRxiv, Elsevier for SSRN).
		item.Publisher = server
		// The bare identifier: styles print the repository name in front of
		// it themselves ("arXiv: 2106.09685" in IEEE).
		if id := r.eprint(); id != "" {
			item.Number = id
			// Every arXiv paper has a DataCite DOI, which APA and others
			// prefer to a bare URL.
			if server == "arXiv" && item.DOI == "" {
				item.DOI = "10.48550/arXiv." + id
				item.URL = "https://doi.org/" + item.DOI
			}
		}
	}

	if r.IsOnline() {
		item.Type = cslWebType(r.WebKind)
		if parts := r.Accessed.Parts(); parts != nil {
			item.Accessed = &CSLDate{DateParts: [][]int{parts}}
		}
	}

	if y := parseYear(r.Year); y > 0 {
		if parts := (Date{Year: y, Month: r.Month, Day: r.Day}).valid().Parts(); parts != nil {
			item.Issued = &CSLDate{DateParts: [][]int{parts}}
		}
	}
	return item
}

// cslWebType is CSL's type for a kind of web page.
func cslWebType(kind string) string {
	switch kind {
	case "blogPost":
		return "post-weblog"
	case "forumPost":
		return "post"
	default:
		return "webpage"
	}
}

func cslNames(authors []Author) []CSLName {
	var out []CSLName
	for _, a := range authors {
		out = append(out, cslName(a))
	}
	return out
}

// cslName maps one name into CSL-JSON's shape. An institutional name becomes a
// "literal", which every CSL processor renders whole; a mononym has no given
// name and is carried as a literal for the same reason. A lowercase particle
// ("van", "de la") is split out, so styles that sort or print it separately
// can, and the suffix gets its own field instead of trailing the surname.
func cslName(a Author) CSLName {
	if a.IsLiteral() {
		return CSLName{Literal: a.Full()}
	}
	if strings.TrimSpace(a.First) == "" {
		return CSLName{Literal: a.Full()}
	}
	n := CSLName{Family: a.Last, Given: a.First, Suffix: a.Suffix}
	words := strings.Fields(a.Last)
	i := 0
	for i < len(words)-1 && isParticle(words[i]) {
		i++
	}
	if i > 0 {
		n.NonDroppingParticle = strings.Join(words[:i], " ")
		n.Family = strings.Join(words[i:], " ")
	}
	return n
}

func cslType(entryType string) string {
	switch entryType {
	case "article":
		return "article-journal"
	case "inproceedings":
		return "paper-conference"
	case "incollection", "inbook":
		return "chapter"
	case "book":
		return "book"
	case "phdthesis", "mastersthesis":
		return "thesis"
	case "techreport":
		return "report"
	default:
		return "document"
	}
}

// venueEntryTypes are the BibTeX entry types with a journal or booktitle.
var venueEntryTypes = map[string]bool{"article": true, "inproceedings": true, "incollection": true, "inbook": true}

// bibtexVenue is the venue as BibTeX prints it. An arXiv preprint cited as
// an article names the paper the way arXiv's and Google Scholar's own entries
// do — "arXiv preprint arXiv:2106.09685" — rather than the indexer's name for
// the repository ("arXiv (Cornell University)"). DBLP's "CoRR" is kept: an
// entry that came from DBLP stays as DBLP wrote it.
func (r Reference) bibtexVenue() string {
	if r.Type != "article" || r.preprintServer() != "arXiv" {
		return r.Venue
	}
	venue := strings.ToLower(strings.TrimSpace(r.Venue))
	if venue != "" && !strings.Contains(venue, "arxiv") {
		return r.Venue
	}
	if id := r.eprint(); id != "" {
		return "arXiv preprint arXiv:" + id
	}
	return r.Venue
}

// preprintServer names the repository a preprint was posted to, or "" for a
// work that is not a preprint. The venue is what DBLP ("CoRR"), Crossref and
// OpenAlex ("arXiv (Cornell University)") record; the DOI prefix catches
// preprints whose venue was left empty.
func (r Reference) preprintServer() string {
	// A web page on arxiv.org (a listing, a help page) is not a preprint.
	if r.IsOnline() {
		return ""
	}
	if r.Repository != "" {
		return r.Repository
	}
	venue := strings.ToLower(strings.TrimSpace(r.Venue))
	doi := strings.ToLower(r.DOI)
	switch {
	case venue == "corr" || strings.Contains(venue, "arxiv") || strings.HasPrefix(doi, "10.48550/"):
		return "arXiv"
	case strings.Contains(venue, "biorxiv"):
		return "bioRxiv"
	case strings.Contains(venue, "medrxiv"):
		return "medRxiv"
	case strings.Contains(venue, "ssrn") || strings.HasPrefix(doi, "10.2139/"):
		return "SSRN"
	}
	return ""
}

// eprint is the preprint's identifier on its server: the cached eprint field,
// DBLP's "abs/<id>" volume, or the id inside an arXiv DOI.
func (r Reference) eprint() string {
	if r.EprintID != "" {
		return r.EprintID
	}
	if r.preprintServer() != "arXiv" {
		return ""
	}
	if id, ok := strings.CutPrefix(r.Volume, "abs/"); ok {
		return id
	}
	if len(r.DOI) > len(arxivDOIPrefix) && strings.EqualFold(r.DOI[:len(arxivDOIPrefix)], arxivDOIPrefix) {
		return r.DOI[len(arxivDOIPrefix):]
	}
	return ""
}

// parseYear reads the first four-digit year in s: "2021", "c. 1999", and the
// start of a range like "2020-2021". Anything else is 0.
func parseYear(s string) int {
	run, y := 0, 0
	for _, r := range s + " " {
		if r >= '0' && r <= '9' {
			run++
			y = y*10 + int(r-'0')
			continue
		}
		if run == 4 && y >= 1000 {
			return y
		}
		run, y = 0, 0
	}
	return 0
}

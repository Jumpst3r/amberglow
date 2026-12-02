package bibgen

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// The regression this package exists to prevent: a user corrects metadata in
// the UI, and the correction must win over the stale cached upstream record.
func TestFromDocument_RowBeatsCachedBibtex(t *testing.T) {
	doc := db.Document{
		Description: "Attention Is All You Need",
		Authors:     "Ashish Vaswani; Noam Shazeer",
		PubYear:     "2017",
		Venue:       "NeurIPS",
		VenueType:   "conference",
		RawBibtex: `@article{stale2011key,
  author = {Wrong, Walter},
  title = {{An Outdated Title}},
  journal = {Journal of Staleness},
  year = {2011}
}`,
	}

	r := FromDocument(doc)

	if r.Title != "Attention Is All You Need" {
		t.Errorf("Title = %q, want the edited row value", r.Title)
	}
	if r.Year != "2017" {
		t.Errorf("Year = %q, want 2017", r.Year)
	}
	if r.Venue != "NeurIPS" {
		t.Errorf("Venue = %q, want NeurIPS", r.Venue)
	}
	if r.Type != "inproceedings" {
		t.Errorf("Type = %q, want inproceedings", r.Type)
	}
	if len(r.Authors) != 2 || r.Authors[0].Last != "Vaswani" {
		t.Errorf("Authors = %+v, want the edited row value", r.Authors)
	}
	// The imported key is kept so existing \cite commands keep resolving.
	if r.Key != "stale2011key" {
		t.Errorf("Key = %q, want the imported cite key preserved", r.Key)
	}

	out := r.BibTeX()
	for _, want := range []string{"Attention Is All You Need", "Vaswani, Ashish", "NeurIPS", "2017"} {
		if !strings.Contains(out, want) {
			t.Errorf("BibTeX() missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Outdated") || strings.Contains(out, "Walter") {
		t.Errorf("BibTeX() leaked the stale cached record:\n%s", out)
	}
}

// The other half of F2: an empty column falls back to the imported record
// rather than losing data the import captured.
func TestFromDocument_CachedBackfillsEmptyColumns(t *testing.T) {
	doc := db.Document{
		Description: "A Paper",
		PubYear:     "1999",
		RawBibtex: `@book{key1999a,
  publisher = {MIT Press},
  volume = {4}
}`,
	}
	r := FromDocument(doc)
	if r.Publisher != "MIT Press" {
		t.Errorf("Publisher = %q, want MIT Press from the cached record", r.Publisher)
	}
	if r.Volume != "4" {
		t.Errorf("Volume = %q, want 4 from the cached record", r.Volume)
	}
	if r.Type != "book" {
		t.Errorf("Type = %q, want book from the cached entry type", r.Type)
	}
}

// Nothing is dropped for want of metadata — the silent-omission half of F2.
func TestFromDocument_BareDocumentStillCites(t *testing.T) {
	r := FromDocument(db.Document{FileName: "scan-of-something.pdf"})
	if r.Type != "misc" {
		t.Errorf("Type = %q, want misc", r.Type)
	}
	if r.Title != "scan-of-something" {
		t.Errorf("Title = %q, want the filename as a last resort", r.Title)
	}
	out := r.BibTeX()
	if !strings.HasPrefix(out, "@misc{") || !strings.Contains(out, "scan-of-something") {
		t.Errorf("BibTeX() = %q, want a renderable @misc entry", out)
	}
}

// TestFromDocument_NonBibtexCacheIsIgnored covers rows written before the DBLP
// fetcher validated its responses, where documents.raw_bibtex holds a bot
// challenge page instead of a record. The page must contribute nothing — in
// particular it must not supply the cite key, which is taken verbatim from the
// cached entry whenever one is present.
func TestFromDocument_NonBibtexCacheIsIgnored(t *testing.T) {
	d := db.Document{
		FileName:    "paper.pdf",
		Description: "A Real Title",
		Authors:     "Alice Smith",
		PubYear:     "2023",
		RawBibtex: `<!DOCTYPE html><html><head><title>Just a moment...</title></head>` +
			`<style>@media{a,b}</style><body>Checking your browser…</body></html>`,
	}
	r := FromDocument(d)
	if r.Key != BuildKey(r.Authors, r.Year, r.Title) {
		t.Errorf("Key = %q, want a key built from the row rather than mined from the page", r.Key)
	}
	if r.Title != "A Real Title" {
		t.Errorf("Title = %q, want the row's title", r.Title)
	}
	out := r.BibTeX()
	if strings.Contains(out, "DOCTYPE") || strings.Contains(out, "browser") {
		t.Errorf("BibTeX() = %q, want no trace of the cached page", out)
	}
}

func TestParseAuthors(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want []Author
	}{
		{"bibtex and-joined", "Vaswani, Ashish and Shazeer, Noam", []Author{{First: "Ashish", Last: "Vaswani"}, {First: "Noam", Last: "Shazeer"}}},
		{"semicolon full names", "Ashish Vaswani; Noam Shazeer", []Author{{First: "Ashish", Last: "Vaswani"}, {First: "Noam", Last: "Shazeer"}}},
		{"single inverted", "Knuth, Donald E.", []Author{{First: "Donald E.", Last: "Knuth"}}},
		{"single natural", "Donald Knuth", []Author{{First: "Donald", Last: "Knuth"}}},
		{"mononym", "Plato", []Author{{First: "", Last: "Plato"}}},
		{"comma list of three", "Alice Smith, Bob Jones, Carol White", []Author{{First: "Alice", Last: "Smith"}, {First: "Bob", Last: "Jones"}, {First: "Carol", Last: "White"}}},
		{"comma list of two", "Alice Smith, Bob Jones", []Author{{First: "Alice", Last: "Smith"}, {First: "Bob", Last: "Jones"}}},
		{"inverted initials list", "Smith, J., Doe, K. L.", []Author{{First: "J.", Last: "Smith"}, {First: "K. L.", Last: "Doe"}}},
		{"apa ampersand list", "Smith, J., Doe, K., & Lee, M.", []Author{{First: "J.", Last: "Smith"}, {First: "K.", Last: "Doe"}, {First: "M.", Last: "Lee"}}},
		{"oxford comma", "Alice Smith, Bob Jones, and Carol White", []Author{{First: "Alice", Last: "Smith"}, {First: "Bob", Last: "Jones"}, {First: "Carol", Last: "White"}}},
		{"list closed by and", "Alice Smith, Bob Jones and Carol White", []Author{{First: "Alice", Last: "Smith"}, {First: "Bob", Last: "Jones"}, {First: "Carol", Last: "White"}}},
		{"bibtex mixed order stays one name each", "Smith, Alice and Bob Jones", []Author{{First: "Alice", Last: "Smith"}, {First: "Bob", Last: "Jones"}}},
		{"inverted with initials", "Smith, J. R.", []Author{{First: "J. R.", Last: "Smith"}}},
		{"particle natural", "Ludwig van Beethoven", []Author{{First: "Ludwig", Last: "van Beethoven"}}},
		{"particles natural", "Juan de la Cruz", []Author{{First: "Juan", Last: "de la Cruz"}}},
		{"particle inverted", "de la Cruz, Juan Carlos", []Author{{First: "Juan Carlos", Last: "de la Cruz"}}},
		{"suffix natural", "Martin Luther King Jr.", []Author{{First: "Martin Luther", Last: "King", Suffix: "Jr."}}},
		{"suffix bibtex order", "King, Jr., Martin Luther", []Author{{First: "Martin Luther", Last: "King", Suffix: "Jr."}}},
		{"suffix ris order", "King, Martin Luther, Jr.", []Author{{First: "Martin Luther", Last: "King", Suffix: "Jr."}}},
		{"suffix in comma list", "Martin Luther King, Jr., Ann Lee", []Author{{First: "Martin Luther", Last: "King", Suffix: "Jr."}, {First: "Ann", Last: "Lee"}}},
		{"empty", "   ", nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ParseAuthors(tc.in)
			if len(got) != len(tc.want) {
				t.Fatalf("ParseAuthors(%q) = %+v, want %+v", tc.in, got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Errorf("author %d = %+v, want %+v", i, got[i], tc.want[i])
				}
			}
		})
	}
}

func TestBibTeXEscaping(t *testing.T) {
	r := FromDocument(db.Document{
		Description: "Cost & Benefit: 50% of C_x",
		Authors:     "Ann Lee",
		PubYear:     "2020",
	})
	out := r.BibTeX()
	for _, want := range []string{`\&`, `\%`, `\_`} {
		if !strings.Contains(out, want) {
			t.Errorf("BibTeX() did not escape %s:\n%s", want, out)
		}
	}
}

// A stray brace in a title would close the field early and corrupt every
// entry after it in the file.
func TestBibTeXBracesInTitleDoNotBreakTheEntry(t *testing.T) {
	r := FromDocument(db.Document{
		Description: "On the set {x, y} and its closure}",
		Authors:     "Ann Lee",
		PubYear:     "2020",
	})
	out := r.BibTeX()

	// Outside the escaped value, the entry's own braces must balance.
	depth := 0
	for i := 0; i < len(out); i++ {
		if i > 0 && out[i-1] == '\\' {
			continue // escaped brace, not structural
		}
		switch out[i] {
		case '{':
			depth++
		case '}':
			depth--
		}
		if depth < 0 {
			t.Fatalf("entry closed early at byte %d:\n%s", i, out)
		}
	}
	if depth != 0 {
		t.Errorf("unbalanced braces (depth %d):\n%s", depth, out)
	}
}

func TestNormalizeDOIAndPages(t *testing.T) {
	r := FromDocument(db.Document{
		Description: "T",
		DOI:         "https://doi.org/10.1145/1234.5678",
		Pages:       "12-34",
	})
	if r.DOI != "10.1145/1234.5678" {
		t.Errorf("DOI = %q, want the bare form", r.DOI)
	}
	if r.Pages != "12--34" {
		t.Errorf("Pages = %q, want the BibTeX double dash", r.Pages)
	}
	if r.URL != "https://doi.org/10.1145/1234.5678" {
		t.Errorf("URL = %q, want the DOI resolver", r.URL)
	}
}

func TestDisambiguateKeys(t *testing.T) {
	refs := []Reference{{Key: "smith2020x"}, {Key: "smith2020x"}, {Key: "smith2020x"}, {Key: "other"}}
	got := DisambiguateKeys(refs)
	keys := []string{got[0].Key, got[1].Key, got[2].Key, got[3].Key}
	want := []string{"smith2020x", "smith2020xa", "smith2020xb", "other"}
	for i := range want {
		if keys[i] != want[i] {
			t.Errorf("key %d = %q, want %q", i, keys[i], want[i])
		}
	}
}

// A suffixed key must not land on a key another entry already has.
func TestDisambiguateKeys_SkipsTakenSuffixes(t *testing.T) {
	refs := DisambiguateKeys([]Reference{{Key: "smith2020a"}, {Key: "smith2020"}, {Key: "smith2020"}})
	seen := map[string]bool{}
	for _, r := range refs {
		if seen[r.Key] {
			t.Fatalf("duplicate key %q in %+v", r.Key, refs)
		}
		seen[r.Key] = true
	}
	if refs[0].Key != "smith2020a" || refs[1].Key != "smith2020" || refs[2].Key != "smith2020b" {
		t.Errorf("keys = %q %q %q", refs[0].Key, refs[1].Key, refs[2].Key)
	}
	if keySuffix(25) != "z" || keySuffix(26) != "aa" || keySuffix(27) != "ab" {
		t.Errorf("keySuffix past z = %q %q", keySuffix(26), keySuffix(27))
	}
}

func TestDecodeLaTeX(t *testing.T) {
	tests := map[string]string{
		`M{\"u}ller`:                 "Müller",
		`M\"{u}ller`:                 "Müller",
		`{\'E}tudes`:                 "Études",
		`Andr\'{e}`:                  "André",
		`Gar\c{c}on`:                 "Garçon",
		`Dvo\v{r}\'ak`:               "Dvořák",
		`Erd\H{o}s`:                  "Erdős",
		`\L{}ukasz`:                  "Łukasz",
		`Stra{\ss}e`:                 "Straße",
		`{\O}rsted`:                  "Ørsted",
		`Mart\'{\i}n`:                "Martín",
		`R\&D at 50\%`:               "R&D at 50%",
		`\emph{Deep} Learning`:       "Deep Learning",
		`{GPU}-accelerated`:          "GPU-accelerated",
		`An $O(n \log n)$ algorithm`: `An $O(n \log n)$ algorithm`,
		`Costs \$5`:                  "Costs $5",
		`Hello~World`:                "Hello World",
		`Wait\ldots{} what`:          "Wait… what",
		`plain title`:                "plain title",
	}
	for in, want := range tests {
		if got := decodeLaTeX(in); got != want {
			t.Errorf("decodeLaTeX(%q) = %q, want %q", in, got, want)
		}
	}
}

// Cached upstream entries are decoded, not stripped: M{\"u}ller used to come
// out as M"uller.
func TestFromDocument_DecodesCachedLaTeX(t *testing.T) {
	r := FromDocument(db.Document{
		FileName: "x.pdf",
		RawBibtex: `@article{mueller2020,
  author = {M{\"u}ller, Hans and Dvo{\v{r}}{\'a}k, Anton},
  title = {On {\'E}tudes},
  url = {https://example.org/~hans},
  year = {2020}
}`,
	})
	if r.Title != "On Études" {
		t.Errorf("Title = %q", r.Title)
	}
	if len(r.Authors) != 2 || r.Authors[0].Last != "Müller" || r.Authors[1].Last != "Dvořák" {
		t.Errorf("Authors = %+v", r.Authors)
	}
	if r.URL != "https://example.org/~hans" {
		t.Errorf("URL = %q, want the tilde kept", r.URL)
	}
}

func TestParseYearAndMonth(t *testing.T) {
	years := map[string]int{"2021": 2021, "c. 1999": 1999, "2020-2021": 2020, "2020–21": 2020, "99": 0, "20201": 0, "": 0, "n.d.": 0}
	for in, want := range years {
		if got := parseYear(in); got != want {
			t.Errorf("parseYear(%q) = %d, want %d", in, got, want)
		}
	}
	months := map[string]int{"jan": 1, "March": 3, "sept.": 9, "12": 12, "03": 3, "13": 0, "": 0, "spring": 0}
	for in, want := range months {
		if got := parseMonth(in); got != want {
			t.Errorf("parseMonth(%q) = %d, want %d", in, got, want)
		}
	}
}

// A suffix survives the round trip through the creators table, and each format
// writes it in its own order.
func TestSuffixRoundTrip(t *testing.T) {
	creators := CreatorsFromAuthorString("Martin Luther King Jr.", db.CreatorSourceParsed)
	if len(creators) != 1 || creators[0].Family != "King, Jr." || creators[0].Given != "Martin Luther" {
		t.Fatalf("stored creator = %+v", creators)
	}
	if got := creators[0].Display(); got != "Martin Luther King, Jr." {
		t.Errorf("Display() = %q", got)
	}
	r := FromDocument(db.Document{Description: "Why We Can't Wait", PubYear: "1964", Creators: creators})
	if len(r.Authors) != 1 || r.Authors[0].Last != "King" || r.Authors[0].Suffix != "Jr." {
		t.Fatalf("Authors = %+v", r.Authors)
	}
	if !strings.Contains(r.BibTeX(), "author    = {King, Jr., Martin Luther}") {
		t.Errorf("BibTeX() = %s", r.BibTeX())
	}
	if !strings.Contains(r.RIS(), "AU  - King, Martin Luther, Jr.") {
		t.Errorf("RIS() = %s", r.RIS())
	}
	if n := r.CSL().Author[0]; n.Family != "King" || n.Given != "Martin Luther" || n.Suffix != "Jr." {
		t.Errorf("CSL author = %+v", n)
	}
	if r.Key != "king1964cant" {
		t.Errorf("Key = %q, want the suffix kept out of it", r.Key)
	}
}

func sampleRef() Reference {
	return FromDocument(db.Document{
		Description: "Attention Is All You Need",
		Authors:     "Ashish Vaswani; Noam Shazeer; Niki Parmar",
		PubYear:     "2017",
		Venue:       "Advances in Neural Information Processing Systems",
		VenueType:   "conference",
		Pages:       "5998--6008",
		DOI:         "10.5555/3295222",
	})
}

func TestRIS(t *testing.T) {
	out := sampleRef().RIS()
	for _, want := range []string{"TY  - CPAPER", "AU  - Vaswani, Ashish", "PY  - 2017", "SP  - 5998", "EP  - 6008", "ER  - "} {
		if !strings.Contains(out, want) {
			t.Errorf("RIS() missing %q:\n%s", want, out)
		}
	}
}

func TestCSLJSON(t *testing.T) {
	out, err := Render([]Reference{sampleRef()}, FormatCSL)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	var items []map[string]any
	if err := json.Unmarshal([]byte(out), &items); err != nil {
		t.Fatalf("CSL output is not valid JSON: %v\n%s", err, out)
	}
	if len(items) != 1 {
		t.Fatalf("got %d items, want 1", len(items))
	}
	if items[0]["type"] != "paper-conference" {
		t.Errorf("type = %v, want paper-conference", items[0]["type"])
	}
	issued, ok := items[0]["issued"].(map[string]any)
	if !ok {
		t.Fatalf("issued missing: %v", items[0])
	}
	parts := issued["date-parts"].([]any)[0].([]any)
	if int(parts[0].(float64)) != 2017 {
		t.Errorf("issued year = %v, want 2017", parts[0])
	}
}

func TestParseFormat(t *testing.T) {
	for _, in := range []string{"", "bibtex", "BIB", "ris", "csl-json", "CSL"} {
		if _, ok := ParseFormat(in); !ok {
			t.Errorf("ParseFormat(%q) rejected a supported format", in)
		}
	}
	// Styled references are rendered in the browser from CSL-JSON.
	for _, in := range []string{"endnote", "apa", "mla", "chicago"} {
		if _, ok := ParseFormat(in); ok {
			t.Errorf("ParseFormat(%q) accepted an unsupported format", in)
		}
	}
}

func cslJSON(t *testing.T, r Reference) map[string]any {
	t.Helper()
	b, err := json.Marshal(r.CSL())
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return m
}

func TestCSL_NamesKeyAndDate(t *testing.T) {
	r := FromDocument(db.Document{
		Description: "Symphony Analysis",
		PubYear:     "2021",
		Creators: []db.Creator{
			author("Ludwig", "van Beethoven"),
			author("Martin Luther", "King, Jr."),
			{Role: db.RoleTranslator, Given: "Ann", Family: "Lee"},
			{Role: db.RoleContributor, Literal: "Vienna Philharmonic"},
		},
		RawBibtex: "@article{beethoven2021, year = {2021}, month = mar, isbn = {978-0-00-000000-0}}",
	})
	m := cslJSON(t, r)
	if m["citation-key"] != "beethoven2021" || m["id"] != "beethoven2021" {
		t.Errorf("citation-key = %v, id = %v", m["citation-key"], m["id"])
	}
	authors := m["author"].([]any)
	first := authors[0].(map[string]any)
	if first["family"] != "Beethoven" || first["non-dropping-particle"] != "van" || first["given"] != "Ludwig" {
		t.Errorf("author 0 = %v", first)
	}
	second := authors[1].(map[string]any)
	if second["family"] != "King" || second["suffix"] != "Jr." {
		t.Errorf("author 1 = %v", second)
	}
	if tr := m["translator"].([]any)[0].(map[string]any); tr["family"] != "Lee" {
		t.Errorf("translator = %v", tr)
	}
	if c := m["contributor"].([]any)[0].(map[string]any); c["literal"] != "Vienna Philharmonic" {
		t.Errorf("contributor = %v", c)
	}
	parts := m["issued"].(map[string]any)["date-parts"].([]any)[0].([]any)
	if len(parts) != 2 || parts[0].(float64) != 2021 || parts[1].(float64) != 3 {
		t.Errorf("issued = %v, want [2021 3]", parts)
	}
	if m["ISBN"] != "978-0-00-000000-0" {
		t.Errorf("ISBN = %v", m["ISBN"])
	}
}

// A month cached for one year must not attach itself to a year the user
// corrected by hand.
func TestCSL_MonthDroppedWhenYearWasEdited(t *testing.T) {
	r := FromDocument(db.Document{
		Description: "Paper", Authors: "Ann Lee", PubYear: "2022",
		RawBibtex: "@article{lee2021, year = {2021}, month = mar}",
	})
	if r.Month != 0 {
		t.Errorf("Month = %d, want 0 for an edited year", r.Month)
	}
}

func TestCSL_PreprintFromDBLPCoRR(t *testing.T) {
	r := FromDocument(db.Document{
		Description: "LoRA: Low-Rank Adaptation of Large Language Models",
		Authors:     "Edward J. Hu; Yelong Shen",
		PubYear:     "2021",
		Venue:       "CoRR",
		VenueType:   "journal",
		Volume:      "abs/2106.09685",
	})
	m := cslJSON(t, r)
	if m["type"] != "article" || m["genre"] != "Preprint" {
		t.Errorf("type = %v, genre = %v, want a preprint", m["type"], m["genre"])
	}
	if m["number"] != "2106.09685" || m["publisher"] != "arXiv" {
		t.Errorf("number = %v, publisher = %v", m["number"], m["publisher"])
	}
	if m["DOI"] != "10.48550/arXiv.2106.09685" || m["URL"] != "https://doi.org/10.48550/arXiv.2106.09685" {
		t.Errorf("DOI = %v, URL = %v, want the arXiv DataCite DOI", m["DOI"], m["URL"])
	}
	for _, k := range []string{"container-title", "volume"} {
		if _, ok := m[k]; ok {
			t.Errorf("%s = %v, want it dropped for a preprint", k, m[k])
		}
	}
	bib := r.BibTeX()
	if !strings.Contains(bib, "eprint    = {2106.09685}") || !strings.Contains(bib, "archiveprefix = {arXiv}") {
		t.Errorf("BibTeX() lacks the eprint fields:\n%s", bib)
	}
}

func TestCSL_PreprintFromArxivDOI(t *testing.T) {
	r := FromDocument(db.Document{Description: "X", Authors: "Ann Lee", PubYear: "2023", DOI: "10.48550/arXiv.2301.00001"})
	m := cslJSON(t, r)
	if m["type"] != "article" || m["number"] != "2301.00001" || m["DOI"] != "10.48550/arXiv.2301.00001" {
		t.Errorf("type = %v, number = %v", m["type"], m["number"])
	}
}

func TestCSL_ReportAndThesis(t *testing.T) {
	report := FromDocument(db.Document{
		Description: "A Report", Authors: "Ann Lee", PubYear: "2020", Number: "TR-42",
		RawBibtex: "@techreport{lee2020, institution = {MIT}, number = {TR-42}}",
	})
	m := cslJSON(t, report)
	if m["type"] != "report" || m["number"] != "TR-42" {
		t.Errorf("report type = %v, number = %v", m["type"], m["number"])
	}
	if _, ok := m["issue"]; ok {
		t.Errorf("report issue = %v, want the number as a report number", m["issue"])
	}

	thesis := FromDocument(db.Document{Description: "A Thesis", Authors: "Ann Lee", PubYear: "2020", VenueType: "thesis"})
	if m := cslJSON(t, thesis); m["type"] != "thesis" || m["genre"] != "PhD thesis" {
		t.Errorf("thesis type = %v, genre = %v", m["type"], m["genre"])
	}
}

func TestRIS_DateAndBookFields(t *testing.T) {
	r := FromDocument(db.Document{
		Description: "A Book", Authors: "Ann Lee", PubYear: "2019", VenueType: "book", Publisher: "MIT Press",
		RawBibtex: "@book{lee2019, year = {2019}, month = {7}, address = {Cambridge, MA}, edition = {2nd}, isbn = {978-0-262-00000-0}}",
	})
	out := r.RIS()
	for _, want := range []string{"DA  - 2019/07//", "CY  - Cambridge, MA", "ET  - 2nd", "SN  - 978-0-262-00000-0"} {
		if !strings.Contains(out, want) {
			t.Errorf("RIS() missing %q:\n%s", want, out)
		}
	}
	if bib := r.BibTeX(); !strings.Contains(bib, "month     = jul,") {
		t.Errorf("BibTeX() month:\n%s", bib)
	}
}

// A mononym with a suffix is braced whole, and its braces are not escaped.
func TestBibTeX_MononymWithSuffix(t *testing.T) {
	r := FromDocument(db.Document{Description: "Laws", PubYear: "2000", Creators: []db.Creator{author("", "Plato II")}})
	if bib := r.BibTeX(); !strings.Contains(bib, "author    = {{Plato II}}") {
		t.Errorf("BibTeX() = %s", bib)
	}
}

func TestBibTeX_ArxivPreprintWithoutDBLP(t *testing.T) {
	r := FromDocument(db.Document{
		Description: "Securing Computer-Use Agents Against Branch Steering Attacks",
		Authors:     "Giulio Zingrillo; Hanna Foerster",
		PubYear:     "2026",
		Venue:       "arXiv (Cornell University)",
		VenueType:   "journal",
		DOI:         "10.48550/arxiv.2610.03089",
		RawCSL:      `{"type":"article","genre":"preprint","publisher":"arXiv","number":"2610.03089","primary-class":"cs.CR"}`,
	})
	bib := r.BibTeX()
	for _, want := range []string{
		"journal   = {arXiv preprint arXiv:2610.03089}",
		"doi       = {10.48550/arXiv.2610.03089}",
		"eprint    = {2610.03089}",
		"archiveprefix = {arXiv}",
		"primaryclass = {cs.CR}",
		"url       = {https://doi.org/10.48550/arXiv.2610.03089}",
	} {
		if !strings.Contains(bib, want) {
			t.Errorf("BibTeX() lacks %q:\n%s", want, bib)
		}
	}
	if strings.Contains(bib, "publisher") {
		t.Errorf("BibTeX() names arXiv as a publisher:\n%s", bib)
	}
}

func TestBibTeX_DBLPCoRRKeepsItsVenue(t *testing.T) {
	r := FromDocument(db.Document{Description: "LoRA", Authors: "Edward J. Hu", PubYear: "2021", Venue: "CoRR", VenueType: "journal", Volume: "abs/2106.09685"})
	if bib := r.BibTeX(); !strings.Contains(bib, "journal   = {CoRR}") {
		t.Errorf("BibTeX() rewrote DBLP's venue:\n%s", bib)
	}
}

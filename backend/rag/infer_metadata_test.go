package rag

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Jumpst3r/amberglow/backend/db"
)

func TestInferredMetadataNormalize(t *testing.T) {
	cases := []struct {
		name      string
		in        InferredMetadata
		wantType  string
		wantPaper bool
	}{
		{"paper type is a research paper", InferredMetadata{ItemType: "conferencePaper"}, "conferencePaper", true},
		{"standard is not", InferredMetadata{ItemType: "standard", IsResearchPaper: true}, "standard", false},
		{"report keeps the model's call", InferredMetadata{ItemType: "report", IsResearchPaper: true}, "report", true},
		{"report keeps the model's call (no)", InferredMetadata{ItemType: "report"}, "report", false},
		{"unknown type dropped", InferredMetadata{ItemType: "webpage2", IsResearchPaper: true}, "", true},
		{"generic document on a paper says nothing", InferredMetadata{ItemType: "document", IsResearchPaper: true}, "", true},
		{"untyped keeps the model's call", InferredMetadata{IsResearchPaper: true}, "", true},
	}
	for _, c := range cases {
		m := c.in
		m.normalize()
		if m.ItemType != c.wantType || m.IsResearchPaper != c.wantPaper {
			t.Errorf("%s: got type %q paper %v, want %q %v", c.name, m.ItemType, m.IsResearchPaper, c.wantType, c.wantPaper)
		}
	}
}

func TestNormalizeFields(t *testing.T) {
	m := InferredMetadata{
		ItemType: "report", Date: "April 2021", Version: "2021-04", Genre: " Datasheet ",
		Number: strings.Repeat("x", 120), ISBN: "9780306406157",
	}
	m.normalize()
	if m.Date != "2021-04" {
		t.Errorf("date = %q, want 2021-04", m.Date)
	}
	if m.Version != "" {
		t.Errorf("a version that is the date was kept: %q", m.Version)
	}
	if m.Genre != "Datasheet" || m.Number != "" || m.ISBN == "" {
		t.Errorf("got %+v", m)
	}

	future := InferredMetadata{ItemType: "standard", Date: "2999", Genre: "Standard", ISBN: "9780306406157"}
	future.normalize()
	if future.Date != "" || future.Genre != "" || future.ISBN != "" {
		t.Errorf("a far-future date, a standard's genre or ISBN was kept: %+v", future)
	}
	title := InferredMetadata{Description: "RFC 9110", Number: "rfc 9110"}
	title.normalize()
	if title.Number != "" {
		t.Errorf("a number that is the title was kept")
	}
}

func TestModelAnswerUnknownType(t *testing.T) {
	m := finishInference(modelAnswer{ItemType: "unknown", Description: "Something"}, docText{Pages: []string{"Something"}}, nil)
	if m.ItemType != "" {
		t.Errorf("unknown became %q", m.ItemType)
	}
}

// Every type the extractor may answer with is one the library knows.
func TestInferableItemTypesAreKnown(t *testing.T) {
	for _, it := range inferableItemTypes {
		if !strings.Contains(string(metadataResponseSchema), `"`+it+`"`) {
			t.Errorf("%s missing from the response schema", it)
		}
		m := InferredMetadata{ItemType: it}
		m.normalize()
		if it == "document" {
			continue
		}
		if m.ItemType != it {
			t.Errorf("%s is not a known item type", it)
		}
	}
}

func TestAdoptInferredWork(t *testing.T) {
	meta := Metadata{IsResearchPaper: true}
	meta.adoptInferredWork(InferredMetadata{ItemType: "standard", Publisher: "IETF", Number: "RFC 9110", Date: "2022-06"})
	if meta.ItemType != "standard" || meta.Publisher != "IETF" || meta.Number != "RFC 9110" || meta.PubDate != "2022-06" || meta.IsResearchPaper {
		t.Errorf("got %+v", meta)
	}
	online := Metadata{SourceURL: "https://example.org/report.pdf"}
	online.adoptInferredWork(InferredMetadata{ItemType: "report"})
	if online.AccessDate == "" {
		t.Error("a report fetched from the web has no access date")
	}
	paper := Metadata{SourceURL: "https://arxiv.org/pdf/2101.00001"}
	paper.adoptInferredWork(InferredMetadata{ItemType: "preprint"})
	if paper.AccessDate != "" {
		t.Errorf("a paper got an access date: %q", paper.AccessDate)
	}
	web := Metadata{ItemType: "webpage", Venue: "Example"}
	web.adoptInferredWork(InferredMetadata{ItemType: "report", Publisher: "X"})
	if web.ItemType != "webpage" || web.Publisher != "" {
		t.Errorf("a web page took the first page's type: %+v", web)
	}
}

func TestMetadataResponseSchemaIsJSON(t *testing.T) {
	var v map[string]any
	if err := json.Unmarshal(metadataResponseSchema, &v); err != nil {
		t.Fatal(err)
	}
}

func TestLeadingPagesAndPrompt(t *testing.T) {
	raw := "Cover title\fDocument control\nRev B\fThird page\fFourth page\f"
	pages := leadingPages(raw, 3)
	if len(pages) != 3 || pages[2] != "Third page" {
		t.Fatalf("pages = %q", pages)
	}
	prompt := inferencePrompt(docText{Pages: pages}, map[string]string{"Title": "Microsoft Word - draft3.docx", "Author": "Jane Doe", "CreationDate": "2021-04-08T10:00:00Z"})
	for _, want := range []string{"--- Page 1 ---\nCover title", "--- Page 2 ---", "--- Page 3 ---", "Author: Jane Doe", "Created: 2021-04-08"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt lacks %q:\n%s", want, prompt)
		}
	}
	if strings.Contains(prompt, "Fourth page") || strings.Contains(prompt, "Microsoft Word") {
		t.Errorf("prompt has a fourth page or a junk title:\n%s", prompt)
	}
	if inferencePrompt(docText{Pages: leadingPages("  \f \f", 3)}, map[string]string{"Title": "Real title"}) != "" {
		t.Error("a PDF with no text still made a prompt")
	}

	long := strings.Repeat("é", firstPageChars)
	p := inferencePrompt(docText{Pages: []string{long, long, long}}, nil)
	if len(p) > inferenceChars+200 {
		t.Errorf("prompt is %d bytes, over budget", len(p))
	}
	if !utf8.ValidString(p) {
		t.Error("clipping split a character")
	}
}

func TestInfoHints(t *testing.T) {
	cases := map[string]bool{
		"Microsoft Word - report_final.docx": false,
		"untitled":                           false,
		"Administrator":                      false,
		"12345-678":                          false,
		"STM32F405 User Manual":              true,
		"Template Matching in Practice":      true,
	}
	for v, useful := range cases {
		if got := usefulInfoTitle(v) != ""; got != useful {
			t.Errorf("usefulInfoTitle(%q) useful = %v, want %v", v, got, useful)
		}
	}
	m := finishInference(modelAnswer{ItemType: "report"}, docText{Pages: []string{"| table | of | values |"}}, map[string]string{"Title": "Annual Water Quality Report 2020"})
	if m.Description != "Annual Water Quality Report 2020" {
		t.Errorf("no fallback to the PDF title: %q", m.Description)
	}
	m = finishInference(modelAnswer{ItemType: "report", Description: "Printed Title"}, docText{Pages: []string{"Printed Title"}}, map[string]string{"Title": "Other"})
	if m.Description != "Printed Title" {
		t.Errorf("the PDF title replaced the printed one: %q", m.Description)
	}
}

// The worker reads the kind of work for every new PDF the job does not type,
// unless an earlier read settled it; title, authors and version only when
// the job has neither title nor authors, or a placeholder title.
func TestWorkerInferenceGates(t *testing.T) {
	cases := []struct {
		name            string
		meta            Metadata
		wantWork, title bool
	}{
		{"dialog read failed", Metadata{WorkInference: db.WorkInferenceFailed}, true, true},
		{"dialog read settled it", Metadata{Description: "T", WorkInference: db.WorkInferenceOK, ItemType: "report"}, false, false},
		{"dialog read found no type", Metadata{Description: "T", WorkInference: db.WorkInferenceUnknown}, false, false},
		{"image-only PDF", Metadata{WorkInference: db.WorkInferenceNoText}, false, true},
		{"extension save with a title", Metadata{Description: "Tab title", IsResearchPaper: true}, true, false},
		{"extension save without a title", Metadata{IsResearchPaper: true}, true, true},
		{"URL import that named its title", Metadata{Description: "T", IsResearchPaper: true}, true, false},
		{"web capture", Metadata{WebCapture: true, ItemType: "webpage"}, false, false},
		{"re-embed", Metadata{Reembed: true}, false, false},
		{"attach to a typed reference", Metadata{AttachExisting: true, Description: "T"}, false, false},
		{"attach to a paper reference with no title", Metadata{AttachExisting: true, IsResearchPaper: true}, false, true},
		{"Zotero standalone PDF", Metadata{AttachExisting: true, InferTitle: true, Description: "file"}, true, true},
	}
	for _, c := range cases {
		if got := c.meta.needsWorkInference(); got != c.wantWork {
			t.Errorf("%s: needsWorkInference = %v, want %v", c.name, got, c.wantWork)
		}
		if got := c.meta.needsTitleInference(); got != c.title {
			t.Errorf("%s: needsTitleInference = %v, want %v", c.name, got, c.title)
		}
	}
}

func TestAdoptInference(t *testing.T) {
	m := Metadata{IsResearchPaper: true, SourceURL: "https://example.com/x.pdf"}
	m.AdoptInference(InferredMetadata{ItemType: "report", Genre: "Datasheet", Publisher: "ACME"}, nil, true)
	if m.WorkInference != db.WorkInferenceOK || m.ItemType != "report" || m.IsResearchPaper || m.Genre != "Datasheet" || m.AccessDate == "" {
		t.Errorf("typed read: %+v", m)
	}

	m = Metadata{IsResearchPaper: true}
	m.AdoptInference(InferredMetadata{}, errors.New("429"), true)
	if m.WorkInference != db.WorkInferenceFailed || m.ItemType != "" || !m.IsResearchPaper {
		t.Errorf("failed read: %+v", m)
	}

	m = Metadata{}
	m.AdoptInference(InferredMetadata{}, nil, false)
	if m.WorkInference != db.WorkInferenceNoText {
		t.Errorf("no text: %+v", m)
	}
	m = Metadata{IsResearchPaper: true}
	m.AdoptInference(InferredMetadata{Description: "x"}, nil, true)
	if m.WorkInference != db.WorkInferenceUnknown || !m.IsResearchPaper {
		t.Errorf("untyped read: %+v", m)
	}
}

func TestLastPageInPromptAndSignals(t *testing.T) {
	in := WorkInput{Text: "Cover\fImprint\fBody\f", LastPage: "Back cover\nISBN 978-0-262-03561-3\n\f", PageCount: 240}
	text := in.text()
	prompt := inferencePrompt(text, nil)
	if !strings.Contains(prompt, "--- Last page (page 240) ---\nBack cover") {
		t.Errorf("no last page in the prompt:\n%s", prompt)
	}
	if s := detectSignals(text); s.ISBN != "9780262035613" {
		t.Errorf("ISBN on the back cover not found: %+v", s)
	}
	long := WorkInput{Text: "Cover\f", LastPage: strings.Repeat("x", 3*lastPageChars)}
	if p := inferencePrompt(long.text(), nil); len(p) > firstPageChars+lastPageChars+100 {
		t.Errorf("last page over its budget: %d bytes", len(p))
	}
	if (WorkInput{LastPage: "Back cover"}).HasText() {
		t.Error("a PDF with text only on its last page counts as read")
	}
}

func TestKeepTypeFields(t *testing.T) {
	all := map[string]string{"venue": "The Book", "volume": "2", "pages": "45–67", "publisher-place": "Berlin",
		"edition": "2nd", "collection-title": "Series", "event-title": "FOSDEM", "event-place": "Brussels", "issue": "7"}
	clone := func() map[string]string {
		m := map[string]string{}
		for k, v := range all {
			m[k] = v
		}
		return m
	}

	book := InferredMetadata{ItemType: "book", Publisher: "Press", Number: "TR-1", Genre: "Monograph", Extra: clone()}
	book.normalize()
	if book.Number != "" || book.Genre != "" || book.Publisher != "Press" {
		t.Errorf("book: %+v", book)
	}
	if book.Extra["publisher-place"] != "Berlin" || book.Extra["edition"] != "2nd" || book.Extra["collection-title"] != "Series" {
		t.Errorf("book lost its facts: %v", book.Extra)
	}
	if _, ok := book.Extra["event-title"]; ok {
		t.Errorf("book kept a talk's event: %v", book.Extra)
	}

	talk := InferredMetadata{ItemType: "presentation", Publisher: "Acme", Extra: clone()}
	talk.normalize()
	if talk.Publisher != "" || talk.Extra["event-title"] != "FOSDEM" || talk.Extra["event-place"] != "Brussels" || len(talk.Extra) != 2 {
		t.Errorf("talk: %+v", talk)
	}

	news := InferredMetadata{ItemType: "newspaperArticle", Publisher: "The Northern Herald", Extra: map[string]string{"issue": "", "pages": "A1"}}
	news.normalize()
	if news.Extra["venue"] != "The Northern Herald" || news.Extra["pages"] != "A1" {
		t.Errorf("newspaper: %+v", news)
	}

	mag := InferredMetadata{ItemType: "magazineArticle", Number: "", Extra: map[string]string{"venue": "Spectrum", "issue": "3", "volume": "59"}}
	mag.normalize()
	if mag.Number != "3" || mag.Extra["volume"] != "59" {
		t.Errorf("magazine: %+v", mag)
	}

	untyped := InferredMetadata{Publisher: "X", Number: "N-1", Extra: clone()}
	untyped.normalize()
	if untyped.Extra != nil || untyped.Publisher != "X" || untyped.Number != "N-1" {
		t.Errorf("untyped: %+v", untyped)
	}
}

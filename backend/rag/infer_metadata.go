package rag

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	oteltrace "go.opentelemetry.io/otel/trace"

	"github.com/Jumpst3r/amberglow/backend/bibgen"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/llm"
	"github.com/Jumpst3r/amberglow/backend/parserexec"
	"github.com/Jumpst3r/amberglow/backend/tracing"
)

// InferredMetadata holds LLM-extracted document metadata from the leading
// pages of a PDF, checked against what the text itself shows (see
// applySignals).
type InferredMetadata struct {
	Description string
	Authors     string
	Version     string
	// IsResearchPaper says whether the paper indexes (DBLP, Crossref, the
	// citation sources) are asked about the document. It follows from
	// ItemType (see normalize); the model's own judgement only decides it for
	// a report or an untyped document.
	IsResearchPaper bool
	// ItemType is the kind of work, one of inferableItemTypes (Zotero's
	// vocabulary: "report", "standard", "book", …), or "" when unsure.
	ItemType string
	// Publisher is who issued the document: the publisher of a book, the
	// institution behind a report or thesis, the body behind a standard.
	Publisher string
	// Number is a report, standard or patent number ("RFC 9110", "TR-2021-04").
	Number string
	// Date is the publication date, ISO ("2021", "2021-04", "2021-04-08").
	Date string
	// Genre is a report's or thesis's own type ("Datasheet", "White paper",
	// "PhD thesis"), cited as CSL "genre".
	Genre string
	// ISBN is a book's ISBN, read off its pages and checksum-verified.
	ISBN string
	// Extra holds the other facts the Details tab asks a work of this type
	// for (db.WorkFieldsByType), keyed as there: "venue" (the magazine, the
	// newspaper, a chapter's book), "volume", "pages", and the work fields
	// "publisher-place", "edition", "collection-title", "event-title",
	// "event-place". Only those the type has are kept.
	Extra map[string]string
}

// CleanWorkExtra keeps, of facts sent back by a client (the upload dialog
// echoing what it was told), those an item type has, trimmed and within
// their length limits.
func CleanWorkExtra(itemType string, in map[string]string) map[string]string {
	m := InferredMetadata{ItemType: itemType, Extra: in}
	m.keepTypeFields()
	return m.Extra
}

// extraFieldKeys are the keys InferredMetadata.Extra may hold.
var extraFieldKeys = []string{"venue", "volume", "pages", "publisher-place", "edition", "collection-title", "event-title", "event-place"}

// WorkInput is what the extractor reads about a PDF.
type WorkInput struct {
	// Text is pdftotext's output for the leading pages, each page ended by a
	// form feed. Only the first InferencePages pages are used.
	Text string
	// Info is the PDF's document-information dictionary (parserexec.PDFInfo):
	// often empty or wrong ("Microsoft Word - draft3.docx"), so it is shown to
	// the model as a hint and used only where the pages say nothing.
	Info map[string]string
	// LastPage is the text of the last page, when the PDF has more pages than
	// Text covers (pdfinspect.WithLastPage): a book's back cover with its
	// ISBN, a report's imprint. PageCount is the PDF's page count, 0 when
	// unknown.
	LastPage  string
	PageCount int
}

// docText is the text the extractor reads: the leading pages, cleaned, and the
// last page when the PDF is longer than them.
type docText struct {
	Pages []string
	Last  string
	// LastNumber is the last page's number, 0 when unknown.
	LastNumber int
}

// text is the input's text as the extractor reads it.
func (in WorkInput) text() docText {
	t := docText{Pages: leadingPages(in.Text, InferencePages)}
	if last := strings.TrimSpace(sanitizeUTF8(strings.TrimRight(in.LastPage, "\f"))); last != "" {
		t.Last, t.LastNumber = last, in.PageCount
	}
	return t
}

// InferencePages is how many leading pages the extractor reads; callers that
// inspect a PDF for it ask for this many. A report's or
// standard's number, issuer and date are often on the page after the cover (a
// document-control page), a book's ISBN on its copyright page.
const InferencePages = 3

// Character budgets for the text sent to the model: the first page in full up
// to firstPageChars, then the following pages until inferenceChars in all.
const (
	firstPageChars = 6000
	inferenceChars = 9000
	// lastPageChars is the budget for the last page, on top of the rest: what
	// is wanted there (an ISBN, an imprint) is short.
	lastPageChars = 2000
)

// inferableItemTypes are the item types the extractor may answer with: those
// a PDF's leading pages can show. Web pages, software and recordings come from
// other routes.
var inferableItemTypes = []string{
	"journalArticle", "conferencePaper", "preprint", "thesis",
	"report", "standard", "presentation", "manuscript",
	"magazineArticle", "newspaperArticle", "patent",
	"book", "bookSection", "document",
}

// unknownItemType is the model's answer when the pages do not show what kind
// of work this is; it is read as no type.
const unknownItemType = "unknown"

// metadataResponseSchema is the JSON schema passed to the LLM as response_format.
var metadataResponseSchema = json.RawMessage(`{
  "type": "json_schema",
  "json_schema": {
    "name": "document_metadata",
    "strict": true,
    "schema": {
      "type": "object",
      "properties": {
        "item_type":   {"type": "string", "enum": ["` + strings.Join(append(append([]string{}, inferableItemTypes...), unknownItemType), `", "`) + `"]},
        "is_scholarly": {"type": "boolean"},
        "description": {"type": "string"},
        "authors":     {"type": "string"},
        "publisher":   {"type": "string"},
        "number":      {"type": "string"},
        "version":     {"type": "string"},
        "date":        {"type": "string"},
        "genre":       {"type": "string"},
        "container_title": {"type": "string"},
        "volume":      {"type": "string"},
        "issue":       {"type": "string"},
        "pages":       {"type": "string"},
        "place":       {"type": "string"},
        "edition":     {"type": "string"},
        "series":      {"type": "string"},
        "event_title": {"type": "string"},
        "event_place": {"type": "string"}
      },
      "required": ["item_type", "is_scholarly", "description", "authors", "publisher", "number", "version", "date", "genre",
                   "container_title", "volume", "issue", "pages", "place", "edition", "series", "event_title", "event_place"],
      "additionalProperties": false
    }
  }
}`)

// modelAnswer is the JSON the model answers with.
type modelAnswer struct {
	ItemType    string `json:"item_type"`
	IsScholarly bool   `json:"is_scholarly"`
	Description string `json:"description"`
	Authors     string `json:"authors"`
	Publisher   string `json:"publisher"`
	Number      string `json:"number"`
	Version     string `json:"version"`
	Date        string `json:"date"`
	Genre       string `json:"genre"`

	ContainerTitle string `json:"container_title"`
	Volume         string `json:"volume"`
	Issue          string `json:"issue"`
	Pages          string `json:"pages"`
	Place          string `json:"place"`
	Edition        string `json:"edition"`
	Series         string `json:"series"`
	EventTitle     string `json:"event_title"`
	EventPlace     string `json:"event_place"`
}

// metadataSystemPrompt instructs the model on which fields to pull out of the
// leading pages and how to normalise them.
const metadataSystemPrompt = `You are a bibliographic metadata extractor. You are given the text of the first pages of a PDF (page breaks are marked "--- Page N ---"), often its last page (marked "--- Last page ---": a back cover or imprint, which may carry an ISBN, a publisher or a date), and sometimes the properties stored in the PDF file. The document may be a research paper, thesis, technical report, white paper, datasheet, application note, manual, standard or specification, book or chapter, slide deck, patent, or press article.

Extract only what the pages show. Never guess, never invent: an empty string is always better than a made-up value. The PDF properties are often wrong or generic (a word-processor file name, "Administrator", a conversion date); use them only to confirm what the pages say, or for a title the pages do not print.

Fields:
- item_type: the kind of work.
  - journalArticle / conferencePaper: a research paper that names its journal or conference. preprint: a research paper that names neither (arXiv and the like).
  - thesis: a PhD, master's or bachelor's thesis or dissertation.
  - report: a technical report, working paper, white paper, datasheet, application note, user manual, or a company or government report.
  - standard: a standard or specification issued by a standards body (ISO, IEC, IEEE Std, IETF RFC, 3GPP, ETSI, ITU-T, W3C, NIST FIPS).
  - presentation: slides. manuscript: an unpublished draft that is not a research paper. magazineArticle / newspaperArticle: press articles. patent: a patent or patent application.
  - book: a whole book (with a publisher, often an ISBN). bookSection: a chapter in an edited book.
  - document: none of these fits.
  - unknown: the pages do not show what it is (for instance the text is only a table or a fragment).
- is_scholarly: true when the document is scholarly research: a research paper, a thesis, or a university or research-lab technical report written like a paper (abstract, method, results, references). False for datasheets, manuals, white papers, standards, company reports, slides and press articles.
- description: the document's title as printed, with its subtitle after a colon. If no title is printed, a one-line description of the subject.
- authors: comma-separated names of the people who wrote it, as printed. Names only: never affiliations, universities, companies, e-mail addresses or footnote markers (for "Jane Doe, MIT; John Roe, Google" return "Jane Doe, John Roe"). When no person is named but an organisation clearly authored it (a company datasheet, a working group), give that organisation. Empty string when the pages name no one.
- publisher: who issued or published it: a book's publisher, the institution or company behind a report, the university awarding a thesis, the body issuing a standard, the magazine or newspaper of a press article. Empty for research papers, and empty when the pages do not say.
- number: the report, standard, RFC or patent number exactly as printed ("RFC 9110", "TR-2021-04", "TS 23.501", "ISO/IEC 27001:2022", "US 10,123,456 B2"). Empty if none. Never a version, a date, a DOI or an ISBN.
- version: the revision of the document itself ("v2.3", "Rev B", "Issue 4", "Draft 3", "Release 17"). Empty if none. Never a date: dates go in date.
- date: when this version was published, as precisely as the pages give it, in ISO form: "2021", "2021-04" or "2021-04-08". Empty if none. Not a copyright year of a template, not a date cited in the text.
- genre: for a report or thesis, its own type as the document calls it, in a few words ("Technical report", "White paper", "Datasheet", "Application note", "User manual", "PhD thesis", "Master's thesis"). Empty for everything else.

These fields only apply to some kinds; leave them empty otherwise, and whenever the pages do not print them:
- container_title: what the document is part of: the magazine or newspaper of a press article, the book a chapter is in, the encyclopedia of an entry. Never a research paper's journal or conference.
- volume, issue, pages: of a press article or chapter, as printed ("12", "3", "45–67").
- place: the city of publication: a book's publisher's city, a report's or thesis's place of issue ("Cambridge, MA").
- edition: a book's edition ("2nd", "Third edition" → "3rd").
- series: the series a book or report belongs to ("Lecture Notes in Physics", "Springer Briefs").
- event_title, event_place: for slides or a talk, the conference or meeting it was given at, and its city.

Examples (abridged):
- "Network Working Group ... Request for Comments: 9110 ... Category: Standards Track ... June 2022 ... HTTP Semantics ... R. Fielding, Ed." → item_type standard, publisher "IETF", number "RFC 9110", date "2022-06", authors "R. Fielding", is_scholarly false.
- "STM32F405xx ... Datasheet - production data ... DS8626 Rev 9 ... September 2020 ... www.st.com" → item_type report, genre "Datasheet", publisher "STMicroelectronics", authors "STMicroelectronics", number "DS8626", version "Rev 9", date "2020-09", is_scholarly false.
- "arXiv:2301.01234v2 [cs.LG] ... Scaling Laws for X ... Jane Doe, John Roe ... Abstract" with no journal or conference named → item_type preprint, is_scholarly true, publisher "".
- "A thesis submitted for the degree of Doctor of Philosophy ... University of Cambridge ... 2019" → item_type thesis, genre "PhD thesis", publisher "University of Cambridge", is_scholarly true.

Respond ONLY with a JSON object matching the provided schema. Normalize capitalization of titles and names (no ALL CAPS).`

// metadataExtractionModel is the light/heavy model choice for the extraction
// call. Metadata quality gates the whole library view, so it gets the heavy
// model.
const metadataExtractionModel = "heavy"

// metadataRetries is how many more times a rate-limited or failed extraction
// call is made (llm.WithRetries), within the caller's deadline.
const metadataRetries = 3

// InferDocumentMetadata calls the LLM to extract metadata from pdftotext
// output for a PDF's leading pages (see InferWork).
func InferDocumentMetadata(ctx context.Context, pagesText string) (InferredMetadata, error) {
	return InferWork(ctx, WorkInput{Text: pagesText})
}

// HasText reports whether the leading pages hold any text to read: false for
// an image-only PDF.
func (in WorkInput) HasText() bool {
	return inferencePrompt(docText{Pages: leadingPages(in.Text, InferencePages)}, nil) != ""
}

// WorkInputFromInspection is the extractor's input from a PDF inspection
// (pdfinspect.Result's Text, Info, LastPage and PageCount).
func WorkInputFromInspection(text string, info map[string]string, lastPage string, pageCount int) WorkInput {
	return WorkInput{Text: text, Info: info, LastPage: lastPage, PageCount: pageCount}
}

// WorkInputFromFile reads what the extractor needs from a PDF on disk: the
// text of its leading pages and of its last page, and its document
// information.
func WorkInputFromFile(ctx context.Context, path string) (WorkInput, error) {
	raw, err := runPdftotext(path, "-f", "1", "-l", fmt.Sprint(InferencePages))
	if err != nil {
		return WorkInput{}, err
	}
	infoCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	pages, info := parserexec.PDFInfo(infoCtx, path)
	in := WorkInput{Text: raw, Info: info, PageCount: pages}
	if pages > InferencePages {
		// Best effort: the leading pages are what the read depends on.
		if last, err := runPdftotext(path, "-f", fmt.Sprint(pages), "-l", fmt.Sprint(pages)); err == nil {
			in.LastPage = last
		}
	}
	return in, nil
}

// InferWork calls the LLM to extract metadata from a PDF's leading pages, then
// checks the answer against the patterns the text shows (an RFC header, an
// ISBN, an arXiv stamp) and normalises it. It creates a root trace named
// "metadata-extraction". Returns empty fields (not an error) when there is no
// text to read; an error means the model could not be asked, and the caller
// should treat the document as not yet read.
func InferWork(ctx context.Context, in WorkInput) (InferredMetadata, error) {
	tracer := tracing.Tracer()
	ctx, span := tracer.Start(ctx, "metadata-extraction",
		oteltrace.WithAttributes(
			attribute.String("gen_ai.operation.name", "chat"),
			attribute.String("gen_ai.system", "azure_openai"),
			attribute.String("pipeline.step", "metadata_inference"),
		),
	)
	defer func() {
		span.End()
		tracing.ForceFlush()
	}()

	text := in.text()
	prompt := inferencePrompt(text, in.Info)
	if prompt == "" {
		span.SetStatus(codes.Ok, "empty page text")
		return InferredMetadata{}, nil
	}

	messages := []llm.Message{
		{Role: "system", Content: metadataSystemPrompt},
		{Role: "user", Content: prompt},
	}
	span.SetAttributes(tracing.LLMContentAttr(ctx, "gen_ai.prompt", formatMetadataMessages(messages)))

	var ans modelAnswer
	var err error
	// A malformed answer is asked for once more; transport failures are
	// retried inside the llm call itself.
	for attempt := 0; attempt < 2; attempt++ {
		var content string
		content, _, err = llm.ChatCompletionWithModel(ctx, messages, metadataExtractionModel,
			llm.WithResponseFormat(metadataResponseSchema),
			llm.WithRetries(metadataRetries),
		)
		if err != nil {
			if errors.Is(err, llm.ErrTruncated) && ctx.Err() == nil {
				continue
			}
			span.SetStatus(codes.Error, err.Error())
			return InferredMetadata{}, fmt.Errorf("llm inference: %w", err)
		}
		span.SetAttributes(tracing.LLMContentAttr(ctx, "gen_ai.completion", content))
		if err = json.Unmarshal([]byte(content), &ans); err == nil {
			break
		}
		err = fmt.Errorf("parse llm response: %w", err)
	}
	if err != nil {
		span.SetStatus(codes.Error, err.Error())
		return InferredMetadata{}, err
	}

	meta := finishInference(ans, text, in.Info)
	span.SetAttributes(
		attribute.String("metadata.item_type", meta.ItemType),
		attribute.Bool("metadata.is_research_paper", meta.IsResearchPaper),
	)
	span.SetStatus(codes.Ok, "")
	return meta, nil
}

// finishInference turns the model's answer into the metadata stored: checked
// against the pages' own identifiers, the PDF's title where the pages gave
// none, and normalised.
func finishInference(ans modelAnswer, text docText, info map[string]string) InferredMetadata {
	meta := ans.toMetadata()
	meta.applySignals(detectSignals(text))
	meta.applyInfo(info)
	meta.normalize()
	return meta
}

// toMetadata reads the model's answer, before any checks.
func (a modelAnswer) toMetadata() InferredMetadata {
	t := strings.TrimSpace(a.ItemType)
	if t == unknownItemType {
		t = ""
	}
	return InferredMetadata{
		Description:     a.Description,
		Authors:         a.Authors,
		Version:         a.Version,
		IsResearchPaper: a.IsScholarly,
		ItemType:        t,
		Publisher:       a.Publisher,
		Number:          a.Number,
		Date:            a.Date,
		Genre:           a.Genre,
		Extra: map[string]string{
			"venue":            a.ContainerTitle,
			"volume":           a.Volume,
			"pages":            a.Pages,
			"publisher-place":  a.Place,
			"edition":          a.Edition,
			"collection-title": a.Series,
			"event-title":      a.EventTitle,
			"event-place":      a.EventPlace,
			"issue":            a.Issue,
		},
	}
}

// leadingPages splits pdftotext output into its first n pages, each cleaned
// of invalid UTF-8 and trimmed. Trailing empty pages are dropped.
func leadingPages(raw string, n int) []string {
	parts := strings.SplitN(raw, "\f", n+1)
	if len(parts) > n {
		parts = parts[:n]
	}
	pages := make([]string, 0, len(parts))
	for _, p := range parts {
		pages = append(pages, strings.TrimSpace(sanitizeUTF8(p)))
	}
	for len(pages) > 0 && pages[len(pages)-1] == "" {
		pages = pages[:len(pages)-1]
	}
	return pages
}

// inferencePrompt is the user message: the PDF's properties, when it has
// useful ones, then its leading pages within the character budget, then its
// last page. "" when the leading pages hold no text at all.
func inferencePrompt(text docText, info map[string]string) string {
	hasText := false
	for _, p := range text.Pages {
		if countNonWhitespace(p) > 0 {
			hasText = true
			break
		}
	}
	if !hasText {
		return ""
	}
	var b strings.Builder
	if props := infoHints(info); props != "" {
		b.WriteString("PDF properties (unreliable):\n")
		b.WriteString(props)
		b.WriteString("\n")
	}
	budget := inferenceChars
	for i, p := range text.Pages {
		limit := budget
		if i == 0 {
			limit = min(limit, firstPageChars)
		}
		if limit <= 0 {
			break
		}
		p = clipRunes(p, limit)
		budget -= len(p)
		fmt.Fprintf(&b, "--- Page %d ---\n%s\n", i+1, p)
	}
	if text.Last != "" {
		if text.LastNumber > 0 {
			fmt.Fprintf(&b, "--- Last page (page %d) ---\n%s\n", text.LastNumber, clipRunes(text.Last, lastPageChars))
		} else {
			fmt.Fprintf(&b, "--- Last page ---\n%s\n", clipRunes(text.Last, lastPageChars))
		}
	}
	return b.String()
}

// clipRunes cuts s to at most n bytes without splitting a character.
func clipRunes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

// infoHints lists the PDF properties worth showing the model, one per line.
func infoHints(info map[string]string) string {
	var lines []string
	if t := usefulInfoTitle(info["Title"]); t != "" {
		lines = append(lines, "Title: "+t)
	}
	if a := usefulInfoAuthor(info["Author"]); a != "" {
		lines = append(lines, "Author: "+a)
	}
	if s := strings.TrimSpace(info["Subject"]); s != "" && len(s) < 300 && !looksLikeJunkInfo(s) {
		lines = append(lines, "Subject: "+s)
	}
	if d := strings.TrimSpace(info["CreationDate"]); d != "" {
		lines = append(lines, "Created: "+d)
	}
	return strings.Join(lines, "\n")
}

// junkInfoFragments mark a PDF property as left by the software that made
// the file rather than set by its author; junkInfoValues are whole values
// that say nothing (account names, placeholders).
var (
	junkInfoFragments = []string{
		"microsoft word", "microsoft powerpoint", ".doc", ".pdf", ".tex", ".dvi", ".ppt", ".indd",
		"untitled", "powerpoint presentation",
	}
	junkInfoValues = map[string]bool{
		"administrator": true, "admin": true, "unknown": true, "user": true, "owner": true,
		"author": true, "default": true, "template": true, "slide 1": true, "layout 1": true,
		"title": true, "document": true, "none": true, "anonymous": true, "unspecified": true,
		"n/a": true, "subject": true,
	}
)

func looksLikeJunkInfo(v string) bool {
	l := strings.ToLower(strings.TrimSpace(v))
	if len(l) < 4 || junkInfoValues[l] {
		return true
	}
	for _, j := range junkInfoFragments {
		if strings.Contains(l, j) {
			return true
		}
	}
	// Nothing but digits, punctuation and spaces: an id, not a title.
	return !strings.ContainsFunc(l, func(r rune) bool { return r >= 'a' && r <= 'z' || r > 127 })
}

// usefulInfoTitle is the PDF's Title property, or "" when it is a file name or
// a placeholder.
func usefulInfoTitle(t string) string {
	t = strings.TrimSpace(t)
	if looksLikeJunkInfo(t) || len(t) > 300 {
		return ""
	}
	return t
}

// usefulInfoAuthor is the PDF's Author property, or "" when it is an account
// name or a placeholder.
func usefulInfoAuthor(a string) string {
	a = strings.TrimSpace(a)
	if looksLikeJunkInfo(a) || len(a) > 300 {
		return ""
	}
	return a
}

// applyInfo falls back on the PDF's own Title for a document whose pages gave
// the model no title.
func (m *InferredMetadata) applyInfo(info map[string]string) {
	if strings.TrimSpace(m.Description) == "" {
		m.Description = usefulInfoTitle(info["Title"])
	}
}

// normalize keeps the answer self-consistent: a type the library does not
// know is dropped, the paper types are research papers, and the types no
// index holds (a book, a standard, slides, …) are not. A report may be either
// (an academic technical report is in DBLP; a datasheet is not), so the
// model's own call stands for it, as it does for an untyped document. Dates
// are made ISO and implausible ones dropped; a number that is not one is
// dropped.
func (m *InferredMetadata) normalize() {
	m.Description = strings.TrimSpace(m.Description)
	m.Authors = strings.TrimSpace(m.Authors)
	m.Version = strings.TrimSpace(m.Version)
	m.ItemType = strings.TrimSpace(m.ItemType)
	m.Publisher = strings.TrimSpace(m.Publisher)
	m.Number = strings.TrimSpace(m.Number)
	m.Genre = strings.TrimSpace(m.Genre)
	m.Date = normalizeInferredDate(m.Date)

	if utf8.RuneCountInString(m.Number) > 100 || (m.Number != "" && strings.EqualFold(m.Number, m.Description)) {
		m.Number = ""
	}
	if utf8.RuneCountInString(m.Genre) > 100 {
		m.Genre = ""
	}
	// A version that is only the date says nothing the date does not.
	if m.Version != "" && normalizeInferredDate(m.Version) != "" && normalizeInferredDate(m.Version) == m.Date {
		m.Version = ""
	}

	if !db.KnownItemType(m.ItemType) {
		m.ItemType = ""
	}
	// A generic "document" on what the model took for a paper says nothing
	// a missing type would not.
	if m.ItemType == "document" && m.IsResearchPaper {
		m.ItemType = ""
	}
	switch {
	case m.ItemType == "" || m.ItemType == "report":
		// The model's own call stands.
	case db.IsPaperItemType(m.ItemType):
		m.IsResearchPaper = true
	default:
		m.IsResearchPaper = false
	}
	m.keepTypeFields()
	// An ISBN is a book's (or a thesis's or report's published as one).
	switch m.ItemType {
	case "book", "bookSection", "thesis", "report":
	default:
		m.ISBN = ""
	}
}

// keepTypeFields keeps the facts the Details tab asks this type of work for
// (db.WorkFieldsByType) and drops the rest: a book has no report number, a
// talk no publisher. A press article's issue is its number, and the
// newspaper the model named as its publisher is its venue. An untyped answer
// keeps its publisher and number, as before types were read, and nothing
// else.
func (m *InferredMetadata) keepTypeFields() {
	issue := strings.TrimSpace(m.Extra["issue"])
	extra := map[string]string{}
	if m.ItemType == "magazineArticle" || m.ItemType == "newspaperArticle" {
		if issue != "" {
			m.Number = issue
		}
		if strings.TrimSpace(m.Extra["venue"]) == "" && m.Publisher != "" {
			m.Extra["venue"] = m.Publisher
		}
	}
	if m.ItemType == "" {
		m.Genre = ""
		m.Extra = nil
		return
	}
	has := func(f string) bool { return db.TypeHasField(m.ItemType, f) }
	if !has("publisher") {
		m.Publisher = ""
	}
	if !has("number") {
		m.Number = ""
	}
	if !has("genre") {
		m.Genre = ""
	}
	for _, k := range extraFieldKeys {
		v := strings.TrimSpace(m.Extra[k])
		if v == "" || !has(k) || utf8.RuneCountInString(v) > 300 {
			continue
		}
		if max, ok := db.WorkFieldKeys[k]; ok && utf8.RuneCountInString(v) > max {
			continue
		}
		extra[k] = v
	}
	if len(extra) == 0 {
		extra = nil
	}
	m.Extra = extra
}

// normalizeInferredDate returns a date as ISO, or "" when it is not one or is
// implausible for a publication (before 1800, or more than a year ahead).
func normalizeInferredDate(s string) string {
	d := bibgen.ParseDate(strings.TrimSpace(s))
	if d.Year < 1800 || d.Year > time.Now().Year()+1 {
		return ""
	}
	return d.ISO()
}

// formatMetadataMessages formats messages as "[role] content" for gen_ai.prompt tracing.
func formatMetadataMessages(messages []llm.Message) string {
	parts := make([]string, 0, len(messages))
	for _, m := range messages {
		parts = append(parts, fmt.Sprintf("[%s] %s", m.Role, m.Content))
	}
	return strings.Join(parts, "\n")
}

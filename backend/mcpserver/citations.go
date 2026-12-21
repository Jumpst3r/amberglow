package mcpserver

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/Jumpst3r/amberglow/backend/conversation"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/rag"
)

// maxCitationProblems caps how many problems one rejection lists. An answer
// with fifty broken citations needs rewriting, not a fifty-line report.
const maxCitationProblems = 15

// docChunk is one indexed passage of a document: its text and the page it
// starts on.
type docChunk struct {
	text           string
	page           int
	sectionHeading string
}

// docChunksFetcher returns a document's chunks as the caller is allowed to
// read them, or none when the document does not exist or is out of reach. A
// variable so tests can substitute a fixed corpus for Qdrant.
var docChunksFetcher = func(ctx context.Context, callerEmail, docID string) ([]docChunk, error) {
	searchUserID, _, err := conversation.ResolveSearchScope(callerEmail, docID, "")
	if err != nil {
		return nil, nil // access denied reads as "not a document you have"
	}
	chunks, err := rag.FetchDocChunks(ctx, searchUserID, docID)
	if err != nil {
		return nil, err
	}
	out := make([]docChunk, 0, len(chunks))
	for _, c := range chunks {
		out = append(out, docChunk{text: c.Text, page: c.Page, sectionHeading: c.SectionHeading})
	}
	return out, nil
}

// docMeta is what an answer page shows about a source's document.
type docMeta struct {
	fileName, description, authors, version string
	pageCount                               int
}

// docMetaFetcher reads a document's display metadata from the library, or
// nil when there is no such document (or it is in the trash). A variable so
// tests need no database.
var docMetaFetcher = func(docID string) (*docMeta, error) {
	d, err := db.GetDocument(docID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if d.DeletedAt != nil {
		return nil, nil
	}
	return &docMeta{fileName: d.FileName, description: d.Description, authors: d.Authors, version: d.Version, pageCount: d.PageCount}, nil
}

// citation is one [^N|quote] marker, or one entry of a part's references.
type citation struct {
	sourceIndex int // 1-based
	quote       string
	where       string // how to point the agent at it in a problem report
}

// collectCitations pulls every citation out of an answer in either format.
func collectCitations(markdown string, parts []mcpAnswerPart) []citation {
	var out []citation
	for i, m := range conversation.CitationRe.FindAllStringSubmatch(markdown, -1) {
		var n int
		fmt.Sscanf(m[1], "%d", &n)
		out = append(out, citation{sourceIndex: n, quote: m[2], where: fmt.Sprintf("citation #%d [^%s|…]", i+1, m[1])})
	}
	for pi, p := range parts {
		for ri, r := range p.References {
			out = append(out, citation{sourceIndex: r.SourceIndex, quote: r.Quote, where: fmt.Sprintf("parts[%d].references[%d]", pi, ri)})
		}
		// A {cite:N} marker indexes this part's references, 0-based.
		for _, n := range citeMarkerIndices(p.Markdown) {
			if n < 0 || n >= len(p.References) {
				out = append(out, citation{sourceIndex: -1, where: fmt.Sprintf("parts[%d] marker {cite:%d} (the part has %d reference(s))", pi, n, len(p.References))})
			}
		}
	}
	return out
}

func citeMarkerIndices(markdown string) []int {
	var out []int
	for rest := markdown; ; {
		start := strings.Index(rest, "{cite:")
		if start < 0 {
			return out
		}
		rest = rest[start+len("{cite:"):]
		end := strings.IndexByte(rest, '}')
		if end < 0 {
			return out
		}
		var n int
		if _, err := fmt.Sscanf(rest[:end], "%d", &n); err == nil {
			out = append(out, n)
		}
		rest = rest[end+1:]
	}
}

// validateAnswer checks an answer before it is saved as a page the user will
// read as cited: every source must be text that really is in a document the
// caller can read, and every citation must point at a source that contains
// its quote. It returns the problems found, empty when the answer is sound.
//
// Sources come back from the agent, so without the first check a page could
// "cite" text that was never in the library; without the second, a quote the
// model paraphrased would render as a citation that highlights nothing.
//
// What the page shows about each source (file name, title, authors, version,
// page, section) is then taken from the library, not from the caller: the
// sources are rewritten in place once they have checked out.
func validateAnswer(ctx context.Context, callerEmail string, sources []mcpSource, markdown string, parts []mcpAnswerPart) ([]string, error) {
	var problems []string
	add := func(format string, a ...any) {
		problems = append(problems, fmt.Sprintf(format, a...))
	}

	// 1. Sources are genuine.
	if len(sources) == 0 {
		add("the answer has no sources; pass the sources from query_rag unchanged")
	}
	docChunks := map[string][]docChunk{}
	docFolded := map[string]string{}
	docMetas := map[string]*docMeta{}
	for i, s := range sources {
		n := i + 1
		if strings.TrimSpace(s.DocID) == "" {
			add("[Source %d] has no doc_id; pass the sources from query_rag unchanged", n)
			continue
		}
		folded, seen := docFolded[s.DocID]
		if !seen {
			chunks, err := docChunksFetcher(ctx, callerEmail, s.DocID)
			if err != nil {
				return nil, err
			}
			var meta *docMeta
			if len(chunks) > 0 {
				if meta, err = docMetaFetcher(s.DocID); err != nil {
					return nil, err
				}
			}
			var b strings.Builder
			for _, c := range chunks {
				b.WriteString(c.text)
				b.WriteByte('\n')
			}
			folded = conversation.FoldForMatch(b.String())
			docChunks[s.DocID] = chunks
			docFolded[s.DocID] = folded
			docMetas[s.DocID] = meta
		}
		meta := docMetas[s.DocID]
		if strings.TrimSpace(folded) == "" || meta == nil {
			add("[Source %d] names doc_id %s, which is not a document in your library", n, s.DocID)
			continue
		}
		if !sourceTextInDocument(s.Text, folded) {
			add("[Source %d] text does not appear in document %s; pass the sources from query_rag unchanged", n, s.DocID)
			continue
		}
		sources[i] = withLibraryMetadata(s, meta, docChunks[s.DocID])
	}

	// 2. Citations point at sources that contain their quotes.
	cites := collectCitations(markdown, parts)
	if len(cites) == 0 {
		add("the answer cites nothing; ground its claims with [^N|verbatim quote] markers")
	}
	for _, c := range cites {
		if c.sourceIndex == -1 { // malformed {cite:N} marker, already described
			add("%s points at no reference", c.where)
			continue
		}
		if c.sourceIndex < 1 || c.sourceIndex > len(sources) {
			add("%s cites [Source %d], but only %d source(s) were passed", c.where, c.sourceIndex, len(sources))
			continue
		}
		if conversation.HasEllipsis(c.quote) {
			add("%s abridges its quote with an ellipsis; quote one contiguous fragment instead", c.where)
			continue
		}
		if strings.TrimSpace(c.quote) == "" {
			add("%s has an empty quote", c.where)
			continue
		}
		if !conversation.QuoteFoundIn(c.quote, sources[c.sourceIndex-1].Text) {
			add("%s: %q is not in [Source %d]; copy the quote exactly from that source, or cite the source that contains it", c.where, truncateQuote(c.quote, 80), c.sourceIndex)
		}
	}
	if len(problems) > maxCitationProblems {
		extra := len(problems) - maxCitationProblems
		problems = append(problems[:maxCitationProblems], fmt.Sprintf("…and %d more", extra))
	}
	return problems, nil
}

// withLibraryMetadata replaces what the caller said about a source's document
// with what the library holds. The page and section come from a chunk the
// source's text is in: the caller's are kept only when one such chunk has
// them, so a stitched source keeps the page it was retrieved on.
func withLibraryMetadata(s mcpSource, meta *docMeta, chunks []docChunk) mcpSource {
	s.FileName = meta.fileName
	s.Description = meta.description
	s.Authors = meta.authors
	s.Version = meta.version

	var matching []docChunk
	for _, para := range evidenceParagraphs(s.Text) {
		for _, c := range chunks {
			if strings.Contains(conversation.FoldForMatch(c.text), para) {
				matching = append(matching, c)
			}
		}
	}
	pageOK, headingOK := false, false
	for _, c := range matching {
		pageOK = pageOK || c.page == s.Page
		headingOK = headingOK || c.sectionHeading == s.SectionHeading
	}
	if len(matching) > 0 {
		if !pageOK {
			s.Page = matching[0].page
		}
		if !headingOK {
			s.SectionHeading = matching[0].sectionHeading
		}
	} else {
		// No one chunk holds the text (it spans a chunk boundary): keep the
		// page only if the document has it, and drop the heading.
		if s.Page < 1 || (meta.pageCount > 0 && s.Page > meta.pageCount) {
			s.Page = 1
		}
		s.SectionHeading = ""
	}
	return s
}

// evidenceParagraphs is the folded text of a source's paragraphs long enough
// to prove where it came from, or the whole folded text for a short source.
func evidenceParagraphs(text string) []string {
	var out []string
	for _, para := range strings.Split(text, "\n") {
		if f := conversation.FoldForMatch(para); len(f) >= conversation.MinEvidenceLen {
			out = append(out, f)
		}
	}
	if len(out) == 0 {
		if f := conversation.FoldForMatch(text); f != "" {
			out = append(out, f)
		}
	}
	return out
}

// sourceTextInDocument reports whether a source's text comes from the
// document. A source can be a chunk stitched to its neighbours, and adjacent
// chunks overlap, so the text is checked paragraph by paragraph rather than
// as one string; paragraphs too short to prove provenance are skipped, but at
// least one must match.
func sourceTextInDocument(text, docFolded string) bool {
	matched := false
	for _, para := range strings.Split(text, "\n") {
		f := conversation.FoldForMatch(para)
		if len(f) < conversation.MinEvidenceLen {
			continue
		}
		if !strings.Contains(docFolded, f) {
			return false
		}
		matched = true
	}
	if !matched {
		// A very short source: compare it whole.
		f := conversation.FoldForMatch(text)
		return f != "" && strings.Contains(docFolded, f)
	}
	return true
}

func truncateQuote(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// ── raw HTML ────────────────────────────────────────────────────────────

var (
	htmlCommentRe = regexp.MustCompile(`(?s)<!--.*?-->`)
	// A tag: a name right after "<" or "</", then attributes up to ">". An
	// autolink (<https://…>) has ":" after its name and is left alone, as is
	// "a < b", which has no name.
	htmlTagRe = regexp.MustCompile(`</?[A-Za-z][A-Za-z0-9-]*(?:[\s/][^<>]*)?>`)
)

// stripRawHTML removes HTML tags and comments from answer markdown outside
// code. An answer page renders markdown, not HTML; HTML in it would only be
// a way to make the page show something the answer did not say.
func stripRawHTML(md string) string {
	var out, prose strings.Builder
	flush := func() {
		out.WriteString(stripTagsOutsideCodeSpans(prose.String()))
		prose.Reset()
	}
	fence := ""
	for _, line := range strings.SplitAfter(md, "\n") {
		trimmed := strings.TrimLeft(line, " ")
		indented := len(line)-len(trimmed) > 3
		if fence != "" {
			out.WriteString(line)
			if !indented && closesFence(trimmed, fence) {
				fence = ""
			}
			continue
		}
		if f := fenceOpener(trimmed); f != "" && !indented {
			flush()
			fence = f
			out.WriteString(line)
			continue
		}
		prose.WriteString(line)
	}
	flush()
	return out.String()
}

func fenceOpener(line string) string {
	for _, ch := range []byte{'`', '~'} {
		n := 0
		for n < len(line) && line[n] == ch {
			n++
		}
		if n >= 3 && !(ch == '`' && strings.ContainsRune(line[n:], '`')) {
			return line[:n]
		}
	}
	return ""
}

func closesFence(line, fence string) bool {
	n := 0
	for n < len(line) && line[n] == fence[0] {
		n++
	}
	return n >= len(fence) && strings.TrimSpace(line[n:]) == ""
}

// stripTagsOutsideCodeSpans strips tags from prose, leaving `code spans` as
// they are.
func stripTagsOutsideCodeSpans(s string) string {
	var out strings.Builder
	strip := func(t string) string {
		return htmlTagRe.ReplaceAllString(htmlCommentRe.ReplaceAllString(t, ""), "")
	}
	for {
		start := strings.IndexByte(s, '`')
		if start < 0 {
			out.WriteString(strip(s))
			return out.String()
		}
		n := start
		for n < len(s) && s[n] == '`' {
			n++
		}
		run := s[start:n]
		end := closingBacktickRun(s[n:], len(run))
		if end < 0 {
			// No closing run: the backticks are literal text.
			out.WriteString(strip(s[:n]))
			s = s[n:]
			continue
		}
		out.WriteString(strip(s[:start]))
		out.WriteString(s[start : n+end+len(run)])
		s = s[n+end+len(run):]
	}
}

// closingBacktickRun is the offset of the next run of exactly n backticks.
func closingBacktickRun(s string, n int) int {
	for i := 0; i < len(s); {
		if s[i] != '`' {
			i++
			continue
		}
		j := i
		for j < len(s) && s[j] == '`' {
			j++
		}
		if j-i == n {
			return i
		}
		i = j
	}
	return -1
}

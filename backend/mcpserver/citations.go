package mcpserver

import (
	"context"
	"fmt"
	"strings"

	"github.com/Jumpst3r/amberglow/backend/conversation"
	"github.com/Jumpst3r/amberglow/backend/rag"
)

// maxCitationProblems caps how many problems one rejection lists. An answer
// with fifty broken citations needs rewriting, not a fifty-line report.
const maxCitationProblems = 15

// docTextFetcher returns a document's full text as the caller is allowed to
// read it, or "" when the document does not exist or is out of reach. A
// variable so tests can substitute a fixed corpus for Qdrant.
var docTextFetcher = func(ctx context.Context, callerEmail, docID string) (string, error) {
	searchUserID, _, err := conversation.ResolveSearchScope(callerEmail, docID, "")
	if err != nil {
		return "", nil // access denied reads as "not a document you have"
	}
	chunks, err := rag.FetchDocChunks(ctx, searchUserID, docID)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, c := range chunks {
		b.WriteString(c.Text)
		b.WriteByte('\n')
	}
	return b.String(), nil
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
func validateAnswer(ctx context.Context, callerEmail string, sources []mcpSource, markdown string, parts []mcpAnswerPart) ([]string, error) {
	var problems []string
	add := func(format string, a ...any) {
		problems = append(problems, fmt.Sprintf(format, a...))
	}

	// 1. Sources are genuine.
	docText := map[string]string{}
	docFolded := map[string]string{}
	for i, s := range sources {
		n := i + 1
		if strings.TrimSpace(s.DocID) == "" {
			add("[Source %d] has no doc_id; pass the sources from query_rag unchanged", n)
			continue
		}
		folded, seen := docFolded[s.DocID]
		if !seen {
			text, err := docTextFetcher(ctx, callerEmail, s.DocID)
			if err != nil {
				return nil, err
			}
			docText[s.DocID] = text
			folded = conversation.FoldForMatch(text)
			docFolded[s.DocID] = folded
		}
		if docText[s.DocID] == "" {
			add("[Source %d] names doc_id %s, which is not a document in your library", n, s.DocID)
			continue
		}
		if !sourceTextInDocument(s.Text, folded) {
			add("[Source %d] text does not appear in document %s; pass the sources from query_rag unchanged", n, s.DocID)
		}
	}

	// 2. Citations point at sources that contain their quotes.
	cites := collectCitations(markdown, parts)
	if len(cites) == 0 && len(sources) > 0 {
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

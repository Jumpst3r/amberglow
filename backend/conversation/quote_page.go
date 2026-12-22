package conversation

import "github.com/Jumpst3r/amberglow/backend/rag"

// quotePage returns the page a verified quote is printed on, for a reference
// citing source s.
//
// A chunk never spans pages (the chunker merges paragraphs of one page only),
// so a quote found in the cited passage itself is on the passage's page. But
// verification also accepts a quote copied from the passage's neighbouring
// chunk ([context before] / [context after] in the prompt), and that chunk
// may be on the page before or after. The reference then names the
// neighbour's page, so the reference list, the citation's preview and the
// PDF jump all point where the words are rather than where the retrieved
// passage starts. Anything else (a quote only the joined window holds) keeps
// the passage's page.
//
// It returns 0 for a paper outside the library, which has no pages.
func quotePage(quote string, s Source, neighbors map[string]*rag.NeighborChunk) int {
	if s.External {
		return 0
	}
	if QuoteFoundIn(quote, s.Text) || neighbors == nil || s.ChunkIndex < 0 {
		return s.Page
	}
	before := neighbors[neighborKey(s.DocID, s.ChunkIndex-1)]
	after := neighbors[neighborKey(s.DocID, s.ChunkIndex+1)]
	switch {
	case before != nil && before.Page > 0 && QuoteFoundIn(quote, before.Text):
		return before.Page
	case after != nil && after.Page > 0 && QuoteFoundIn(quote, after.Text):
		return after.Page
	}
	return s.Page
}

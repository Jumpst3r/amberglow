package conversation

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/rag"
)

// A quote is shown at the page it is printed on. A passage is one page, but
// a quote copied from the chunk next to it (which verification accepts) can
// be on the page before or after, and the reference must name that page.
func TestVerifyCitationsSetsQuotePage(t *testing.T) {
	passage := "The scheduler assigns each task to the least loaded worker in its rack."
	before := "Workers report their queue length to the coordinator every second."
	after := "A task that waits longer than its deadline is moved to another rack."
	sources := []Source{
		{DocID: "paper", ChunkIndex: 8, Text: passage, Page: 5},
		{DocID: "outside", Text: "An abstract about rack-aware schedulers.", External: true},
	}
	neighbors := map[string]*rag.NeighborChunk{
		neighborKey("paper", 7): {DocID: "paper", ChunkIndex: 7, Page: 4, Text: before},
		neighborKey("paper", 9): {DocID: "paper", ChunkIndex: 9, Page: 6, Text: after},
	}
	answer := &CitedAnswer{Parts: []AnswerPart{{
		Markdown: "a {cite:0} b {cite:1} c {cite:2} d {cite:3}",
		References: []AnswerReference{
			{SourceIndex: 1, Quote: "assigns each task to the least loaded worker"},
			{SourceIndex: 1, Quote: "moved to another rack"},
			{SourceIndex: 1, Quote: "report their queue length to the coordinator"},
			{SourceIndex: 2, Quote: "rack-aware schedulers"},
		},
	}}}
	c := verifyCitationsCount(answer, sources, neighbors)
	if c.kept != 4 || c.dropped != 0 {
		t.Fatalf("counts = %+v", c)
	}
	want := []int{5, 6, 4, 0}
	for i, ref := range answer.Parts[0].References {
		if ref.Page != want[i] {
			t.Errorf("reference %d (%q): page %d, want %d", i, ref.Quote, ref.Page, want[i])
		}
	}
}

// A quote moved to the adjacent source that holds it takes that source's
// page, not the page of the passage the model cited.
func TestVerifyCitationsReattributedQuoteTakesOwnersPage(t *testing.T) {
	first := "The replica checks its log before it accepts a new write."
	second := "Attestation evidence is signed by a key fused into the processor at manufacture."
	sources := []Source{
		{DocID: "paper", ChunkIndex: 5, Text: first, Page: 3},
		{DocID: "paper", ChunkIndex: 6, Text: second, Page: 4},
	}
	neighbors := map[string]*rag.NeighborChunk{
		neighborKey("paper", 5): {DocID: "paper", ChunkIndex: 5, Page: 3, Text: first},
		neighborKey("paper", 6): {DocID: "paper", ChunkIndex: 6, Page: 4, Text: second},
	}
	answer := &CitedAnswer{Parts: []AnswerPart{{
		Markdown:   "Keys are fused {cite:0}.",
		References: []AnswerReference{{SourceIndex: 1, Quote: "signed by a key fused into the processor"}},
	}}}
	verifyCitationsCount(answer, sources, neighbors)
	ref := answer.Parts[0].References[0]
	if ref.SourceIndex != 2 || ref.Page != 4 {
		t.Errorf("reference = source %d, page %d; want source 2, page 4", ref.SourceIndex, ref.Page)
	}
}

// The page travels with the reference in the saved answer, and an answer
// saved before it existed still decodes (page 0: the source's own page).
func TestAnswerReferencePageJSON(t *testing.T) {
	out, _ := json.Marshal(AnswerReference{SourceIndex: 2, Quote: "q", Page: 7})
	if !strings.Contains(string(out), `"page":7`) {
		t.Errorf("marshalled %s, want a page", out)
	}
	out, _ = json.Marshal(AnswerReference{SourceIndex: 2, Quote: "q"})
	if strings.Contains(string(out), "page") {
		t.Errorf("marshalled %s, want no page when unknown", out)
	}
	var old AnswerReference
	if err := json.Unmarshal([]byte(`{"source_index":1,"quote":"q"}`), &old); err != nil || old.Page != 0 {
		t.Errorf("old reference = %+v, %v", old, err)
	}
}

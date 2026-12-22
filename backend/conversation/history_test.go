package conversation

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

func TestDecodeStoredSourcesChunkIndex(t *testing.T) {
	raw := json.RawMessage(`[
		{"doc_id":"d1","file_name":"a.pdf","page":3,"text":"First passage.","score":0.8,"chunk_index":0},
		{"doc_id":"d1","file_name":"a.pdf","page":4,"text":"Second passage.","score":0.7},
		{"doc_id":"d2","file_name":"b.pdf","page":1,"text":"   ","score":0.6,"chunk_index":5}
	]`)
	got := decodeStoredSources(raw)
	if len(got) != 3 || got[2].DocID != "d2" {
		t.Fatalf("want all 3 sources in stored order (citations index them), got %d", len(got))
	}
	if got[0].ChunkIndex != 0 {
		t.Errorf("a stored chunk_index of 0 must survive, got %d", got[0].ChunkIndex)
	}
	if got[1].ChunkIndex != -1 {
		t.Errorf("a source saved without chunk_index must decode as unknown (-1), got %d", got[1].ChunkIndex)
	}
	if got[0].Text != "First passage." || got[0].DocID != "d1" || got[0].Page != 3 {
		t.Errorf("fields lost in decoding: %+v", got[0])
	}
	if decodeStoredSources(json.RawMessage(`not json`)) != nil || decodeStoredSources(nil) != nil {
		t.Error("unreadable or missing sources must decode to nil")
	}
}

// The chunk position is now part of the stored source, so a later turn can
// fetch its neighbors again.
func TestSourceChunkIndexRoundTrips(t *testing.T) {
	b, err := json.Marshal([]Source{{DocID: "d", Text: "t", ChunkIndex: 7}})
	if err != nil {
		t.Fatal(err)
	}
	got := decodeStoredSources(b)
	if len(got) != 1 || got[0].ChunkIndex != 7 {
		t.Errorf("chunk index lost on a round trip: %s -> %+v", b, got)
	}
}

func TestAnswerBodyAndCitations(t *testing.T) {
	structured, _ := json.Marshal(CitedAnswer{
		TLDR: "Two objectives.",
		Parts: []AnswerPart{
			{Markdown: "BERT masks tokens. {cite:0} It also predicts the next sentence. {cite:1}", References: []AnswerReference{{SourceIndex: 2, Quote: "q"}, {SourceIndex: 9, Quote: "out of range"}}},
			{Markdown: "## Data\n\nBooksCorpus. {cite:0}", References: []AnswerReference{{SourceIndex: 1, Quote: "q"}}},
		},
	})
	tldr, body, cited := answerBodyAndCitations(string(structured), "", 3)
	if tldr != "Two objectives." {
		t.Errorf("tldr = %q", tldr)
	}
	if strings.Contains(body, "{cite:") {
		t.Errorf("citation markers must be stripped: %q", body)
	}
	if !strings.Contains(body, "BERT masks tokens. It also predicts") || !strings.Contains(body, "## Data") {
		t.Errorf("body = %q", body)
	}
	if !reflect.DeepEqual(cited, []int{1, 0}) {
		t.Errorf("cited = %v, want 0-based in-range indices [1 0]", cited)
	}

	legacy, _ := json.Marshal(MarkdownAnswer{TLDR: "Old.", Markdown: "Claim [^2|quoted text] here."})
	tldr, body, cited = answerBodyAndCitations(string(legacy), "", 2)
	if tldr != "Old." || strings.Contains(body, "[^") || !reflect.DeepEqual(cited, []int{1}) {
		t.Errorf("legacy format: tldr=%q body=%q cited=%v", tldr, body, cited)
	}

	if _, body, _ := answerBodyAndCitations("", "plain answer", 0); body != "plain answer" {
		t.Errorf("plain answer body = %q", body)
	}
}

func TestPriorTurnFocus(t *testing.T) {
	turn := priorTurn{
		Sources: []Source{
			{DocID: "d1", Description: "Paper One", Text: "a"},
			{DocID: "d2", FileName: "two.pdf", Text: "b"},
			{DocID: "d1", Description: "Paper One", Text: "c"},
			{DocID: "d3", Description: "Paper Three", Text: "d"},
		},
		Cited: []int{2, 1},
	}
	if got := turn.focusDocIDs(); !reflect.DeepEqual(got, []string{"d2", "d1"}) && !reflect.DeepEqual(got, []string{"d1", "d2"}) {
		t.Errorf("focus = %v, want the cited papers d1 and d2", got)
	}
	if got := turn.focusTitles(); len(got) != 2 {
		t.Errorf("titles = %q", got)
	}

	uncited := priorTurn{Sources: turn.Sources}
	if got := uncited.focusDocIDs(); !reflect.DeepEqual(got, []string{"d1", "d2", "d3"}) {
		t.Errorf("an answer that cited nothing falls back to every paper it was given, got %v", got)
	}
}

func TestTurnFromConversation(t *testing.T) {
	sources, _ := json.Marshal([]Source{{DocID: "d1", Text: "passage one", ChunkIndex: 4}, {DocID: "d2", Text: "passage two", ChunkIndex: 1}})
	answer, _ := json.Marshal(CitedAnswer{TLDR: "Summary.", Parts: []AnswerPart{{Markdown: "Claim. {cite:0}", References: []AnswerReference{{SourceIndex: 2, Quote: "passage two"}}}}})
	turn := turnFromConversation(db.Conversation{Query: "What?", StructuredAnswer: string(answer), Sources: sources})
	if turn.Query != "What?" || turn.TLDR != "Summary." || turn.Body != "Claim." {
		t.Errorf("turn = %+v", turn)
	}
	if got := turn.citedSources(); len(got) != 1 || got[0].DocID != "d2" || got[0].ChunkIndex != 1 {
		t.Errorf("cited sources = %+v", got)
	}
}

func TestClientHistory(t *testing.T) {
	if h := clientHistory("", "  "); h.isFollowUp() {
		t.Error("no previous turn must mean no history")
	}
	h := clientHistory(" What is BERT? ", "A language model.")
	if !h.isFollowUp() || h.last().Query != "What is BERT?" || h.last().TLDR != "A language model." {
		t.Errorf("client history = %+v", h)
	}
}

func TestPlannerContext(t *testing.T) {
	if (answerHistory{}).plannerContext() != "" {
		t.Error("a first turn has no planner context")
	}
	h := answerHistory{Turns: []priorTurn{
		{Query: "q1", TLDR: "t1"},
		{Query: "q2", TLDR: "t2", Body: strings.Repeat("x", plannerBodyRunes*2), Sources: []Source{{DocID: "d", Description: "Attention Is All You Need", Text: "t"}}, Cited: []int{0}},
	}}
	got := h.plannerContext()
	for _, want := range []string{"Turn 1 question: q1", "Turn 2 answer summary: t2", "Papers whose passages the last answer cited (one may be cited only for what it says about another): Attention Is All You Need"} {
		if !strings.Contains(got, want) {
			t.Errorf("planner context missing %q:\n%s", want, got)
		}
	}
	if strings.Count(got, "x") > plannerBodyRunes+1 {
		t.Error("the answer excerpt must be bounded")
	}
}

package conversation

import (
	"strings"
	"testing"
)

func TestPruneToCitedSourcesRenumbersByFirstCitation(t *testing.T) {
	sources := make([]Source, 10)
	for i := range sources {
		sources[i] = Source{DocID: "d", ChunkIndex: i, Page: i/3 + 1}
	}
	answer := &CitedAnswer{Parts: []AnswerPart{
		{Markdown: "a {cite:0} b {cite:1}", References: []AnswerReference{{SourceIndex: 7, Quote: "x"}, {SourceIndex: 3, Quote: "y"}}},
		{Markdown: "c {cite:0} d {cite:1}", References: []AnswerReference{{SourceIndex: 3, Quote: "z"}, {SourceIndex: 10, Quote: "w"}}},
	}}

	kept := pruneToCitedSources(answer, sources)

	if len(kept) != 3 {
		t.Fatalf("kept %d sources, want 3", len(kept))
	}
	wantChunks := []int{6, 2, 9}
	for i, w := range wantChunks {
		if kept[i].ChunkIndex != w {
			t.Errorf("kept[%d].ChunkIndex = %d, want %d", i, kept[i].ChunkIndex, w)
		}
	}
	got := [][]int{
		{answer.Parts[0].References[0].SourceIndex, answer.Parts[0].References[1].SourceIndex},
		{answer.Parts[1].References[0].SourceIndex, answer.Parts[1].References[1].SourceIndex},
	}
	want := [][]int{{1, 2}, {2, 3}}
	for i := range want {
		for j := range want[i] {
			if got[i][j] != want[i][j] {
				t.Errorf("part %d ref %d source_index = %d, want %d", i, j, got[i][j], want[i][j])
			}
		}
	}
	// Each remapped reference still points at the chunk it originally cited.
	if kept[answer.Parts[1].References[1].SourceIndex-1].ChunkIndex != 9 {
		t.Error("remapped reference no longer points at its original chunk")
	}
}

func TestFullContextDocsIneligibleScopes(t *testing.T) {
	cases := map[string]CollectionScope{
		"whole library":        {},
		"collection":           {IDs: []string{"c1"}, Names: []string{"ML"}},
		"collection and paper": {Names: []string{"ML"}, DocIDs: []string{"d1"}},
		"too many papers":      {DocIDs: []string{"d1", "d2", "d3", "d4"}},
	}
	for name, scope := range cases {
		if docs := fullContextDocs("", scope); docs != nil {
			t.Errorf("%s: got %d docs, want retrieval (nil)", name, len(docs))
		}
	}
}

func TestFullContextPromptCarriesEveryChunkAsCitableBlock(t *testing.T) {
	sources := []Source{
		{DocID: "a", ChunkIndex: 0, Page: 1, Text: "First chunk of A."},
		{DocID: "a", ChunkIndex: 1, Page: 2, Text: "Second chunk of A."},
		{DocID: "b", ChunkIndex: 0, Page: 1, Text: "Only chunk of B."},
	}
	msgs, ctxStr := buildFullContextAnswerMessages("q?", sources, nil, answerHistory{})
	for i, s := range sources {
		block := "[Source " + string(rune('1'+i)) + "]"
		if !strings.Contains(ctxStr, block) || !strings.Contains(ctxStr, s.Text) {
			t.Errorf("context missing %s / %q", block, s.Text)
		}
	}
	if strings.Contains(ctxStr, "[context before]") {
		t.Error("full-text context should not carry neighbor blocks")
	}
	if !strings.Contains(ctxStr, "[Paper 2]") {
		t.Error("each paper should get its own header")
	}
	if !strings.Contains(msgs[0].Content, "## Full-text mode") {
		t.Error("system prompt missing the full-text appendix")
	}
}

func TestFullContextFitsTheWindow(t *testing.T) {
	cases := []struct {
		name                         string
		chars, blocks, contextTokens int
		want                         bool
	}{
		{"unknown window, within the backstop", fullContextMaxChars, 300, 0, true},
		{"unknown window, over the backstop", fullContextMaxChars + 1, 300, 0, false},
		{"Ollama's default 4k window", 2_000, 2, 4096, false},
		{"one short paper in 32k", 40_000, 25, 32768, true},
		{"three papers in 32k", 150_000, 90, 32768, false},
		{"three papers in 128k", 150_000, 90, 131072, true},
		{"a large window keeps the backstop", fullContextMaxChars + 1, 300, 1_000_000, false},
	}
	for _, tc := range cases {
		if got := fullContextFits(tc.chars, tc.blocks, tc.contextTokens); got != tc.want {
			t.Errorf("%s: fullContextFits(%d, %d, %d) = %t, want %t", tc.name, tc.chars, tc.blocks, tc.contextTokens, got, tc.want)
		}
	}

	// The documented example: a 32k window leaves room for about 63k
	// characters of text.
	if !fullContextFits(60_000, 0, 32768) || fullContextFits(66_000, 0, 32768) {
		t.Error("a 32k window should hold ~63k characters of text")
	}
}

package rag

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// realisticPara returns a body-text paragraph long enough to pass the
// chunkDropFloor (which discards stranded tiny chunks like figure
// captions and footnote stubs). Tests that exercise merging/cross-page
// behaviour need realistic-length text so the tiny-chunk floor doesn't
// erase the inputs.
func realisticPara(prefix string) string {
	body := " — this is a realistic-length paragraph used in tests so the post-merge tiny-chunk drop floor does not erase the data. It contains enough content to clear the floor comfortably."
	return prefix + body
}

// TestRecursiveChunk_MergesSmallAdjacent verifies that consecutive DocItems
// sharing both heading and page are merged together up to chunkMinSize, and
// that DocItems on different pages or under different headings are never
// merged across that boundary.
func TestRecursiveChunk_MergesSmallAdjacent(t *testing.T) {
	items := []DocItem{
		{Text: realisticPara("First paragraph"), Page: 1, Heading: "Intro"},
		{Text: realisticPara("Second paragraph"), Page: 1, Heading: "Intro"},
		{Text: realisticPara("Third paragraph"), Page: 2, Heading: "Methods"},
	}

	chunks := RecursiveChunk(items)
	if len(chunks) != 2 {
		t.Fatalf("expected 2 chunks (intro merged, methods separate), got %d", len(chunks))
	}
	if !strings.Contains(chunks[0].Text, "First paragraph") ||
		!strings.Contains(chunks[0].Text, "Second paragraph") {
		t.Errorf("chunk 0 should contain both intro paragraphs, got %q", chunks[0].Text)
	}
	if chunks[0].Heading != "Intro" || chunks[0].Page != 1 {
		t.Errorf("chunk 0 metadata wrong: heading=%q page=%d", chunks[0].Heading, chunks[0].Page)
	}
	if !strings.Contains(chunks[1].Text, "Third paragraph") || chunks[1].Page != 2 || chunks[1].Heading != "Methods" {
		t.Errorf("chunk 1 wrong: %+v", chunks[1])
	}
}

func TestRecursiveChunk_NoCrossPageMerge(t *testing.T) {
	items := []DocItem{
		{Text: realisticPara("Same heading page 1"), Page: 1, Heading: "S"},
		{Text: realisticPara("Same heading page 2"), Page: 2, Heading: "S"},
	}
	chunks := RecursiveChunk(items)
	if len(chunks) != 2 {
		t.Fatalf("expected 2 chunks (no cross-page merge), got %d", len(chunks))
	}
}

func TestRecursiveChunk_OversizedParagraph(t *testing.T) {
	big := strings.Repeat("word ", 1000) // ~5000 runes
	items := []DocItem{
		{Text: big, Page: 1, Heading: "Big Section"},
	}

	chunks := RecursiveChunk(items)
	if len(chunks) < 2 {
		t.Fatalf("expected oversized paragraph to be split into 2+ chunks, got %d", len(chunks))
	}
	for i, c := range chunks {
		if c.Page != 1 {
			t.Errorf("chunk %d: expected page 1, got %d", i, c.Page)
		}
		if c.Heading != "Big Section" {
			t.Errorf("chunk %d: expected heading 'Big Section', got %q", i, c.Heading)
		}
		if utf8.RuneCountInString(c.Text) > chunkMaxSize {
			t.Errorf("chunk %d: %d runes exceeds chunkMaxSize %d", i, utf8.RuneCountInString(c.Text), chunkMaxSize)
		}
	}
}

// Reproduces the jmlc-05 abstract overflow: a ~3100-rune paragraph
// with only a handful of ". " separators where the first sentence
// alone fills nearly the whole size budget. The pre-fix overlap step
// re-attached the entire previous group to the next chunk, producing
// an oversized chunk; this test guards the post-overlap re-split.
func TestRecursiveChunk_OverlapDoesNotOverflow(t *testing.T) {
	first := strings.Repeat("alpha ", 250)  // ~1500 runes (one big "sentence")
	second := strings.Repeat("beta ", 100)  // ~500 runes
	third := strings.Repeat("gamma ", 100)  // ~600 runes
	fourth := strings.Repeat("delta ", 100) // ~600 runes
	text := strings.TrimSpace(first) + ". " + strings.TrimSpace(second) + ". " +
		strings.TrimSpace(third) + ". " + strings.TrimSpace(fourth)

	items := []DocItem{{Text: text, Page: 1, Heading: "Abstract"}}
	chunks := RecursiveChunk(items)

	if len(chunks) < 2 {
		t.Fatalf("expected at least 2 chunks, got %d", len(chunks))
	}
	for i, c := range chunks {
		if utf8.RuneCountInString(c.Text) > chunkMaxSize {
			t.Errorf("chunk %d: %d runes exceeds chunkMaxSize %d (overlap re-split regression)",
				i, utf8.RuneCountInString(c.Text), chunkMaxSize)
		}
	}
}

// chunkDropFloor must remove stranded tiny paragraphs (caption residue,
// short footer fragments) without affecting realistic body chunks.
func TestRecursiveChunk_DropsTinyChunks(t *testing.T) {
	items := []DocItem{
		{Text: "Money laundering risks", Page: 1, Heading: "Intro"}, // tiny header residue
		{Text: realisticPara("Body of intro"), Page: 1, Heading: "Intro"},
		{Text: "TABLE 3", Page: 2, Heading: "Methods"}, // tiny caption stub
		{Text: realisticPara("Body of methods"), Page: 2, Heading: "Methods"},
	}
	chunks := RecursiveChunk(items)
	for _, c := range chunks {
		if utf8.RuneCountInString(c.Text) < chunkDropFloor {
			t.Errorf("chunk below drop floor survived: %q", c.Text)
		}
	}
	if len(chunks) != 2 {
		t.Fatalf("expected 2 chunks after tiny drop, got %d (%v)", len(chunks), chunks)
	}
}

func TestRecursiveChunk_SkipsEmpty(t *testing.T) {
	chunks := RecursiveChunk(nil)
	if chunks != nil {
		t.Errorf("expected nil for nil input, got %v", chunks)
	}

	chunks = RecursiveChunk([]DocItem{{Text: "  ", Page: 1}})
	if len(chunks) != 0 {
		t.Errorf("expected 0 chunks for whitespace-only, got %d", len(chunks))
	}

	body := realisticPara("real content")
	chunks = RecursiveChunk([]DocItem{
		{Text: "", Page: 1},
		{Text: body, Page: 1, Heading: "S"},
		{Text: "   ", Page: 2},
	})
	if len(chunks) != 1 || chunks[0].Text != body {
		t.Errorf("expected 1 chunk with realistic content, got %v", chunks)
	}
}

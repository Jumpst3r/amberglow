package rag

import (
	"strings"
	"testing"
)

// mkBlock builds a bbBlock of len(texts) lines of height lineH, starting
// at (xMin, yMin) and running to xMax.
func mkBlock(xMin, yMin, xMax, lineH float64, texts ...string) bbBlock {
	b := bbBlock{XMin: xMin, YMin: yMin, XMax: xMax, YMax: yMin + lineH*float64(len(texts))}
	for i, t := range texts {
		ly := yMin + lineH*float64(i)
		line := bbLine{XMin: xMin, YMin: ly, XMax: xMax, YMax: ly + lineH}
		x := xMin
		for _, w := range strings.Fields(t) {
			line.Words = append(line.Words, bbWord{XMin: x, YMin: ly, XMax: x + 10, YMax: ly + lineH, Text: w})
			x += 12
		}
		b.Lines = append(b.Lines, line)
	}
	return b
}

// bodyLines returns n lines of filler prose for a body block.
func bodyLines(first string, n int) []string {
	out := []string{first}
	for i := 0; i < n; i++ {
		out = append(out, "lorem ipsum dolor sit amet consectetur adipiscing elit sed do")
	}
	return out
}

func lineFor(page, needle string) int {
	for i, p := range strings.Split(page, "\n\n") {
		if strings.Contains(p, needle) {
			return i
		}
	}
	return -1
}

// A two-column title page: the title, the two halves of the author line and
// the affiliation are centred, so their xMin falls between the two body
// columns. Geometry mirrors page 1 of arXiv:2409.19091. The centred blocks
// must not seed a phantom middle column, and they must be read across the
// page before the column grid — otherwise the "Abstract" heading is emitted
// after the abstract body and lands on the introduction instead.
func TestRenderBboxPageTitleBanner(t *testing.T) {
	p := bbPage{Width: 612, Height: 792, Blocks: []bbBlock{
		mkBlock(108, 124, 506, 15, "System-Level Defense against Indirect Prompt", "Injection Attacks"),
		mkBlock(179, 182, 345, 13, "Fangzhou Wu Ethan Cecchetti"),
		mkBlock(360, 182, 433, 13, "Chaowei Xiao"),
		mkBlock(152, 254, 196, 10, "Abstract"),
		mkBlock(318, 255, 560, 12, bodyLines("major companies like Apple through its recent announcement", 38)...),
		mkBlock(54, 272, 296, 12, bodyLines("Large Language Model-based systems are information", 22)...),
		mkBlock(72, 563, 137, 11, "1 Introduction"),
		mkBlock(54, 587, 296, 12, bodyLines("The ability of Large Language Models to interpret", 9)...),
	}}
	page, _ := renderBboxPage(p)

	title := lineFor(page, "System-Level Defense")
	authors1 := lineFor(page, "Fangzhou Wu")
	authors2 := lineFor(page, "Chaowei Xiao")
	heading := lineFor(page, "Abstract")
	abstract := lineFor(page, "Large Language Model-based")
	intro := lineFor(page, "1 Introduction")
	rightCol := lineFor(page, "major companies like Apple")

	for _, c := range []struct {
		name string
		got  int
	}{{"title", title}, {"authors1", authors1}, {"authors2", authors2},
		{"heading", heading}, {"abstract", abstract}, {"intro", intro}, {"rightCol", rightCol}} {
		if c.got < 0 {
			t.Fatalf("%s missing from rendered page:\n%s", c.name, page)
		}
	}
	if !(title < authors1 && authors1 < authors2) {
		t.Errorf("banner out of order: title=%d authors1=%d authors2=%d", title, authors1, authors2)
	}
	if !(authors2 < heading && heading < abstract) {
		t.Errorf("abstract heading misplaced: authors2=%d heading=%d abstract=%d", authors2, heading, abstract)
	}
	if !(abstract < intro && intro < rightCol) {
		t.Errorf("column order wrong: abstract=%d intro=%d rightCol=%d", abstract, intro, rightCol)
	}
}

// A single-column page whose display equations and margin tags sit right of
// centre must stay in one column: treating a margin tag as a column center
// parks every such block at the end of the page.
func TestPageColumnsIgnoresSingleLineStrays(t *testing.T) {
	p := bbPage{Width: 612, Height: 792, Blocks: []bbBlock{
		mkBlock(108, 72, 504, 12, bodyLines("first body paragraph of a single-column page", 4)...),
		mkBlock(364, 130, 450, 10, "Multi-Head Attention"),
		mkBlock(220, 150, 390, 12, "Attention(Q, K, V) = softmax(QK)V", "for each head"),
		mkBlock(493, 160, 505, 10, "(1)"),
		mkBlock(108, 200, 506, 12, bodyLines("second body paragraph of a single-column page", 4)...),
	}}
	_, centers := pageColumns(p)
	if len(centers) != 1 {
		t.Fatalf("centers = %v, want a single column", centers)
	}
}

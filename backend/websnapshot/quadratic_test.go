package websnapshot

import (
	"strings"
	"testing"
	"time"
)

// Many text nodes of one style join in linear time: appending each to the
// run's string copied the whole run every time.
func TestManyTextNodesExtractQuickly(t *testing.T) {
	var b strings.Builder
	b.WriteString("<html><body><p>")
	for range 150_000 {
		b.WriteString("word <!-- -->")
	}
	b.WriteString("</p></body></html>")
	start := time.Now()
	doc, err := extract([]byte(b.String()), t.TempDir(), DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("extract took %v", took)
	}
	if len(doc.blocks) != 1 || len(doc.blocks[0].runs) != 1 || strings.Count(doc.blocks[0].runs[0].text, "word") != 150_000 {
		t.Fatalf("text not kept whole: %d blocks", len(doc.blocks))
	}
}

// A long unbroken word breaks across lines without measuring the rest of it
// on every line.
func TestLongWordRendersQuickly(t *testing.T) {
	doc := &document{title: "t", blocks: []block{
		{kind: blockPara, runs: []run{{text: strings.Repeat("x", 300_000)}}},
		{kind: blockCode, runs: []run{{text: strings.Repeat("y", 300_000), st: styleMono}}},
	}}
	start := time.Now()
	if _, err := render(doc, Header{}, DefaultLimits); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Fatalf("render took %v", took)
	}
}

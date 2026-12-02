package conversation

import (
	"strings"
	"testing"
)

func TestStructuredStreamEmitter_FullParse(t *testing.T) {
	input := `{"tldr":"The TLB is flushed on CR3 write.","parts":[{"markdown":"The TLB is flushed on every write to CR3. {cite:0} PCID can avoid this. {cite:1}","references":[{"source_index":2,"quote":"On a MOV to CR3, the processor flushes the TLB"},{"source_index":5,"quote":"PCIDs allow software to avoid TLB flushes"}]},{"markdown":"Second part with no citations.","references":[]}]}`

	var gotTLDR string
	var markdownDeltas []string
	var partEnds [][]AnswerReference

	emitter := &StructuredStreamEmitter{
		OnTLDR: func(tldr string) {
			gotTLDR = tldr
		},
		OnMarkdownDelta: func(chunk string) {
			markdownDeltas = append(markdownDeltas, chunk)
		},
		OnPartEnd: func(refs []AnswerReference) {
			partEnds = append(partEnds, refs)
		},
	}

	// Simulate streaming one character at a time
	for _, c := range input {
		emitter.Write(string(c))
	}

	// Check TLDR
	if gotTLDR != "The TLB is flushed on CR3 write." {
		t.Errorf("TLDR = %q, want %q", gotTLDR, "The TLB is flushed on CR3 write.")
	}

	// Check markdown deltas reconstruct the markdown
	fullMarkdown := strings.Join(markdownDeltas, "")
	expectedPart1 := "The TLB is flushed on every write to CR3. {cite:0} PCID can avoid this. {cite:1}"
	expectedPart2 := "Second part with no citations."
	if !strings.Contains(fullMarkdown, expectedPart1) {
		t.Errorf("markdown deltas missing part 1, got: %q", fullMarkdown)
	}
	if !strings.Contains(fullMarkdown, expectedPart2) {
		t.Errorf("markdown deltas missing part 2, got: %q", fullMarkdown)
	}

	// Check part_end events
	if len(partEnds) != 2 {
		t.Fatalf("got %d part_end events, want 2", len(partEnds))
	}
	if len(partEnds[0]) != 2 {
		t.Fatalf("part 0 has %d refs, want 2", len(partEnds[0]))
	}
	if partEnds[0][0].SourceIndex != 2 || partEnds[0][0].Quote != "On a MOV to CR3, the processor flushes the TLB" {
		t.Errorf("part 0 ref 0 = %+v", partEnds[0][0])
	}
	if partEnds[0][1].SourceIndex != 5 || partEnds[0][1].Quote != "PCIDs allow software to avoid TLB flushes" {
		t.Errorf("part 0 ref 1 = %+v", partEnds[0][1])
	}
	if len(partEnds[1]) != 0 {
		t.Errorf("part 1 has %d refs, want 0", len(partEnds[1]))
	}

	// Check full parse
	answer, err := emitter.ParsedAnswer()
	if err != nil {
		t.Fatalf("ParsedAnswer() error: %v", err)
	}
	if answer.TLDR != "The TLB is flushed on CR3 write." {
		t.Errorf("parsed TLDR = %q", answer.TLDR)
	}
	if len(answer.Parts) != 2 {
		t.Fatalf("parsed %d parts, want 2", len(answer.Parts))
	}
}

func TestStructuredStreamEmitter_JSONEscapes(t *testing.T) {
	// Test JSON escape sequences in markdown.
	// In JSON: \n = newline, \t = tab, \" = quote
	// The Go string below represents valid JSON with those escapes.
	input := "{\"tldr\":\"test\",\"parts\":[{\"markdown\":\"Line 1\\nLine 2\\tTabbed \\\"quoted\\\"\",\"references\":[]}]}"

	var markdownDeltas []string
	emitter := &StructuredStreamEmitter{
		OnMarkdownDelta: func(chunk string) {
			markdownDeltas = append(markdownDeltas, chunk)
		},
		OnPartEnd: func(refs []AnswerReference) {},
	}

	// Stream char by char
	for _, c := range input {
		emitter.Write(string(c))
	}

	fullMarkdown := strings.Join(markdownDeltas, "")
	expected := "Line 1\nLine 2\tTabbed \"quoted\""
	if fullMarkdown != expected {
		t.Errorf("markdown = %q, want %q", fullMarkdown, expected)
	}
}

func TestStructuredStreamEmitter_ChunkedInput(t *testing.T) {
	var gotTLDR string
	var partEnds [][]AnswerReference

	emitter := &StructuredStreamEmitter{
		OnTLDR: func(tldr string) {
			gotTLDR = tldr
		},
		OnMarkdownDelta: func(chunk string) {},
		OnPartEnd: func(refs []AnswerReference) {
			partEnds = append(partEnds, refs)
		},
	}

	// Simulate streaming in larger chunks
	chunks := []string{
		`{"tldr":"Sum`,
		`mary","parts":[{"mar`,
		`kdown":"Hello {cite:0}`,
		` world","references":[{`,
		`"source_index":1,"quote":"Hello world"}]}]}`,
	}
	for _, chunk := range chunks {
		emitter.Write(chunk)
	}

	if gotTLDR != "Summary" {
		t.Errorf("TLDR = %q, want %q", gotTLDR, "Summary")
	}
	if len(partEnds) != 1 {
		t.Fatalf("got %d part_end events, want 1", len(partEnds))
	}
	if len(partEnds[0]) != 1 {
		t.Fatalf("part 0 has %d refs, want 1", len(partEnds[0]))
	}
	if partEnds[0][0].SourceIndex != 1 {
		t.Errorf("source_index = %d, want 1", partEnds[0][0].SourceIndex)
	}
	if partEnds[0][0].Quote != "Hello world" {
		t.Errorf("quote = %q, want %q", partEnds[0][0].Quote, "Hello world")
	}
}

func TestStripCiteMarkers(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"Hello {cite:0} world", "Hello  world"},
		{"No markers here", "No markers here"},
		{"{cite:0}{cite:1} back to back", " back to back"},
		{"Text {cite:12} end", "Text  end"},
		{"Broken {cite: no close", "Broken {cite: no close"},
	}
	for _, tt := range tests {
		got := stripCiteMarkers(tt.input)
		if got != tt.expected {
			t.Errorf("stripCiteMarkers(%q) = %q, want %q", tt.input, got, tt.expected)
		}
	}
}

func TestStructuredStreamSeparatesParts(t *testing.T) {
	var md strings.Builder
	e := &StructuredStreamEmitter{
		OnMarkdownDelta: func(chunk string) { md.WriteString(chunk) },
	}
	// Feed the JSON one byte at a time to mimic token-by-token streaming.
	payload := `{"tldr":"t","parts":[{"markdown":"First paragraph.","references":[]},{"markdown":"Second paragraph.","references":[]}]}`
	for i := 0; i < len(payload); i++ {
		e.Write(payload[i : i+1])
	}
	got := md.String()
	want := "First paragraph.\n\nSecond paragraph."
	if got != want {
		t.Errorf("streamed markdown = %q, want %q", got, want)
	}
	answer, err := e.ParsedAnswer()
	if err != nil {
		t.Fatalf("ParsedAnswer: %v", err)
	}
	// The separator is a display concern only — it must not leak into the
	// parsed parts that get persisted and re-rendered.
	if answer.Parts[1].Markdown != "Second paragraph." {
		t.Errorf("part markdown was altered: %q", answer.Parts[1].Markdown)
	}
}

package conversation

import (
	"testing"
)

func TestCitationRe_ParentheticalContent(t *testing.T) {
	tests := []struct {
		name      string
		input     string
		wantIdx   string
		wantQuote string
	}{
		{
			name:      "plain quote",
			input:     `[^1|simple quote]`,
			wantIdx:   "1",
			wantQuote: "simple quote",
		},
		{
			name:      "quote with parenthetical cross-reference",
			input:     `[^2|The core of our OT-based PSI protocol is an efficient OPRF (cf. Section 2.1) instantiation using recent OT extension techniques]`,
			wantIdx:   "2",
			wantQuote: "The core of our OT-based PSI protocol is an efficient OPRF (cf. Section 2.1) instantiation using recent OT extension techniques",
		},
		{
			name:      "quote with multiple parentheticals",
			input:     `[^3|We use OT extension (cf. Section 2.1) which improves efficiency (by factor 100x) over plain OT]`,
			wantIdx:   "3",
			wantQuote: "We use OT extension (cf. Section 2.1) which improves efficiency (by factor 100x) over plain OT",
		},
		{
			name:      "quote with abbreviated reference",
			input:     `[^4|This follows from Theorem 1 (see Appendix A) and Lemma 2 (see Section 3.2)]`,
			wantIdx:   "4",
			wantQuote: "This follows from Theorem 1 (see Appendix A) and Lemma 2 (see Section 3.2)",
		},
		{
			name:      "spaces around pipe",
			input:     `[^5 | quote with spaces ]`,
			wantIdx:   "5",
			wantQuote: "quote with spaces ",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := CitationRe.FindStringSubmatch(tt.input)
			if m == nil {
				t.Fatalf("CitationRe did not match input %q", tt.input)
			}
			if m[1] != tt.wantIdx {
				t.Errorf("source index = %q, want %q", m[1], tt.wantIdx)
			}
			if m[2] != tt.wantQuote {
				t.Errorf("verbatim quote = %q, want %q", m[2], tt.wantQuote)
			}
		})
	}
}

func TestCitationRe_MultipleCitationsInLine(t *testing.T) {
	input := `Some text [^1|first claim (cf. Section 2)] and more text [^3|second claim (see p. 42)].`

	matches := CitationRe.FindAllStringSubmatch(input, -1)
	if len(matches) != 2 {
		t.Fatalf("expected 2 citation matches, got %d", len(matches))
	}

	if matches[0][1] != "1" || matches[0][2] != "first claim (cf. Section 2)" {
		t.Errorf("first match = (%q, %q), want (1, %q)", matches[0][1], matches[0][2], "first claim (cf. Section 2)")
	}
	if matches[1][1] != "3" || matches[1][2] != "second claim (see p. 42)" {
		t.Errorf("second match = (%q, %q), want (3, %q)", matches[1][1], matches[1][2], "second claim (see p. 42)")
	}
}

func TestParseNumberedListIgnoresPreamble(t *testing.T) {
	// A chatty light model wraps the list in prose. Only the numbered lines are
	// queries — the first item becomes the primary query used for embedding and
	// reranking, so a leaked preamble line would steer the whole retrieval.
	resp := "Here are 3 search queries:\n\n1. transformer scaled dot-product attention\n2. multi-head self-attention architecture\n3) attention query key value softmax\n\nLet me know if you'd like more."
	got := parseNumberedList(resp)
	want := []string{
		"transformer scaled dot-product attention",
		"multi-head self-attention architecture",
		"attention query key value softmax",
	}
	if len(got) != len(want) {
		t.Fatalf("got %d queries %q, want %d", len(got), got, len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("query[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestParseNumberedListFallsBackToPlainLines(t *testing.T) {
	got := parseNumberedList("transformer attention\nself-attention heads")
	if len(got) != 2 || got[0] != "transformer attention" {
		t.Errorf("unnumbered response should yield every line, got %q", got)
	}
}

func TestMinKeptAfterThreshold(t *testing.T) {
	cases := []struct{ topK, want int }{
		{12, 6},  // multi-doc default: half the context survives a low-scoring query
		{20, 10}, // single-doc default
		{4, 2},   // critique top-up: floor never exceeds the request
		{1, 1},
		{0, 2},
	}
	for _, c := range cases {
		if got := minKeptAfterThreshold(c.topK); got != c.want {
			t.Errorf("minKeptAfterThreshold(%d) = %d, want %d", c.topK, got, c.want)
		}
	}
}

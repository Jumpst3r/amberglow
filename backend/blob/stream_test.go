package blob

import "testing"

func TestQuoteETag(t *testing.T) {
	for in, want := range map[string]string{
		`0x8DC1`:     `"0x8DC1"`,
		`"0x8DC1"`:   `"0x8DC1"`,
		`W/"0x8DC1"`: `W/"0x8DC1"`,
	} {
		if got := quoteETag(in); got != want {
			t.Errorf("quoteETag(%q) = %q, want %q", in, got, want)
		}
	}
}

package db

import "testing"

func TestElideExcerpt(t *testing.T) {
	const abstract = "We describe the Lantern scheduler, a queue design built around a single shared ring buffer, removing locks and per-core queues altogether. Measurements on three storage workloads show the design to be faster under contention."
	head, tail := abstract[:abstractEdge], abstract[len(abstract)-abstractEdge:]

	cases := []struct {
		name, excerpt, want string
	}{
		{"whole abstract", abstract, abstract},
		{"from the start", "We describe the [[hl]]Lantern[[/hl]] scheduler, a queue design",
			"We describe the [[hl]]Lantern[[/hl]] scheduler, a queue design…"},
		{"to the end", "three storage workloads show the design to be faster under [[hl]]contention[[/hl]].",
			"…three storage workloads show the design to be faster under [[hl]]contention[[/hl]]."},
		{"from the middle", "removing [[hl]]locks[[/hl]] and per-core queues altogether.",
			"…removing [[hl]]locks[[/hl]] and per-core queues altogether."},
		{"cut mid-sentence in the middle", "a queue design built around a single shared [[hl]]ring[[/hl]] buffer",
			"…a queue design built around a single shared [[hl]]ring[[/hl]] buffer…"},
		{"empty", "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := elideExcerpt(c.excerpt, head, tail); got != c.want {
				t.Errorf("elideExcerpt = %q, want %q", got, c.want)
			}
		})
	}

	t.Run("whitespace in the abstract does not count as a cut", func(t *testing.T) {
		got := elideExcerpt("We describe\nthe [[hl]]Lantern[[/hl]]", "We  describe the\nLantern scheduler, a", "other end")
		if got != "We describe\nthe [[hl]]Lantern[[/hl]]…" {
			t.Errorf("got %q", got)
		}
	})
}

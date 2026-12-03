package user

import "testing"

func TestResearchPaperFor(t *testing.T) {
	cases := []struct {
		t              string
		paper, settled bool
	}{
		{"conferencePaper", true, true},
		{"book", false, true},
		{"webpage", false, true},
		{"report", false, false},
		{"", false, false},
	}
	for _, c := range cases {
		if p, s := researchPaperFor(c.t); p != c.paper || s != c.settled {
			t.Errorf("%q: %v %v", c.t, p, s)
		}
	}
	if clip("héllo", 2) != "hé" {
		t.Error("clip cut bytes, not runes")
	}
}

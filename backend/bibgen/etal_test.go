package bibgen

import "testing"

func TestStripEtAl(t *testing.T) {
	cases := []struct {
		in, want string
		abbrev   bool
	}{
		{"Rosinol et al.", "Rosinol", true},
		{"He et al", "He", true},
		{"A. Smith, B. Jones, et al.", "A. Smith, B. Jones", true},
		{"Smith and others", "Smith", true},
		{"Alice Smith, Bob Jones", "Alice Smith, Bob Jones", false},
		{"Alessandro Metallo", "Alessandro Metallo", false},
	}
	for _, c := range cases {
		got, abbrev := StripEtAl(c.in)
		if got != c.want || abbrev != c.abbrev {
			t.Errorf("StripEtAl(%q) = %q, %v; want %q, %v", c.in, got, abbrev, c.want, c.abbrev)
		}
	}
}

func TestParseAuthorsIgnoresEtAl(t *testing.T) {
	got := ParseAuthors("Rosinol et al.")
	if len(got) != 1 || got[0].Last != "Rosinol" || got[0].First != "" {
		t.Fatalf("ParseAuthors(\"Rosinol et al.\") = %+v; want one author, family Rosinol", got)
	}
}

package bibgen

import (
	"reflect"
	"testing"
)

func names(authors []Author) []string {
	out := make([]string, 0, len(authors))
	for _, a := range authors {
		out = append(out, a.Last+"|"+a.First)
	}
	return out
}

// An author block copied off a paper's first page carries each author's
// affiliation. It must not end up as a given name or as an author.
func TestParseAuthorsDropsAffiliations(t *testing.T) {
	cases := []struct {
		raw  string
		want []string
	}{
		{
			"Louis Jannett, Ruhr University Bochum; Andreas Mayer, Heilbronn University of Applied Sciences; " +
				"Maximilian Westers, Heilbronn University of Applied Sciences; Vladislav Mladenov, Ruhr University Bochum; " +
				"Christian Mainka, University of Washington; Jörg Schwenk, Ruhr University Bochum",
			[]string{"Jannett|Louis", "Mayer|Andreas", "Westers|Maximilian", "Mladenov|Vladislav", "Mainka|Christian", "Schwenk|Jörg"},
		},
		{"Louis Jannett, Ruhr University Bochum, Germany and Andreas Mayer, Heilbronn University",
			[]string{"Jannett|Louis", "Mayer|Andreas"}},
		{"Lillian Tsai, Eugene Bagdasarian, Google", []string{"Tsai|Lillian", "Bagdasarian|Eugene"}},
		{"Alice Smith (ETH Zurich), Bob Jones (MIT)", []string{"Smith|Alice", "Jones|Bob"}},
		{"Alice Smith, alice@example.org; Bob Jones, Microsoft Research", []string{"Smith|Alice", "Jones|Bob"}},
		// Nothing but an institution: it is the author.
		{"World Health Organization", []string{"Organization|World Health"}},
		// Unchanged shapes.
		{"Knuth, Donald E.", []string{"Knuth|Donald E."}},
		{"Smith, J., Doe, K.", []string{"Smith|J.", "Doe|K."}},
		{"Georgia Smith and Jordan Lee", []string{"Smith|Georgia", "Lee|Jordan"}},
	}
	for _, c := range cases {
		if got := names(ParseAuthors(c.raw)); !reflect.DeepEqual(got, c.want) {
			t.Errorf("ParseAuthors(%q) = %v, want %v", c.raw, got, c.want)
		}
	}
}

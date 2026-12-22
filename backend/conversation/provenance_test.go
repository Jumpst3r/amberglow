package conversation

import (
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

func matcherSources() []Source {
	return []Source{
		{DocID: "spanner", Description: "Spanner: Google's Globally Distributed Database", Authors: "James C. Corbett, Jeffrey Dean"},
		{DocID: "lsm", Description: "The Log-Structured Merge-Tree (LSM-Tree)", Authors: "Patrick O'Neil, Edward Cheng"},
		{DocID: "mapreduce", Description: "MapReduce: Simplified Data Processing on Large Clusters", Authors: "Jeffrey Dean; Sanjay Ghemawat"},
		{DocID: "llvm", Description: "LLVM: A Compilation Framework for Lifelong Program Analysis and Transformation", Authors: "Lattner, C.; Adve, V."},
		{DocID: "llvm-gpu", Description: "Extending LLVM for GPU Code Generation", Authors: "Wei Wang, Ada Lovelace"},
		{DocID: "towards", Description: "Towards: A Study of Network Congestion", Authors: "Li Chen"},
		{DocID: "llm", Description: "LLM Agents for Query Planning", Authors: "Grace Hopper"},
	}
}

func namedDocs(x *paperIndex, text string) []string {
	var out []string
	for _, h := range x.named(text) {
		out = append(out, x.papers[h.paper].docID)
	}
	return out
}

func TestPaperMatcher(t *testing.T) {
	x := buildPaperIndex(matcherSources(), nil)
	for _, tc := range []struct {
		text string
		want []string
	}{
		// The name before a title's colon, in any case, at word boundaries.
		{"Spanner assigns commit timestamps {cite:0}.", []string{"spanner"}},
		{"Unlike Spanner's design, ...", []string{"spanner"}},
		{"SPANNER assigns timestamps.", []string{"spanner"}},
		// A one-word name only capitalised: an ordinary word is no name.
		{"The spanner in the works.", nil},
		{"A spannerlike design.", nil},
		// The full title, whatever its punctuation.
		{"In Spanner Google's Globally Distributed Database the clocks …", []string{"spanner"}},
		// An acronym in parentheses, hyphenated or not.
		{"An LSM-tree buffers writes.", []string{"lsm"}},
		{"An LSM tree buffers writes.", []string{"lsm"}},
		// Camel case.
		{"MapReduce splits the input.", []string{"mapreduce"}},
		// First-author surname with et al., in any case.
		{"Corbett et al. use atomic clocks.", []string{"spanner"}},
		{"corbett et al. use atomic clocks.", []string{"spanner"}},
		// "Lattner, C." lists the surname first.
		{"Lattner et al. describe an IR.", []string{"llvm"}},
		// A bare surname only capitalised: "Lattner" names it, a lower-case
		// word does not.
		{"As Lattner showed, …", []string{"llvm"}},
		// Ordered by first mention.
		{"MapReduce and Spanner both …", []string{"mapreduce", "spanner"}},
		// The colon name wins over the same word inside another title.
		{"LLVM lowers to machine code.", []string{"llvm"}},
		// False-positive guards: a common word before a colon, a generic
		// acronym, a common surname alone (but with et al. it names).
		{"Towards better congestion control.", nil},
		{"An LLM plans the query.", nil},
		{"Wang showed that …", nil},
		{"Wang et al. extend the compiler.", []string{"llvm-gpu"}},
		{"Chen et al. study congestion.", []string{"towards"}},
	} {
		got := namedDocs(x, tc.text)
		if len(got) != len(tc.want) {
			t.Errorf("%q: named %v, want %v", tc.text, got, tc.want)
			continue
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("%q: named %v, want %v", tc.text, got, tc.want)
			}
		}
	}
}

func TestPaperMatcherAmbiguousShortName(t *testing.T) {
	x := buildPaperIndex([]Source{
		{DocID: "a", Description: "Chord: A Scalable Peer-to-Peer Lookup Service"},
		{DocID: "b", Description: "Chord: Revisited for Mobile Networks"},
		{DocID: "c", Description: "DHT Era", Authors: "Ion Stoica"},
		{DocID: "d", Description: "Another DHT Study", Authors: "Ion Stoica"},
	}, nil)
	if got := namedDocs(x, "The DHT era is over."); got != nil {
		t.Errorf("a two-word title is too short to name a paper by: %v", got)
	}
	if got := namedDocs(x, "Chord routes in log n hops."); got != nil {
		t.Errorf("a short name two papers share must name neither: %v", got)
	}
	if got := namedDocs(x, "Stoica et al. measure lookups."); got != nil {
		t.Errorf("a surname two papers share must name neither: %v", got)
	}
}

func TestPaperIndexUsesOverviews(t *testing.T) {
	x := buildPaperIndex([]Source{{DocID: "d", FileName: "upload.pdf"}}, map[string]db.DocumentOverview{
		"d": {Description: "Dynamo: Highly Available Key-Value Store", Authors: "Giuseppe DeCandia", Abstract: "We present a key-value store."},
	})
	if got := namedDocs(x, "DeCandia et al. use sloppy quorums."); len(got) != 1 {
		t.Errorf("overview authors must be matched: %v", got)
	}
	if got := namedDocs(x, "Dynamo uses sloppy quorums."); len(got) != 1 {
		t.Errorf("overview title must be matched: %v", got)
	}
	if x.papers[0].abstract != "We present a key-value store." {
		t.Errorf("abstract = %q", x.papers[0].abstract)
	}
}

func TestLeadAuthorSurname(t *testing.T) {
	for in, want := range map[string]string{
		"Ada Lovelace, Charles Babbage":    "Lovelace",
		"Ada Lovelace and Charles Babbage": "Lovelace",
		"Lovelace, A.; Babbage, C.":        "Lovelace",
		"Lovelace A., Babbage C.":          "Lovelace",
		"":                                 "",
	} {
		if got := leadAuthorSurname(in); got != want {
			t.Errorf("leadAuthorSurname(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAttributesTo(t *testing.T) {
	x := buildPaperIndex(matcherSources(), nil)
	sp, mr := x.byDoc["spanner"], x.byDoc["mapreduce"]
	quoted := map[int]bool{mr: true}
	uncovered := map[int]bool{sp: true}
	for text, want := range map[string]bool{
		"MapReduce notes that Spanner uses clocks.":         true,
		"According to MapReduce, Spanner uses clocks.":      true,
		"Spanner uses clocks, according to MapReduce.":      true,
		"MapReduce builds on ideas that Spanner refined.":   true,
		"Spanner uses clocks.":                              false,
		"Spanner and MapReduce both use clocks.":            false,
		"MapReduce and Spanner both use clocks.":            false,
		"Spanner uses clocks, unlike the MapReduce design.": false,
	} {
		if got := attributesTo(text, x.named(text), quoted, uncovered); got != want {
			t.Errorf("attributesTo(%q) = %v, want %v", text, got, want)
		}
	}
}

func TestIsBibliographicClaim(t *testing.T) {
	x := buildPaperIndex(matcherSources(), nil)
	for text, want := range map[string]bool{
		"Spanner appeared at OSDI in 2012 {cite:0}.":               true,
		"MapReduce cites Spanner {cite:0}.":                        true,
		"Spanner was written by Corbett et al. {cite:0}.":          true,
		"Spanner orders transactions with atomic clocks {cite:0}.": false,
		"MapReduce's bibliography lists Spanner as using clocks.":  false,
	} {
		if got := isBibliographicClaim(x, text); got != want {
			t.Errorf("isBibliographicClaim(%q) = %v, want %v", text, got, want)
		}
	}
}

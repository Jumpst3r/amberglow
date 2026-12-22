package conversation

import (
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// Invented papers about a query runtime called QRT. Kestrel extends it and
// has the acronym in its title; the other papers discuss it in their
// abstracts.
func topicSources() []Source {
	return []Source{
		{DocID: "kestrel", Description: "Kestrel: Extending QRT with Columnar Caches", Authors: "Ada Lovelace", Role: roleBody,
			Text: "Kestrel adds a columnar cache layer to the storage engine of the runtime."},
		{DocID: "magpie", Description: "Magpie: Query Rewriting for Analytical Workloads", Authors: "Charles Babbage", Role: roleBody,
			Text: "We could not evaluate the rewriting on QRT clusters, which were unavailable to us."},
		{DocID: "heron", Description: "Heron: Adaptive Indexing for Mixed Workloads", Authors: "Grace Hopper", Role: roleRelatedWork,
			Text: "We measured which index hints QRT accepts and found none that changes the plan."},
		{DocID: "sensor", Description: "Low-Power Sensors for Soil Monitoring", Authors: "Mary Somerville", Role: roleBody,
			Text: "Our sensor runs for a year on one battery."},
		{DocID: "caps", Description: "STATISTICAL MODELS FOR CROP YIELD FORECASTING IN DRY REGIONS", Authors: "Emmy Noether", Role: roleBody,
			Text: "Farms share yield records and fit a common model."},
	}
}

func topicOverviews() map[string]db.DocumentOverview {
	return map[string]db.DocumentOverview{
		"magpie": {Abstract: "Engines such as QRT plan analytical queries; we rewrite the queries before planning.", PubYear: "2025"},
		"heron":  {Abstract: "We adapt indexes to workloads that mix updates and scans.", PubYear: "2024"},
	}
}

func TestPaperMatcherTopicWords(t *testing.T) {
	x := buildPaperIndex(topicSources(), topicOverviews())
	for _, tc := range []struct {
		text string
		want []string
	}{
		// An acronym inside one title that another paper's abstract uses
		// is the topic, not the first paper's name.
		{"They could not evaluate it on QRT clusters.", nil},
		// The name before the colon still names it.
		{"Kestrel extends QRT with a cache.", []string{"kestrel"}},
		// A title-case compound is ordinary words.
		{"A low-power sensor lasts a year.", nil},
		// A title set in capitals has no acronyms.
		{"Statistical models forecast yields.", nil},
		{"Crop yields vary.", nil},
		// The full title still names it, in any case.
		{"Statistical Models for Crop Yield Forecasting in Dry Regions fits a common model.", []string{"caps"}},
	} {
		got := namedDocs(x, tc.text)
		if len(got) != len(tc.want) || (len(got) > 0 && got[0] != tc.want[0]) {
			t.Errorf("%q: named %v, want %v", tc.text, got, tc.want)
		}
	}
}

func TestPaperMatcherDropsQuestionTopic(t *testing.T) {
	sources := []Source{
		{DocID: "a", Description: "Kestrel: Extending QRT with Columnar Caches"},
		{DocID: "b", Description: "Magpie: Query Rewriting for Analytical Workloads"},
	}
	x := buildPaperIndex(sources, nil)
	if got := namedDocs(x, "Caches for QRT queries."); len(got) != 1 {
		t.Fatalf("without the question the acronym names its paper: %v", got)
	}
	x.dropTopicNames("Which papers in my library speed up QRT?")
	if got := namedDocs(x, "Caches for QRT queries."); got != nil {
		t.Errorf("the question's topic must not name a paper: %v", got)
	}
	if got := namedDocs(x, "Kestrel caches columns."); len(got) != 1 {
		t.Errorf("the primary name must stay: %v", got)
	}
}

func TestPaperMatcherYearAfterEtAl(t *testing.T) {
	x := buildPaperIndex([]Source{{DocID: "a", Description: "Magpie: Query Rewriting for Analytical Workloads", Authors: "Ada Lovelace"}},
		map[string]db.DocumentOverview{"a": {PubYear: "2019"}})
	for text, want := range map[string]int{
		"Lovelace et al. (2019) rewrite queries.": 1,
		"Lovelace et al., 2019, rewrite queries.": 1,
		"Lovelace et al. rewrite queries.":        1,
		// The same author's paper of another year is another paper.
		"Lovelace et al. (2023) rewrite queries.": 0,
	} {
		if got := namedDocs(x, text); len(got) != want {
			t.Errorf("%q: named %v", text, got)
		}
	}
}

// The shape of a negative list answer: every item has a lead-in naming the
// paper it cites and mentions the asked-about runtime, whose acronym is in
// a third paper's title. None is a provenance violation.
func TestProvenanceNoFalseAlarmOnTopicAcronym(t *testing.T) {
	sources := topicSources()
	answer := &CitedAnswer{Parts: []AnswerPart{{
		Markdown: "- **Babbage et al. (2025), Magpie:** Rewrite queries for QRT-like engines, but could not evaluate it on QRT clusters {cite:0}.\n" +
			"- **Hopper et al. (2024), Heron:** Measure which index hints QRT accepts and found none that changes the plan {cite:1}.",
		References: []AnswerReference{
			{SourceIndex: 2, Quote: "We could not evaluate the rewriting on QRT clusters"},
			{SourceIndex: 3, Quote: "We measured which index hints QRT accepts"},
		},
	}}}
	x := buildPaperIndex(sources, topicOverviews())
	x.dropTopicNames("Which papers speed up QRT?")
	lines, blocks := layoutParts(answer)
	claims, _ := collectClaims(answer, lines, blocks, sources, x, true)
	for _, c := range claims {
		if c.prov != "" {
			t.Errorf("false alarm %s on %q", c.prov, c.text)
		}
	}

	// A claim crediting Kestrel by name through Magpie's text still is one.
	answer.Parts[0].Markdown = "- **Kestrel:** Was not evaluated on QRT clusters {cite:0}.\n" +
		"- **Hopper et al. (2024), Heron:** Measure which index hints QRT accepts {cite:1}."
	lines, blocks = layoutParts(answer)
	claims, _ = collectClaims(answer, lines, blocks, sources, x, true)
	if claims[0].prov != provenanceOtherPaper || claims[1].prov != "" {
		t.Errorf("provenance = %q / %q", claims[0].prov, claims[1].prov)
	}
}

// A sentence naming a work by its authors and year is about that work: it
// does not inherit the paper of the sentence before it.
func TestProvenanceAuthorYearSentenceDoesNotInherit(t *testing.T) {
	sources := topicSources()
	answer := &CitedAnswer{Parts: []AnswerPart{{
		Markdown: "Kestrel adds a columnar cache to the storage engine {cite:0}. Noether and Gauss (2021) describe shared yield records {cite:1}.",
		References: []AnswerReference{
			{SourceIndex: 1, Quote: "Kestrel adds a columnar cache layer to the storage engine"},
			{SourceIndex: 5, Quote: "Farms share yield records and fit a common model."},
		},
	}}}
	x := buildPaperIndex(sources, topicOverviews())
	lines, blocks := layoutParts(answer)
	claims, _ := collectClaims(answer, lines, blocks, sources, x, true)
	if len(claims) != 2 || claims[1].prov != "" {
		t.Fatalf("claims = %+v", claims)
	}

	// Without the author and year, the sentence is still about Kestrel.
	answer.Parts[0].Markdown = "Kestrel adds a columnar cache to the storage engine {cite:0}. It also describes shared yield records {cite:1}."
	lines, blocks = layoutParts(answer)
	claims, _ = collectClaims(answer, lines, blocks, sources, x, true)
	if claims[1].prov != provenanceOtherPaper {
		t.Fatalf("an inherited subject must still be checked: %q", claims[1].prov)
	}
}

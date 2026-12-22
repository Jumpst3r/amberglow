package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/llm"
	"github.com/Jumpst3r/amberglow/backend/rerank"
)

func relationTestSources() []Source {
	return []Source{
		{DocID: "a", FileName: "a.pdf", Description: "A replicated log", Text: "We present a consensus protocol that keeps a replicated log consistent."},
		{DocID: "b", FileName: "b.pdf", Text: "Consensus is out of scope; we rely on an existing coordination service."},
		{DocID: "a", FileName: "a.pdf", Text: "Our protocol elects a leader per term."},
		{DocID: "c", FileName: "c.pdf", Text: "We measure the latency of three consensus implementations."},
	}
}

type relationReply struct {
	Paper    int      `json:"paper"`
	Evidence string   `json:"evidence"`
	Answers  []string `json:"answers"`
	Relation string   `json:"relation"`
}

// doesItCriteria is a question's single criterion, met by a "yes".
var doesItCriteria = []relationCriterion{{Text: "does it", Wanted: "yes"}}

func fakeRelations(t *testing.T, papers []relationReply, err error) *[][]llm.Message {
	t.Helper()
	return fakeRelationsWith(t, doesItCriteria, papers, err)
}

func fakeRelationsWith(t *testing.T, criteria []relationCriterion, papers []relationReply, err error) *[][]llm.Message {
	t.Helper()
	var calls [][]llm.Message
	prev := relationsChat
	relationsChat = func(_ context.Context, messages []llm.Message, model string, _ ...llm.Option) (string, llm.Usage, error) {
		if model != relationsModel {
			t.Errorf("model = %q, want %q", model, relationsModel)
		}
		calls = append(calls, messages)
		if err != nil {
			return "", llm.Usage{}, err
		}
		b, _ := json.Marshal(map[string]any{"criteria": criteria, "papers": papers})
		return string(b), llm.Usage{}, nil
	}
	t.Cleanup(func() { relationsChat = prev })
	return &calls
}

func TestRelationPapersFollowPromptNumbering(t *testing.T) {
	overviews := map[string]db.DocumentOverview{"b": {Description: "Coordination-backed storage", Abstract: "A storage system."}}
	ids, papers := relationPapers(relationTestSources(), overviews)
	if strings.Join(ids, ",") != "a,b,c" {
		t.Fatalf("ids = %v, want first-seen order", ids)
	}
	if papers[0].Paper != 1 || len(papers[0].Passages) != 2 || papers[0].Title != "A replicated log" {
		t.Fatalf("paper 1 = %+v", papers[0])
	}
	if papers[1].Title != "Coordination-backed storage" || papers[1].Abstract != "A storage system." {
		t.Fatalf("paper 2 = %+v", papers[1])
	}
	if papers[2].Title != "c.pdf" {
		t.Fatalf("paper 3 title = %q, want the file name fallback", papers[2].Title)
	}
}

func TestLabelPaperRelationsOnlyForListAndSurvey(t *testing.T) {
	calls := fakeRelations(t, nil, nil)
	for _, intent := range []questionIntent{intentLookup, intentCompare} {
		if r := labelPaperRelations(context.Background(), "q", intent, relationTestSources(), nil, false); r != nil {
			t.Fatalf("%s: labels = %v, want none", intent, r)
		}
	}
	if len(*calls) != 0 {
		t.Fatalf("calls = %d, want none", len(*calls))
	}
}

func TestLabelPaperRelationsGuidance(t *testing.T) {
	calls := fakeRelationsWith(t, []relationCriterion{{Text: "implements consensus", Wanted: "yes"}}, []relationReply{
		{Paper: 1, Relation: "does", Evidence: "We present a consensus\nprotocol", Answers: []string{"yes"}},
		{Paper: 2, Relation: "mentions", Evidence: "we rely on an existing coordination service", Answers: []string{"no"}},
		{Paper: 3, Relation: "analyses", Answers: []string{"unclear"}},
		{Paper: 9, Relation: "does"},
		{Paper: 1, Relation: "bogus"},
	}, nil)
	r := labelPaperRelations(context.Background(), "which papers implement consensus?", intentListPapers, relationTestSources(), nil, false)
	if len(*calls) != 1 {
		t.Fatalf("calls = %d, want one batched call", len(*calls))
	}
	if !strings.Contains((*calls)[0][1].Content, "Our protocol elects a leader per term.") {
		t.Fatalf("the paper's passages must reach the call:\n%s", (*calls)[0][1].Content)
	}
	if len(r) != 3 || r["a"].relation != relationDoes || r["b"].relation != relationMentions || r["c"].relation != relationAnalyses {
		t.Fatalf("labels = %+v", r)
	}
	g := r.guidance(intentListPapers)
	if len(g) != 1 {
		t.Fatalf("guidance = %v", g)
	}
	for _, want := range []string{
		`- [Paper 1]: does (implements consensus: yes) "We present a consensus protocol"`,
		`- [Paper 2]: mentions (implements consensus: no) "we rely on an existing coordination service"`,
		"- [Paper 3]: analyses (implements consensus: unclear)",
		`List a paper labelled "mentions" only if its passages show it fits the question`,
		`Leave papers labelled "unrelated" out of the list.`,
	} {
		if !strings.Contains(g[0], want) {
			t.Errorf("guidance lacks %q:\n%s", want, g[0])
		}
	}
	if strings.Contains(g[0], "removed") || strings.Contains(g[0], `Leave papers labelled "mentions"`) {
		t.Errorf("a list answer may keep papers that mention the topic, and nothing is removed:\n%s", g[0])
	}
	if paperRelations(nil).guidance(intentListPapers) != nil {
		t.Error("no labels, no guidance")
	}
}

// The survey guidance holds an overview to the labels: only papers that do
// the thing are presented as addressing it.
func TestSurveyGuidanceKeepsPapersToTheirLabels(t *testing.T) {
	g := relationTestLabels().guidance(intentSurvey)
	if len(g) != 1 {
		t.Fatalf("guidance = %v", g)
	}
	for _, want := range []string{
		`- Present as answering the question only papers labelled "does".`,
		`- Describe a paper labelled "analyses" as analysing or measuring it, never as doing it.`,
		`- Never present a paper labelled "mentions" or "unrelated" as doing it, and do not cite its passages as evidence that it does.`,
	} {
		if !strings.Contains(g[0], want) {
			t.Errorf("survey guidance lacks %q:\n%s", want, g[0])
		}
	}
	if strings.Contains(g[0], "out of the list") {
		t.Error("an overview has no list to leave papers out of")
	}
}

func TestLabelPaperRelationsFailureGivesNoLabels(t *testing.T) {
	fakeRelations(t, nil, errors.New("provider down"))
	if r := labelPaperRelations(context.Background(), "q", intentSurvey, relationTestSources(), nil, false); r != nil {
		t.Fatalf("labels = %v, want none after a failure", r)
	}
}

func TestPaperRelationsCanBeTurnedOff(t *testing.T) {
	t.Setenv("PAPER_RELATIONS", "off")
	calls := fakeRelations(t, nil, nil)
	if r := labelPaperRelations(context.Background(), "q", intentListPapers, relationTestSources(), nil, false); r != nil || len(*calls) != 0 {
		t.Fatalf("PAPER_RELATIONS=off must skip the call (calls=%d)", len(*calls))
	}
}

func relationTestLabels() paperRelations {
	return paperRelations{
		"a": {paper: 1, relation: relationDoes},
		"b": {paper: 2, relation: relationMentions},
		"c": {paper: 3, relation: relationAnalyses},
	}
}

func relationTestMetadata() map[string]db.DocumentOverview {
	return map[string]db.DocumentOverview{
		"a": {Description: "A replicated log", Authors: "Ada Lovelace, Alan Turing", Venue: "Symposium on Operating Systems", PubYear: "2019"},
		"b": {Description: "Coordination-backed storage", Authors: "Grace Hopper", Venue: "Conference on Databases", PubYear: "2021"},
	}
}

func TestRelationPapersCarryMetadata(t *testing.T) {
	sources := append(relationTestSources(), Source{
		DocID: "external:10.1000/x", External: true, Description: "A compiler pass",
		Authors: "Barbara Liskov", Version: "2020", Venue: "Compiler Construction", DOI: "10.1000/x", Text: "An abstract.",
	})
	sources[3].Authors = "Edsger Dijkstra"
	sources[3].Version = "2018"
	_, papers := relationPapers(sources, relationTestMetadata())
	if len(papers) != 4 {
		t.Fatalf("papers = %d", len(papers))
	}
	a := papers[0]
	if a.Authors != "Ada Lovelace, Alan Turing" || a.Venue != "Symposium on Operating Systems" || a.Year != "2019" {
		t.Fatalf("paper 1 metadata = %+v", a)
	}
	if c := papers[2]; c.Authors != "Edsger Dijkstra" || c.Year != "2018" || c.Venue != "" {
		t.Fatalf("paper 3 must fall back to the source's own metadata: %+v", c)
	}
	if e := papers[3]; e.Authors != "Barbara Liskov" || e.Year != "2020" || e.Venue != "Compiler Construction" || e.DOI != "10.1000/x" {
		t.Fatalf("external paper metadata = %+v", e)
	}
}

func TestRelationAuthorsAreCapped(t *testing.T) {
	var names []string
	for i := 0; i < 12; i++ {
		names = append(names, "Author "+string(rune('A'+i)))
	}
	for _, sep := range []string{", ", "; ", " and "} {
		got := relationAuthors(strings.Join(names, sep))
		want := strings.Join(names[:maxRelationAuthors], ", ") + " et al."
		if got != want {
			t.Errorf("sep %q: authors = %q, want %q", sep, got, want)
		}
	}
	if got := relationAuthors("Ada Lovelace and Alan Turing"); got != "Ada Lovelace and Alan Turing" {
		t.Errorf("a short list is kept as it is: %q", got)
	}
}

// A question about who wrote the papers is judged from the metadata: the
// call receives it, and a paper whose passages never name the author can
// still be labelled "does".
func TestRelationsMetadataReachesTheCall(t *testing.T) {
	calls := fakeRelationsWith(t, []relationCriterion{{Text: "is written by Grace Hopper", Wanted: "yes"}}, []relationReply{
		{Paper: 1, Relation: "unrelated", Evidence: "Ada Lovelace, Alan Turing", Answers: []string{"no"}},
		{Paper: 2, Relation: "does", Evidence: "Grace Hopper", Answers: []string{"yes"}},
		{Paper: 3, Relation: "unrelated", Answers: []string{"no"}},
	}, nil)
	r := labelPaperRelations(context.Background(), "which papers did Grace Hopper write?", intentListPapers, relationTestSources(), relationTestMetadata(), false)
	if len(*calls) != 1 {
		t.Fatalf("calls = %d", len(*calls))
	}
	user := (*calls)[0][1].Content
	for _, want := range []string{`"authors":"Grace Hopper"`, `"venue":"Conference on Databases"`, `"year":"2021"`} {
		if !strings.Contains(user, want) {
			t.Errorf("the call lacks %s:\n%s", want, user)
		}
	}
	if !strings.Contains((*calls)[0][0].Content, "answered from the metadata") {
		t.Error("the prompt must say bibliographic questions are answered from the metadata")
	}
	if r["b"].relation != relationDoes {
		t.Fatalf("a metadata-only match must keep its \"does\" label: %+v", r["b"])
	}
	if r["a"].relation != relationUnrelated {
		t.Fatalf("a metadata mismatch with its evidence stays \"unrelated\": %+v", r["a"])
	}
	if _, ok := r["c"]; ok {
		t.Fatalf("\"unrelated\" without evidence is no label: %+v", r["c"])
	}
	if !strings.Contains(r.guidance(intentListPapers)[0], `- [Paper 2]: does (is written by Grace Hopper: yes) "Grace Hopper"`) {
		t.Errorf("guidance = %s", r.guidance(intentListPapers)[0])
	}
}

// A list answer is no longer held to the labels after it is written: the
// step that reviews the saved answer is the claim–quote check alone, and an
// item citing only a paper labelled "mentions" stays.
func TestListAnswerKeepsMentionItems(t *testing.T) {
	t.Setenv("ATTRIBUTION_CHECK", "off")
	answer := &CitedAnswer{Parts: []AnswerPart{{
		Markdown: "- A replicated log protocol {cite:0}.\n- A storage system on a coordination service {cite:1}.",
		References: []AnswerReference{
			{SourceIndex: 1, Quote: "We present a consensus protocol"},
			{SourceIndex: 2, Quote: "we rely on an existing coordination service"},
		},
	}}}
	if got := checkClaimSupport(context.Background(), "which papers implement consensus?", answer, relationTestSources()); got != answer {
		t.Fatalf("the answer must be kept as written: %+v", got)
	}
}

// Generic papers for a question with a negated criterion: "which caching
// papers avoid locks?". Paper 1 caches without locks, paper 2 caches with
// locks, paper 3 is about something else, paper 4 never says how it works.
func negatedCriterionSources() []Source {
	return []Source{
		{DocID: "lockfree", FileName: "lockfree.pdf", Description: "A lock-free cache", Score: 0.9, Text: "Our cache coordinates readers with atomic version counters instead of locks."},
		{DocID: "locked", FileName: "locked.pdf", Description: "A sharded cache", Score: 0.8, Text: "Each shard of the cache is guarded by a reader-writer lock."},
		{DocID: "graphs", FileName: "graphs.pdf", Description: "Graph partitioning at scale", Score: 0.2, Text: "We partition large graphs across machines."},
		{DocID: "vague", FileName: "vague.pdf", Description: "Caching for the edge", Score: 0.3, Text: "Caching at the edge lowers latency for mobile clients."},
		{DocID: "survey", FileName: "survey.pdf", Description: "Notes on caches", Score: 0.25, Text: "Caches are everywhere."},
	}
}

var negatedCriteria = []relationCriterion{{Text: "is about caching", Wanted: "yes"}, {Text: "uses locks", Wanted: "no"}}

// The criteria carry the question's parts, the negated one wanted "no", and
// the label is derived from the answers: the paper that caches without
// locks is "does", the one that uses locks is not, and one whose text does
// not tell is left unlabelled.
func TestRelationsNegatedCriterion(t *testing.T) {
	calls := fakeRelationsWith(t, negatedCriteria, []relationReply{
		{Paper: 1, Relation: "does", Evidence: "atomic version counters instead of locks", Answers: []string{"yes", "no"}},
		{Paper: 2, Relation: "does", Evidence: "guarded by a reader-writer lock", Answers: []string{"yes", "yes"}},
		{Paper: 3, Relation: "unrelated", Evidence: "We partition large graphs", Answers: []string{"no", "unclear"}},
		{Paper: 4, Relation: "does", Evidence: "Caching at the edge lowers latency", Answers: []string{"yes", "unclear"}},
		{Paper: 5, Relation: "unrelated", Evidence: "Caches are everywhere.", Answers: []string{"yes", "unclear"}},
	}, nil)
	r := labelPaperRelations(context.Background(), "which caching papers avoid locks?", intentListPapers, negatedCriterionSources(), nil, false)
	if len(*calls) != 1 {
		t.Fatalf("calls = %d", len(*calls))
	}
	if !strings.Contains((*calls)[0][0].Content, `"uses locks" (no)`) {
		t.Error("the prompt must show a negated criterion stated positively and wanted \"no\"")
	}
	if l := r["lockfree"]; l.relation != relationDoes || l.checks != "is about caching: yes; uses locks: no" {
		t.Fatalf("lock-free paper = %+v, want does", l)
	}
	if _, ok := r["locked"]; ok {
		t.Fatalf("a paper that uses locks cannot be \"does\": %+v", r["locked"])
	}
	if l := r["graphs"]; l.relation != relationUnrelated {
		t.Fatalf("the off-topic paper = %+v, want unrelated (a criterion failed, with evidence)", l)
	}
	if _, ok := r["vague"]; ok {
		t.Fatalf("\"does\" with a criterion unclear is no label: %+v", r["vague"])
	}
	if _, ok := r["survey"]; ok {
		t.Fatalf("\"unrelated\" with nothing failed is no label: %+v", r["survey"])
	}
	g := r.guidance(intentListPapers)[0]
	if !strings.Contains(g, `- [Paper 1]: does (is about caching: yes; uses locks: no) "atomic version counters instead of locks"`) {
		t.Errorf("guidance = %s", g)
	}
	if strings.Contains(g, "[Paper 2]") || strings.Contains(g, "[Paper 4]") {
		t.Errorf("dropped labels reach the guidance:\n%s", g)
	}
}

// A label that contradicts the labeller's own answers is no label: the
// paper that meets every criterion is not "unrelated" (whatever reason it
// gave), and one that fails a criterion is not "does".
func TestRelationsContradictionIsNoLabel(t *testing.T) {
	fakeRelationsWith(t, negatedCriteria, []relationReply{
		{Paper: 1, Relation: "unrelated", Evidence: "atomic version counters instead of locks", Answers: []string{"yes", "no"}},
		{Paper: 2, Relation: "does", Evidence: "guarded by a reader-writer lock", Answers: []string{"yes", "yes"}},
		{Paper: 3, Relation: "mentions", Evidence: "We partition large graphs", Answers: []string{"yes", "no"}},
	}, nil)
	_, papers := relationPapers(negatedCriterionSources(), nil)
	ids := []string{"lockfree", "locked", "graphs", "vague", "survey"}
	res, err := requestPaperRelations(context.Background(), "which caching papers avoid locks?", ids, papers)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.labels) != 0 {
		t.Fatalf("labels = %+v, want none", res.labels)
	}
	for _, id := range []string{"lockfree", "locked", "graphs"} {
		if res.downgraded[id] != downgradeContradiction {
			t.Errorf("%s: downgrade = %q, want contradiction", id, res.downgraded[id])
		}
	}
	if res.given["lockfree"] != relationUnrelated || res.given["locked"] != relationDoes {
		t.Errorf("given = %v", res.given)
	}
}

// "unrelated" for a paper retrieval ranked high is no label: its best
// passage clears the strong line, or it is among the best-ranked papers.
func TestRelationsHighScoringPaperIsNeverUnrelated(t *testing.T) {
	sources := negatedCriterionSources()
	var replies []relationReply
	for i, s := range sources {
		replies = append(replies, relationReply{Paper: i + 1, Relation: "unrelated", Evidence: s.Description, Answers: []string{"no", "unclear"}})
	}
	fakeRelationsWith(t, negatedCriteria, replies, nil)
	ids, papers := relationPapers(sources, nil)
	protectRelationPapers(papers, false)
	res, err := requestPaperRelations(context.Background(), "which caching papers avoid locks?", ids, papers)
	if err != nil {
		t.Fatal(err)
	}
	// The three best-ranked papers (0.9, 0.8, 0.3) are protected; the two
	// below them keep their label.
	for _, id := range []string{"lockfree", "locked", "vague"} {
		if res.downgraded[id] != downgradeHighScore {
			t.Errorf("%s: downgrade = %q, want high_score", id, res.downgraded[id])
		}
	}
	for _, id := range []string{"graphs", "survey"} {
		if res.labels[id].relation != relationUnrelated {
			t.Errorf("%s: label = %+v, want unrelated", id, res.labels[id])
		}
	}

	// Past the top three, a paper whose best passage clears the reranker's
	// strong line is protected too.
	defer rerank.SetConfiguredForTest(true)()
	many := append([]Source(nil), sources...)
	for i := range 3 {
		many = append([]Source{{DocID: fmt.Sprintf("top%d", i), FileName: "t.pdf", Score: 0.95, Text: "A passage."}}, many...)
	}
	_, papers = relationPapers(many, nil)
	protectRelationPapers(papers, false)
	for _, p := range papers {
		want := p.best >= minimumAnswerEvidenceScore || strings.HasPrefix(p.Title, "t.pdf")
		if p.protected != want {
			t.Errorf("%s (best %.2f): protected = %v, want %v", p.Title, p.best, p.protected, want)
		}
	}
}

// A "does" label needs evidence found in the text the paper was given; an
// extract the labeller made up is no label.
func TestRelationsEvidenceMustBeVerbatim(t *testing.T) {
	fakeRelationsWith(t, negatedCriteria, []relationReply{
		{Paper: 1, Relation: "does", Evidence: "a cache that never takes a mutex", Answers: []string{"yes", "no"}},
	}, nil)
	_, papers := relationPapers(negatedCriterionSources(), nil)
	res, err := requestPaperRelations(context.Background(), "q", []string{"lockfree", "locked", "graphs", "vague", "survey"}, papers[:1])
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := res.labels["lockfree"]; ok || res.downgraded["lockfree"] != downgradeNoEvidence {
		t.Fatalf("labels = %+v, downgraded = %v, want no_evidence", res.labels, res.downgraded)
	}
}

func TestDeriveRelation(t *testing.T) {
	cases := []struct {
		rel       paperRelation
		verdict   criteriaVerdict
		found     bool
		protected bool
		want      paperRelation
		why       relationDowngrade
	}{
		{relationDoes, verdictMeets, true, false, relationDoes, downgradeNone},
		{relationDoes, verdictNone, true, false, relationDoes, downgradeNone},
		{relationDoes, verdictFails, true, false, "", downgradeContradiction},
		{relationDoes, verdictUnclear, true, false, "", downgradeUnclear},
		{relationDoes, verdictMeets, false, false, "", downgradeNoEvidence},
		{relationUnrelated, verdictFails, true, false, relationUnrelated, downgradeNone},
		{relationUnrelated, verdictFails, true, true, "", downgradeHighScore},
		{relationUnrelated, verdictMeets, true, false, "", downgradeContradiction},
		{relationUnrelated, verdictUnclear, true, false, "", downgradeUnclear},
		{relationUnrelated, verdictFails, false, false, "", downgradeNoEvidence},
		{relationMentions, verdictMeets, true, false, "", downgradeContradiction},
		{relationMentions, verdictFails, false, true, relationMentions, downgradeNone},
		{relationAnalyses, verdictMeets, false, true, relationAnalyses, downgradeNone},
	}
	for _, c := range cases {
		got, why := deriveRelation(c.rel, c.verdict, c.found, c.protected)
		if got != c.want || why != c.why {
			t.Errorf("deriveRelation(%s, %d, %v, %v) = %q, %q; want %q, %q", c.rel, c.verdict, c.found, c.protected, got, why, c.want, c.why)
		}
	}
	if v := criteriaVerdictOf(negatedCriteria, []string{"yes"}); v != verdictUnclear {
		t.Errorf("a missing answer is unclear, got %d", v)
	}
}

// The labeller reads the abstract as far as the answer prompt shows it,
// and a paper's best passages first.
func TestRelationPapersReadWhatTheAnswerReads(t *testing.T) {
	long := strings.Repeat("word ", 150) + "The approach replicates every write to a second machine."
	overviews := map[string]db.DocumentOverview{"a": {Description: "A replicated store", Abstract: long}}
	_, papers := relationPapers([]Source{
		{DocID: "a", Score: 0.3, Text: "A weak passage."},
		{DocID: "a", Score: 0.9, Text: "The strongest passage."},
	}, overviews)
	if !strings.Contains(papers[0].Abstract, "replicates every write") {
		t.Errorf("the abstract is cut before the answer prompt cuts it: %q", papers[0].Abstract)
	}
	header := paperHeader(overviews["a"], Source{})
	if !strings.Contains(header, "replicates every write") {
		t.Errorf("the answer prompt's header must show the same abstract: %q", header)
	}
	if papers[0].Passages[0] != "The strongest passage." {
		t.Errorf("passages = %q, want the best first", papers[0].Passages)
	}
}

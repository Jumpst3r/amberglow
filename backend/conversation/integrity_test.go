package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/llm"
)

// Two database papers. Calvin's related work describes Spanner, its
// bibliography lists it, and its body describes Calvin itself.
func integritySources() []Source {
	return []Source{
		{DocID: "spanner", Description: "Spanner: Google's Globally Distributed Database", Authors: "James C. Corbett, Jeffrey Dean", Role: roleBody,
			Text: "Spanner assigns globally meaningful commit timestamps to transactions using the TrueTime API, which exposes clock uncertainty to the database."},
		{DocID: "calvin", Description: "Calvin: Fast Distributed Transactions for Partitioned Database Systems", Authors: "Alexander Thomson, Daniel J. Abadi", Role: roleRelatedWork,
			Text: "Spanner orders transactions with synchronized atomic clocks and GPS receivers across datacenters."},
		{DocID: "calvin", Description: "Calvin: Fast Distributed Transactions for Partitioned Database Systems", Authors: "Alexander Thomson, Daniel J. Abadi", Role: roleBody,
			Text: "Calvin uses a deterministic locking protocol so that replicas agree on the order of transactions before executing them."},
		{DocID: "calvin", Description: "Calvin: Fast Distributed Transactions for Partitioned Database Systems", Authors: "Alexander Thomson, Daniel J. Abadi", Role: roleReferences,
			Text: "[31] J. C. Corbett et al. Spanner: Google's globally distributed database. In OSDI, 2012."},
	}
}

func integrityOverviewsFixture() map[string]db.DocumentOverview {
	return map[string]db.DocumentOverview{
		"spanner": {Description: "Spanner: Google's Globally Distributed Database", Abstract: "Spanner is a globally distributed database that shards data across many sets of Paxos state machines."},
		"calvin":  {Description: "Calvin: Fast Distributed Transactions for Partitioned Database Systems", Abstract: "Calvin is a transaction scheduling and replication layer that orders transactions deterministically before executing them."},
	}
}

const (
	calvinRelatedQuote = "Spanner orders transactions with synchronized atomic clocks"
	calvinBodyQuote    = "replicas agree on the order of transactions before executing them"
	calvinBibQuote     = "Spanner: Google's globally distributed database. In OSDI, 2012."
	spannerOwnQuote    = "assigns globally meaningful commit timestamps to transactions using the TrueTime API"
)

// creditedThroughOther is failure shape a): a list item about Spanner cites
// Calvin's related work describing it.
func creditedThroughOther() *CitedAnswer {
	return &CitedAnswer{TLDR: "Spanner and Calvin order transactions differently.", Parts: []AnswerPart{{
		Markdown: "- **Spanner** orders transactions with synchronized clocks {cite:0}.\n- **Calvin** agrees on the order of transactions before executing them {cite:1}.",
		References: []AnswerReference{
			{SourceIndex: 2, Quote: calvinRelatedQuote},
			{SourceIndex: 3, Quote: calvinBodyQuote},
		},
	}}}
}

// firstPassReply is what the fake first pass answers.
type firstPassReply struct {
	Verdicts []verdictReply   `json:"verdicts"`
	Moves    []map[string]any `json:"moves"`
	Recite   []map[string]any `json:"recite"`
}

func fakeFirstPass(t *testing.T, reply firstPassReply) *[]claimInput {
	t.Helper()
	var sent []claimInput
	prev := attributionChat
	attributionChat = func(_ context.Context, messages []llm.Message, _ string, _ ...llm.Option) (string, llm.Usage, error) {
		_, payload, _ := strings.Cut(messages[1].Content, "Claims (JSON):\n")
		var in struct {
			Claims []claimInput `json:"claims"`
		}
		if err := json.Unmarshal([]byte(payload), &in); err != nil {
			t.Errorf("first pass input: %v", err)
		}
		sent = in.Claims
		if reply.Moves == nil {
			reply.Moves = []map[string]any{}
		}
		if reply.Recite == nil {
			reply.Recite = []map[string]any{}
		}
		b, _ := json.Marshal(reply)
		return string(b), llm.Usage{}, nil
	}
	t.Cleanup(func() { attributionChat = prev })
	return &sent
}

// noSummaryCall fails the test if the summary is rewritten.
func noSummaryCall(t *testing.T) {
	t.Helper()
	prev := summaryChat
	summaryChat = func(context.Context, []llm.Message, string, ...llm.Option) (string, llm.Usage, error) {
		t.Error("the summary must not be rewritten")
		return "", llm.Usage{}, errors.New("unexpected")
	}
	t.Cleanup(func() { summaryChat = prev })
}

func fakeSummary(t *testing.T, tldr string, err error) *[]string {
	t.Helper()
	var calls []string
	prev := summaryChat
	summaryChat = func(_ context.Context, messages []llm.Message, model string, _ ...llm.Option) (string, llm.Usage, error) {
		if model != summaryModel {
			t.Errorf("summary model = %q", model)
		}
		calls = append(calls, messages[1].Content)
		if err != nil {
			return "", llm.Usage{}, err
		}
		b, _ := json.Marshal(map[string]string{"tldr": tldr})
		return string(b), llm.Usage{}, nil
	}
	t.Cleanup(func() { summaryChat = prev })
	return &calls
}

func runBody(t *testing.T, answer *CitedAnswer) (*CitedAnswer, attributionOutcome) {
	t.Helper()
	x := buildPaperIndex(integritySources(), integrityOverviewsFixture())
	return reviseAnswerBody(context.Background(), "How do these databases order transactions?", answer, integritySources(), x)
}

// a) The provenance rule flags the claim, sends Spanner's own passage, and
// the claim is re-cited to it.
func TestProvenanceRecitesToOwnText(t *testing.T) {
	sent := fakeFirstPass(t, firstPassReply{
		Verdicts: []verdictReply{{ID: 0, Verdict: "supported"}, {ID: 1, Verdict: "supported"}},
		Recite:   []map[string]any{{"id": 0, "passage": 0, "quote": spannerOwnQuote}},
	})
	judged := fakeSecondJudge(t, nil, nil)
	got, o := runBody(t, creditedThroughOther())

	in := *sent
	if in[0].Provenance == "" || len(in[0].OwnText) != 1 || !strings.Contains(in[0].OwnText[0].Text, "TrueTime") {
		t.Fatalf("claim 0 must be sent as a violation with Spanner's own passage: %+v", in[0])
	}
	if in[1].Provenance != "" {
		t.Fatalf("claim 1 cites its own paper: %+v", in[1])
	}
	if in[0].Evidence[0].Kind != "related work" {
		t.Errorf("evidence kind = %q", in[0].Evidence[0].Kind)
	}
	if len(*judged) != 1 || len((*judged)[0]) != 1 || (*judged)[0][0].Edit != "recite" || (*judged)[0][0].NewEvidence == nil {
		t.Fatalf("the re-citation must be re-judged: %+v", *judged)
	}
	p := got.Parts[0]
	want := "- **Spanner** orders transactions with synchronized clocks {cite:1}.\n- **Calvin** agrees on the order of transactions before executing them {cite:0}."
	if p.Markdown != want {
		t.Fatalf("markdown = %q\nwant %q", p.Markdown, want)
	}
	if len(p.References) != 2 || p.References[1].SourceIndex != 1 || p.References[1].Quote != spannerOwnQuote {
		t.Fatalf("references = %+v", p.References)
	}
	if o.provViolations != 1 || o.provRecited != 1 || o.judgeConfirmed != 1 {
		t.Fatalf("outcome = %+v", o)
	}
	if !answerGrounds(mustJSON(got), integritySources(), nil) {
		t.Fatal("the re-cited answer must verify")
	}
}

// a) A re-citation whose quote is not in the passage is not taken; a
// correction that still credits Spanner through Calvin's text is turned
// down. The claim is Spanner's only mention: it is kept as Calvin's
// account, and goes only when the second judge says Spanner does not
// belong in the answer.
func TestProvenanceRemovesWhenNoOwnSupport(t *testing.T) {
	first := func() {
		fakeFirstPass(t, firstPassReply{
			Verdicts: []verdictReply{
				{ID: 0, Verdict: "supported", Corrected: "Spanner orders transactions with atomic clocks {cite:0}."},
				{ID: 1, Verdict: "supported"},
			},
			Recite: []map[string]any{{"id": 0, "passage": 0, "quote": "Spanner orders transactions with clocks it synchronises itself"}},
		})
	}
	first()
	fakeSecondJudge(t, nil, nil)
	got, o := runBody(t, creditedThroughOther())
	want := "- According to Calvin, “Spanner orders transactions with synchronized atomic clocks” {cite:0}.\n- **Calvin** agrees on the order of transactions before executing them {cite:1}."
	if got.Parts[0].Markdown != want {
		t.Fatalf("markdown = %q\nwant %q", got.Parts[0].Markdown, want)
	}
	if o.keptReported != 1 || o.provRemoved != 0 || o.correctionsRejected[rejectProvenance] != 1 || o.correctionsRejected["recite_unverified"] != 1 {
		t.Fatalf("outcome = %+v", o)
	}
	if !answerGrounds(mustJSON(got), integritySources(), nil) {
		t.Fatal("the kept answer must verify")
	}

	first()
	fakeJudge(t, removeLastMentions, nil)
	got, o = runBody(t, creditedThroughOther())
	want = "- **Calvin** agrees on the order of transactions before executing them {cite:0}."
	if got.Parts[0].Markdown != want || len(got.Parts[0].References) != 1 {
		t.Fatalf("markdown = %q", got.Parts[0].Markdown)
	}
	if o.provRemoved != 1 || o.removedConfirmed != 1 || o.removedUnconfirmed != 0 {
		t.Fatalf("outcome = %+v", o)
	}
}

// a) The attributed form is accepted.
func TestProvenanceAttributedRewrite(t *testing.T) {
	fakeFirstPass(t, firstPassReply{Verdicts: []verdictReply{
		{ID: 0, Verdict: "supported", Corrected: "Calvin notes that Spanner orders transactions with synchronized atomic clocks {cite:0}."},
		{ID: 1, Verdict: "supported"},
	}})
	fakeSecondJudge(t, nil, nil)
	got, o := runBody(t, creditedThroughOther())
	if !strings.HasPrefix(got.Parts[0].Markdown, "- Calvin notes that Spanner orders transactions with synchronized atomic clocks {cite:0}.") {
		t.Fatalf("markdown = %q", got.Parts[0].Markdown)
	}
	if o.provAttributed != 1 {
		t.Fatalf("outcome = %+v", o)
	}
}

// a) A bibliography entry backs only bibliographic facts; a correction
// that credits Spanner "via Calvin's bibliography" is turned down.
func TestProvenanceBibliographyBacksOnlyBibliographicFacts(t *testing.T) {
	answer := &CitedAnswer{Parts: []AnswerPart{{
		Markdown: "Spanner shards data across datacenters {cite:0}. Spanner appeared at OSDI in 2012 {cite:0}. Calvin orders transactions before executing them {cite:1}.",
		References: []AnswerReference{
			{SourceIndex: 4, Quote: calvinBibQuote},
			{SourceIndex: 3, Quote: calvinBodyQuote},
		},
	}}}
	sent := fakeFirstPass(t, firstPassReply{Verdicts: []verdictReply{
		{ID: 0, Verdict: "supported", Corrected: "Calvin's bibliography lists Spanner as sharding data across datacenters {cite:0}."},
		{ID: 1, Verdict: "supported"},
		{ID: 2, Verdict: "supported"},
	}})
	fakeSecondJudge(t, nil, nil)
	got, o := runBody(t, answer)
	if (*sent)[0].Provenance == "" || (*sent)[1].Provenance != "" {
		t.Fatalf("only the non-bibliographic claim is a violation: %q / %q", (*sent)[0].Provenance, (*sent)[1].Provenance)
	}
	want := "Spanner appeared at OSDI in 2012 {cite:0}. Calvin orders transactions before executing them {cite:1}."
	if got.Parts[0].Markdown != want {
		t.Fatalf("markdown = %q\nwant %q", got.Parts[0].Markdown, want)
	}
	if o.provRemoved != 1 || o.correctionsRejected[rejectProvenance] != 1 {
		t.Fatalf("outcome = %+v", o)
	}
}

// a) A claim that names no paper itself takes its subject from the list
// item's lead-in.
func TestProvenanceInheritsSubjectFromLeadIn(t *testing.T) {
	answer := &CitedAnswer{Parts: []AnswerPart{{
		Markdown: "- **Spanner:** Transactions are ordered with synchronized clocks {cite:0}.\n- **Calvin:** Replicas agree on an order first {cite:1}.",
		References: []AnswerReference{
			{SourceIndex: 2, Quote: calvinRelatedQuote},
			{SourceIndex: 3, Quote: calvinBodyQuote},
		},
	}}}
	sent := fakeFirstPass(t, firstPassReply{Verdicts: []verdictReply{{ID: 0, Verdict: "supported"}, {ID: 1, Verdict: "supported"}}})
	fakeJudge(t, removeLastMentions, nil)
	got, _ := runBody(t, answer)
	if (*sent)[0].Provenance == "" || (*sent)[1].Provenance != "" {
		t.Fatalf("provenance = %q / %q", (*sent)[0].Provenance, (*sent)[1].Provenance)
	}
	if got.Parts[0].Markdown != "- **Calvin:** Replicas agree on an order first {cite:0}." {
		t.Fatalf("markdown = %q", got.Parts[0].Markdown)
	}
}

// Attribution in the sentence itself is no violation.
func TestProvenanceAcceptsAttributedSentence(t *testing.T) {
	answer := &CitedAnswer{Parts: []AnswerPart{{
		Markdown:   "Calvin notes that Spanner orders transactions with atomic clocks {cite:0}.",
		References: []AnswerReference{{SourceIndex: 2, Quote: calvinRelatedQuote}},
	}}}
	sent := fakeFirstPass(t, firstPassReply{Verdicts: []verdictReply{{ID: 0, Verdict: "supported"}}})
	got, o := runBody(t, answer)
	if (*sent)[0].Provenance != "" || got != answer || o.provViolations != 0 {
		t.Fatalf("an attributed sentence is no violation: %+v", o)
	}
}

// b) A correction that drops the paper the item is about is turned down,
// and the claim removed once the second judge says the paper goes.
func TestCorrectionMustKeepItsPaper(t *testing.T) {
	answer := &CitedAnswer{Parts: []AnswerPart{{
		Markdown: "- Spanner replicates data with a single leader {cite:0}.\n- Calvin orders transactions before executing them {cite:1}.",
		References: []AnswerReference{
			{SourceIndex: 1, Quote: spannerOwnQuote},
			{SourceIndex: 3, Quote: calvinBodyQuote},
		},
	}}}
	fakeFirstPass(t, firstPassReply{Verdicts: []verdictReply{
		{ID: 0, Verdict: "contradicted", Corrected: "The paper finds that commit timestamps come from the TrueTime API {cite:0}."},
		{ID: 1, Verdict: "supported"},
	}})
	fakeJudge(t, removeLastMentions, nil)
	got, o := runBody(t, answer)
	if got.Parts[0].Markdown != "- Calvin orders transactions before executing them {cite:0}." {
		t.Fatalf("markdown = %q", got.Parts[0].Markdown)
	}
	if o.correctionsRejected[rejectNamesChanged] != 1 || o.removed != 1 {
		t.Fatalf("outcome = %+v", o)
	}
}

func TestConstrainCorrectionReasons(t *testing.T) {
	x := buildPaperIndex(integritySources(), nil)
	refs := []AnswerReference{
		{SourceIndex: 1, Quote: spannerOwnQuote},
		{SourceIndex: 3, Quote: calvinBodyQuote},
		{SourceIndex: 2, Quote: calvinRelatedQuote},
	}
	spanner := x.byDoc["spanner"]
	claim := attributionClaim{
		cites: []int{0}, text: "Spanner replicates data with a single leader {cite:0}.",
		own: map[int]bool{spanner: true}, subject: map[int]bool{spanner: true}, quoted: map[int]bool{spanner: true},
	}
	for _, tc := range []struct {
		corrected, want, text string
	}{
		{"", rejectEmpty, ""},
		{"Spanner assigns\ncommit timestamps {cite:0}.", rejectMultiline, ""},
		{"## Spanner {cite:0}", rejectStructure, ""},
		{"- Spanner assigns timestamps {cite:0}.", rejectStructure, ""},
		{"Spanner assigns timestamps " + strings.Repeat("and more ", 20) + "{cite:0}.", rejectTooLong, ""},
		{"Spanner assigns commit timestamps.", rejectNoMarker, ""},
		{"Spanner assigns commit timestamps {cite:0}{cite:1}.", rejectForeignMarker, ""},
		{"The system assigns commit timestamps {cite:0}.", rejectNamesChanged, ""},
		{"Spanner, like Calvin, assigns commit timestamps {cite:0}.", rejectNamesChanged, ""},
		// A marker past the part's references points at nothing: dropped.
		{"Spanner assigns commit timestamps {cite:0}{cite:9}.", "", "Spanner assigns commit timestamps {cite:0}."},
		{"Spanner assigns commit timestamps [cite: 0].", "", "Spanner assigns commit timestamps {cite:0}."},
	} {
		got, reason := constrainCorrection(tc.corrected, claim, len(refs), x, refs, integritySources(), false, true)
		if reason != tc.want || got != tc.text {
			t.Errorf("%q: got %q (%q), want %q (%q)", tc.corrected, got, reason, tc.text, tc.want)
		}
	}
	// Provenance: a rewrite citing Calvin's text for Spanner is turned down.
	other := attributionClaim{
		cites: []int{2}, text: "Spanner orders transactions with clocks {cite:2}.",
		own: map[int]bool{spanner: true}, subject: map[int]bool{spanner: true}, quoted: map[int]bool{x.byDoc["calvin"]: true},
	}
	if _, reason := constrainCorrection("Spanner orders transactions with atomic clocks {cite:2}.", other, len(refs), x, refs, integritySources(), true, true); reason != rejectProvenance {
		t.Errorf("reason = %q, want provenance", reason)
	}
	if got, reason := constrainCorrection("Calvin notes that Spanner uses atomic clocks {cite:2}.", other, len(refs), x, refs, integritySources(), true, true); reason != "" {
		t.Errorf("the attributed form must pass: %q (%q)", got, reason)
	}
	if _, reason := constrainCorrection("Calvin notes that Spanner uses atomic clocks {cite:2}.", other, len(refs), x, refs, integritySources(), false, true); reason != rejectNamesChanged {
		t.Errorf("only an attributed rewrite may add the quoted paper: %q", reason)
	}
	table := claim
	table.table = true
	if _, reason := constrainCorrection("Spanner assigns timestamps {cite:0}.", table, len(refs), x, refs, integritySources(), false, true); reason != rejectTable {
		t.Errorf("reason = %q, want table", reason)
	}
}

// d) A citation on the wrong sentence moves to the one its quote supports.
func TestCitationMovesToNeighbour(t *testing.T) {
	for _, tc := range []struct {
		name, md, to, want string
	}{{
		name: "previous",
		md:   "Calvin orders transactions before running them. Its throughput scales linearly {cite:0}.",
		to:   "previous",
		want: "Calvin orders transactions before running them {cite:0}. Its throughput scales linearly.",
	}, {
		name: "next keeps its own marker",
		md:   "Calvin scales linearly {cite:0}. Replicas agree on an order before executing {cite:1}.",
		to:   "next",
		want: "Calvin scales linearly. Replicas agree on an order before executing {cite:1}{cite:0}.",
	}} {
		t.Run(tc.name, func(t *testing.T) {
			answer := &CitedAnswer{Parts: []AnswerPart{{Markdown: tc.md, References: []AnswerReference{
				{SourceIndex: 3, Quote: calvinBodyQuote},
				{SourceIndex: 3, Quote: "Calvin uses a deterministic locking protocol"},
			}}}}
			verdicts := []verdictReply{{ID: 0, Verdict: "unsupported"}}
			if strings.Count(tc.md, "{cite:") == 2 {
				verdicts = append(verdicts, verdictReply{ID: 1, Verdict: "supported"})
			}
			fakeFirstPass(t, firstPassReply{Verdicts: verdicts, Moves: []map[string]any{{"id": 0, "to": tc.to}}})
			judged := fakeSecondJudge(t, nil, nil)
			got, o := runBody(t, answer)
			if got.Parts[0].Markdown != tc.want {
				t.Fatalf("markdown = %q\nwant %q", got.Parts[0].Markdown, tc.want)
			}
			if o.moved != 1 || (*judged)[0][0].Edit != "move" || (*judged)[0][0].MoveTo != tc.to {
				t.Fatalf("outcome = %+v, judged %+v", o, *judged)
			}
		})
	}
}

// e) Both passes read each quoted paper's abstract.
func TestJudgesSeeAbstracts(t *testing.T) {
	var firstUser, secondUser string
	prev := attributionChat
	attributionChat = func(_ context.Context, m []llm.Message, _ string, _ ...llm.Option) (string, llm.Usage, error) {
		firstUser = m[1].Content
		return `{"verdicts":[{"id":0,"verdict":"contradicted","corrected":""},{"id":1,"verdict":"supported","corrected":""}],"moves":[],"recite":[]}`, llm.Usage{}, nil
	}
	t.Cleanup(func() { attributionChat = prev })
	prevJ := secondJudgeChat
	secondJudgeChat = func(_ context.Context, m []llm.Message, model string, opts ...llm.Option) (string, llm.Usage, error) {
		secondUser = m[1].Content
		if model != "light" {
			t.Errorf("second judge model = %q", model)
		}
		return `{"decisions":[{"id":0,"confirm":true,"reason":"r"}]}`, llm.Usage{}, nil
	}
	t.Cleanup(func() { secondJudgeChat = prevJ })
	answer := &CitedAnswer{Parts: []AnswerPart{{
		Markdown: "Spanner avoids clocks entirely {cite:0}. Calvin orders transactions before executing them {cite:1}.",
		References: []AnswerReference{
			{SourceIndex: 1, Quote: spannerOwnQuote},
			{SourceIndex: 3, Quote: calvinBodyQuote},
		},
	}}}
	runBody(t, answer)
	for _, user := range []string{firstUser, secondUser} {
		if !strings.Contains(user, "shards data across many sets of Paxos state machines") || !strings.Contains(user, "orders transactions deterministically") {
			t.Errorf("abstracts missing from:\n%s", user)
		}
	}
}

// e) The relation labeller reads where a passage sits and an outside
// paper's abstract.
func TestRelationPapersMarkPassageKinds(t *testing.T) {
	_, papers := relationPapers(append(integritySources(), Source{DocID: "external:10.1/x", External: true, Description: "An outside paper", Text: "We show a replay attack defeats existing defences."}), integrityOverviewsFixture())
	calvin := papers[1]
	if !strings.HasPrefix(calvin.Passages[0], "[related work] ") || !strings.HasPrefix(calvin.Passages[2], "[bibliography] ") || strings.HasPrefix(calvin.Passages[1], "[") {
		t.Fatalf("passages = %q", calvin.Passages)
	}
	if papers[2].Abstract != "We show a replay attack defeats existing defences." {
		t.Fatalf("external abstract = %q", papers[2].Abstract)
	}
}

// Second judge: an overruled edit keeps the claim as written.
func TestSecondJudgeOverruleKeepsClaim(t *testing.T) {
	fakeFirstPass(t, firstPassReply{Verdicts: []verdictReply{{ID: 0, Verdict: "unsupported"}, {ID: 1, Verdict: "contradicted"}}})
	fakeSecondJudge(t, func(it judgeItem) bool { return it.ID == 1 }, nil)
	answer := &CitedAnswer{Parts: []AnswerPart{{
		Markdown: "Spanner assigns commit timestamps {cite:0}. Calvin uses wall clocks {cite:1}. Calvin agrees on an order first {cite:2}.",
		References: []AnswerReference{
			{SourceIndex: 1, Quote: spannerOwnQuote},
			{SourceIndex: 3, Quote: "Calvin uses a deterministic locking protocol"},
			{SourceIndex: 3, Quote: calvinBodyQuote},
		},
	}}}
	got, o := runBody(t, answer)
	want := "Spanner assigns commit timestamps {cite:0}. Calvin agrees on an order first {cite:1}."
	if got.Parts[0].Markdown != want {
		t.Fatalf("markdown = %q\nwant %q", got.Parts[0].Markdown, want)
	}
	if o.judgeClaims != 2 || o.judgeConfirmed != 1 || o.judgeOverruled != 1 || o.removed != 1 {
		t.Fatalf("outcome = %+v", o)
	}
}

// Second judge: on a timeout nothing flagged is applied (fail open) but a
// last mention's weaker form, and the whole check stays within its
// deadline.
func TestSecondJudgeTimeoutAppliesNothing(t *testing.T) {
	prevD, prevF := attributionDeadline, attributionFirstPassDeadline
	attributionDeadline, attributionFirstPassDeadline = 300*time.Millisecond, 100*time.Millisecond
	t.Cleanup(func() { attributionDeadline, attributionFirstPassDeadline = prevD, prevF })
	fakeFirstPass(t, firstPassReply{Verdicts: []verdictReply{{ID: 0, Verdict: "supported"}, {ID: 1, Verdict: "supported"}}})
	fakeSecondJudge(t, nil, context.DeadlineExceeded)
	answer := creditedThroughOther()
	start := time.Now()
	got, o := runBody(t, answer)
	if time.Since(start) > 2*time.Second {
		t.Fatalf("the check took %v", time.Since(start))
	}
	if !o.judgeTimedOut || o.provRemoved != 0 || o.keptReported != 1 || !strings.HasPrefix(got.Parts[0].Markdown, "- According to Calvin, “Spanner") {
		t.Fatalf("a timed-out second judge must remove nothing: %q %+v", got.Parts[0].Markdown, o)
	}

	// An edit that keeps every paper is not applied.
	fakeFirstPass(t, firstPassReply{Verdicts: []verdictReply{{ID: 0, Verdict: "supported"}, {ID: 1, Verdict: "unsupported"}}})
	fakeSecondJudge(t, nil, context.DeadlineExceeded)
	twice := &CitedAnswer{Parts: []AnswerPart{{
		Markdown: "Calvin orders transactions before running them {cite:0}. Calvin uses wall clocks {cite:1}.",
		References: []AnswerReference{
			{SourceIndex: 3, Quote: calvinBodyQuote},
			{SourceIndex: 3, Quote: "Calvin uses a deterministic locking protocol"},
		},
	}}}
	if got, o := runBody(t, twice); got != twice || !o.judgeTimedOut {
		t.Fatalf("a timed-out second judge must leave the answer as it is: %+v", o)
	}
}

func TestSecondJudgeModelSwitch(t *testing.T) {
	for env, want := range map[string]string{"": "light", "light": "light", "heavy": "heavy", "off": ""} {
		t.Setenv("ATTRIBUTION_SECOND_JUDGE", env)
		if got := secondJudgeModel(); got != want {
			t.Errorf("ATTRIBUTION_SECOND_JUDGE=%q: %q, want %q", env, got, want)
		}
	}
	t.Setenv("ATTRIBUTION_SECOND_JUDGE", "off")
	// No second call: the edit to Calvin's second claim applies unreviewed,
	// and Spanner's last mention is kept in its weaker form, as on a timeout.
	fakeFirstPass(t, firstPassReply{Verdicts: []verdictReply{{ID: 0, Verdict: "supported"}, {ID: 1, Verdict: "supported"}, {ID: 2, Verdict: "unsupported"}}})
	judged := fakeJudge(t, removeLastMentions, nil)
	answer := creditedThroughOther()
	answer.Parts[0].Markdown += " Calvin uses wall clocks {cite:2}."
	answer.Parts[0].References = append(answer.Parts[0].References, AnswerReference{SourceIndex: 3, Quote: "Calvin uses a deterministic locking protocol"})
	got, o := runBody(t, answer)
	if len(*judged) != 0 || !o.judgeSkipped {
		t.Fatalf("with the second judge off no second call is made: %+v", *judged)
	}
	if o.removed != 1 || o.provRemoved != 0 || o.keptReported != 1 || o.removedConfirmed != 0 || !strings.HasPrefix(got.Parts[0].Markdown, "- According to Calvin, “Spanner") {
		t.Fatalf("with the second judge off the first pass's edits apply, last mentions kept: %q %+v", got.Parts[0].Markdown, o)
	}
}

func TestProvenanceSwitches(t *testing.T) {
	t.Run("provenance off", func(t *testing.T) {
		t.Setenv("PROVENANCE_CHECK", "off")
		sent := fakeFirstPass(t, firstPassReply{Verdicts: []verdictReply{{ID: 0, Verdict: "supported"}, {ID: 1, Verdict: "supported"}}})
		answer := creditedThroughOther()
		got, _ := runBody(t, answer)
		if got != answer || (*sent)[0].Provenance != "" {
			t.Fatal("PROVENANCE_CHECK=off must not flag the claim")
		}
	})
	t.Run("support off removes violations in code", func(t *testing.T) {
		t.Setenv("ATTRIBUTION_CHECK", "off")
		sent := fakeFirstPass(t, firstPassReply{})
		judged := fakeJudge(t, removeLastMentions, nil)
		got, o := runBody(t, creditedThroughOther())
		if *sent != nil || len(*judged) != 0 {
			t.Fatal("no model call with ATTRIBUTION_CHECK=off")
		}
		// Spanner's only mention is kept as Calvin's account.
		if o.provRemoved != 0 || o.keptReported != 1 || !strings.HasPrefix(got.Parts[0].Markdown, "- According to Calvin, “Spanner") {
			t.Fatalf("markdown = %q, outcome %+v", got.Parts[0].Markdown, o)
		}
	})
	t.Run("first pass failure keeps the answer", func(t *testing.T) {
		fakeAttribution(t, nil, errors.New("provider down"))
		answer := creditedThroughOther()
		got, o := runBody(t, answer)
		if got != answer || o.provUnchecked != 1 {
			t.Fatalf("outcome = %+v", o)
		}
	})
}

// c) The summary names a paper the final body no longer has: rewritten
// from the final body.
func TestFinalizeRewritesSummaryAfterBodyEdits(t *testing.T) {
	var order []string
	prev := attributionChat
	attributionChat = func(context.Context, []llm.Message, string, ...llm.Option) (string, llm.Usage, error) {
		order = append(order, "first")
		return `{"verdicts":[{"id":0,"verdict":"supported","corrected":""},{"id":1,"verdict":"supported","corrected":""}],"moves":[],"recite":[]}`, llm.Usage{}, nil
	}
	t.Cleanup(func() { attributionChat = prev })
	prevJ := secondJudgeChat
	secondJudgeChat = func(context.Context, []llm.Message, string, ...llm.Option) (string, llm.Usage, error) {
		order = append(order, "second")
		return `{"decisions":[{"id":0,"confirm":true,"remove":true,"reason":"r"}]}`, llm.Usage{}, nil
	}
	t.Cleanup(func() { secondJudgeChat = prevJ })
	calls := fakeSummary(t, "Calvin agrees on the order of transactions before running them.", nil)
	prevS := summaryChat
	summaryChat = func(ctx context.Context, m []llm.Message, model string, opts ...llm.Option) (string, llm.Usage, error) {
		order = append(order, "summary")
		return prevS(ctx, m, model, opts...)
	}

	answer := creditedThroughOther()
	got := finalizeAnswer(context.Background(), "q", answer, integritySources(), integrityOverviewsFixture(), nil)
	if strings.Join(order, ",") != "first,second,summary" {
		t.Fatalf("stages ran as %v", order)
	}
	if got.TLDR != "Calvin agrees on the order of transactions before running them." {
		t.Fatalf("tldr = %q", got.TLDR)
	}
	if strings.Contains((*calls)[0], "synchronized clocks") || !strings.Contains((*calls)[0], "Papers the answer cites: 1") {
		t.Fatalf("the rewrite must read the final body:\n%s", (*calls)[0])
	}
	if answer.TLDR != "Spanner and Calvin order transactions differently." {
		t.Fatal("the original answer must not be modified")
	}
}

// kept_original: when the edits would empty the answer, the body is kept
// and only the summary is fixed: with the rewrite down and no sentence of
// it left that matches, it is dropped rather than replaced by a copy of the
// body's one sentence.
func TestFinalizeKeptOriginalStillFixesSummary(t *testing.T) {
	fakeFirstPass(t, firstPassReply{Verdicts: []verdictReply{{ID: 0, Verdict: "unsupported"}}})
	fakeJudge(t, removeLastMentions, nil)
	fakeSummary(t, "", errors.New("down"))
	answer := &CitedAnswer{TLDR: "Spanner and Calvin both order transactions.", Parts: []AnswerPart{{
		Markdown:   "Calvin agrees on an order before executing transactions {cite:0}.",
		References: []AnswerReference{{SourceIndex: 3, Quote: calvinBodyQuote}},
	}}}
	x := buildPaperIndex(integritySources(), nil)
	body, o := reviseAnswerBody(context.Background(), "q", answer, integritySources(), x)
	if body != answer || !o.keptOriginal {
		t.Fatalf("kept_original = %v", o.keptOriginal)
	}
	got := finalizeAnswer(context.Background(), "q", answer, integritySources(), nil, nil)
	if got.Parts[0].Markdown != answer.Parts[0].Markdown {
		t.Fatalf("body changed: %q", got.Parts[0].Markdown)
	}
	if got.TLDR != "" {
		t.Fatalf("fallback tldr = %q", got.TLDR)
	}
}

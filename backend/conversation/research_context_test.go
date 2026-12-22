package conversation

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/attribute"

	"github.com/Jumpst3r/amberglow/backend/rerank"
)

// libraryPassages returns n passages per paper for the given papers, scored
// from top down in steps of 0.01, in score order.
func libraryPassages(papers []string, n int, top float32) []Source {
	var out []Source
	score := top
	for i := 0; i < n; i++ {
		for _, p := range papers {
			out = append(out, Source{DocID: p, Text: fmt.Sprintf("%s passage %d", p, i), ChunkIndex: i, Score: score})
			score -= 0.01
		}
	}
	return out
}

func scoredExternal(doi string, score float32) Source {
	s := extSource(doi, "Outside paper "+doi)
	s.Score = score
	return s
}

func externalIn(sources []Source) []string {
	var out []string
	for _, s := range sources {
		if s.External {
			out = append(out, s.DocID)
		}
	}
	return out
}

func checkScoreOrder(t *testing.T, sources []Source) {
	t.Helper()
	for i := 1; i < len(sources); i++ {
		if sources[i].Score > sources[i-1].Score {
			t.Fatalf("context out of score order at %d: %v > %v", i, sources[i].Score, sources[i-1].Score)
		}
	}
}

// Many strong library passages no longer crowd out the outside papers that
// clear the evidence gate; the library keeps every paper it had.
func TestReserveExternalSlotsKeepsOutsidePapers(t *testing.T) {
	defer rerank.SetConfiguredForTest(true)()
	pool := libraryPassages([]string{"lib-a", "lib-b", "lib-c", "lib-d", "lib-e", "lib-f"}, 5, 0.95)
	pool = append(pool,
		scoredExternal("10.1/strong", 0.70),
		scoredExternal("10.1/fair", 0.62),
		scoredExternal("10.1/weak", 0.45),
	)
	scored := map[string]bool{}
	for _, s := range pool {
		scored[sourceKey(s)] = true
	}

	// Before: the library's passages, all above 0.65, fill every slot.
	plain := diversifyTopK(pool, researchTopK, researchPerDoc)
	if n := len(externalIn(plain)); n != 0 {
		t.Fatalf("fixture: expected the library to crowd out the outside papers, got %d in", n)
	}

	got, degraded, ext := selectResearchContext(context.Background(), "q", pool, scored)
	if degraded {
		t.Fatal("everything was scored: no ranking call, nothing degraded")
	}
	if len(got) != researchTopK {
		t.Errorf("context size %d, want %d", len(got), researchTopK)
	}
	in := externalIn(got)
	if len(in) != 2 || in[0] != "external:10.1/strong" || in[1] != "external:10.1/fair" {
		t.Errorf("outside papers in context = %v, want the two above the gate", in)
	}
	papers := map[string]bool{}
	for _, s := range got {
		papers[s.DocID] = true
	}
	for _, p := range []string{"lib-a", "lib-b", "lib-c", "lib-d", "lib-e", "lib-f"} {
		if !papers[p] {
			t.Errorf("library paper %s lost its place", p)
		}
	}
	// The library's best evidence stays: its top passages all remain.
	for _, s := range plain[:researchTopK-2] {
		found := false
		for _, g := range got {
			if sourceKey(g) == sourceKey(s) {
				found = true
			}
		}
		if !found {
			t.Errorf("a top library passage (%s, %.2f) was displaced", s.DocID, s.Score)
		}
	}
	checkScoreOrder(t, got)
	if ext.found != 3 || ext.inContext != 2 || ext.belowGate != 1 || ext.reserveFull != 0 {
		t.Errorf("counts = %+v", ext)
	}
}

func TestReserveExternalSlotsCap(t *testing.T) {
	selected := libraryPassages([]string{"lib-a", "lib-b", "lib-c"}, 6, 0.95)[:researchTopK]
	ranked := append([]Source(nil), selected...)
	for i := 0; i < 6; i++ {
		ranked = append(ranked, scoredExternal(fmt.Sprintf("10.1/p%d", i), 0.75-float32(i)*0.01))
	}
	got, ext := reserveExternalSlots(ranked, selected, researchTopK)
	if n := len(externalIn(got)); n != maxReservedExternal {
		t.Errorf("%d outside papers in context, want %d", n, maxReservedExternal)
	}
	if ext.found != 6 || ext.inContext != maxReservedExternal || ext.reserveFull != 2 || ext.belowGate != 0 {
		t.Errorf("counts = %+v", ext)
	}
	if len(got) != researchTopK {
		t.Errorf("context size %d, want %d", len(got), researchTopK)
	}

	// Outside papers that ranked in on their own count against the cap.
	selected2 := append(append([]Source(nil), selected[:14]...),
		scoredExternal("10.1/p0", 0.75), scoredExternal("10.1/p1", 0.74), scoredExternal("10.1/p2", 0.73))
	got2, ext2 := reserveExternalSlots(ranked, selected2, researchTopK)
	if n := len(externalIn(got2)); n != maxReservedExternal {
		t.Errorf("%d outside papers, want %d", n, maxReservedExternal)
	}
	if ext2.inContext != maxReservedExternal || ext2.reserveFull != 2 {
		t.Errorf("counts = %+v", ext2)
	}
}

// A library paper never loses its only passage to an outside paper: with
// nothing to displace, the outside paper is added past the context size.
func TestReserveExternalSlotsNeverDropsALibraryPaper(t *testing.T) {
	var selected []Source
	for i := 0; i < researchTopK; i++ {
		selected = append(selected, Source{DocID: fmt.Sprintf("lib-%d", i), Text: "p", Score: 0.9 - float32(i)*0.01})
	}
	ranked := append(append([]Source(nil), selected...), scoredExternal("10.1/x", 0.65))
	got, ext := reserveExternalSlots(ranked, selected, researchTopK)
	if len(got) != researchTopK+1 || ext.inContext != 1 {
		t.Fatalf("got %d sources, counts %+v", len(got), ext)
	}
	checkScoreOrder(t, got)

	// A context with room takes the outside paper without displacing anything.
	short := selected[:5]
	got, _ = reserveExternalSlots(ranked, short, researchTopK)
	if len(got) != 6 || len(externalIn(got)) != 1 {
		t.Errorf("got %+v", got)
	}

	// No outside papers: the selection is untouched.
	got, ext = reserveExternalSlots(selected, selected, researchTopK)
	if len(got) != researchTopK || ext.found != 0 {
		t.Errorf("got %d, counts %+v", len(got), ext)
	}
}

func TestExternalSelectionAttrs(t *testing.T) {
	attrs := externalSelection{found: 5, inContext: 2, belowGate: 2, reserveFull: 1}.attrs()
	want := map[attribute.Key]int64{
		"rag.research.external_found":                5,
		"rag.research.external_in_context":           2,
		"rag.research.external_dropped":              3,
		"rag.research.external_dropped.below_gate":   2,
		"rag.research.external_dropped.reserve_full": 1,
	}
	for _, kv := range attrs {
		if w, ok := want[kv.Key]; ok {
			if kv.Value.AsInt64() != w {
				t.Errorf("%s = %d, want %d", kv.Key, kv.Value.AsInt64(), w)
			}
			delete(want, kv.Key)
		}
	}
	if len(want) > 0 {
		t.Errorf("missing attributes %v", want)
	}
}

func TestExternalCitationAttrs(t *testing.T) {
	sources := []Source{
		{DocID: "lib", Text: "library passage"},
		scoredExternal("10.1/a", 0.7),
		scoredExternal("10.1/b", 0.7),
	}
	answer := &CitedAnswer{Parts: []AnswerPart{
		{Markdown: "x", References: []AnswerReference{{SourceIndex: 1}, {SourceIndex: 2}, {SourceIndex: 2}}},
	}}
	got := map[attribute.Key]int64{}
	for _, kv := range externalCitationAttrs(answer, sources) {
		got[kv.Key] = kv.Value.AsInt64()
	}
	if got["rag.research.external_cited"] != 1 || got["rag.research.external_uncited"] != 1 {
		t.Errorf("got %v", got)
	}
}

// Found outside papers that the answer cannot use are reported on the steps
// that found them, not dropped silently.
func TestNoteExternalUnused(t *testing.T) {
	var reported []agentStep
	r := &researchRun{steps: &stepCounter{}}
	r.onStep = r.recording(func(s agentStep) { reported = append(reported, s) })
	r.onStep(agentStep{Step: 1, Action: actSearchLibrary, Status: "done", Result: "Found 3 passages in 1 paper"})
	r.onStep(agentStep{Step: 2, Action: actSearchExternal, Status: "done", Result: "Found 2 papers outside your library",
		Papers: []stepPaper{{DocID: "external:10.1/a", External: true}}})
	r.onStep(agentStep{Step: 3, Action: actSearchExternal, Status: "done", Result: "Nothing relevant found"})
	reported = nil

	r.noteExternalUnused()
	if len(reported) != 1 || reported[0].Step != 2 || !strings.HasSuffix(reported[0].Result, "; "+externalUnusedNote) {
		t.Fatalf("reported %+v", reported)
	}
	for _, s := range r.trail() {
		if s.Step == 2 && !strings.Contains(s.Result, externalUnusedNote) {
			t.Error("the saved trail must keep the note")
		}
	}
}

func TestExternalGuidanceUsesOutsidePapers(t *testing.T) {
	for _, want := range []string{
		"Answer from the library first",
		`"## Beyond your library"`,
		"Never present such a paper as one of the user's papers",
		"do not address it, instead of leaving them out silently",
	} {
		if !strings.Contains(externalSourcesAppendix, want) {
			t.Errorf("external guidance missing %q", want)
		}
	}
	if strings.Contains(externalSourcesAppendix, "where the library falls short") {
		t.Error("the guidance must not confine outside papers to gaps in the library")
	}
	sources := []Source{{DocID: "d1", FileName: "lib.pdf", Text: "library passage", ChunkIndex: 2}, extSource("10.1/ext", "Outside Paper")}
	msgs, _ := buildAnswerMessages("q", sources, nil, nil, answerHistory{}, externalSourcesAppendix, outsideMainlyAppendix)
	if !strings.Contains(msgs[0].Content, "When the library has little on the question") {
		t.Error("the weak-library guidance must reach the system prompt")
	}
}

func TestLibraryWeak(t *testing.T) {
	src := []Source{{DocID: "d", Text: "t"}}
	cases := []struct {
		name  string
		ret   retrieval
		first firstSearch
		want  bool
	}{
		{"below the gate", retrieval{sources: src}, firstSearch{best: minimumAnswerEvidenceScore - 0.1, scored: true}, true},
		{"clears the gate", retrieval{sources: src}, firstSearch{best: minimumAnswerEvidenceScore, scored: true}, false},
		{"found nothing", retrieval{}, firstSearch{}, true},
		{"unscored passages", retrieval{sources: src}, firstSearch{}, false},
		{"reused", retrieval{reused: true}, firstSearch{best: 0.1, scored: true}, false},
	}
	for _, c := range cases {
		if got := libraryWeak(c.ret, c.first); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestOutsideNotice(t *testing.T) {
	sources := []Source{
		{DocID: "lib", Text: "library passage"},
		scoredExternal("10.1/a", 0.7),
		scoredExternal("10.1/b", 0.7),
	}
	refs := func(idx ...int) []AnswerReference {
		var out []AnswerReference
		for _, i := range idx {
			out = append(out, AnswerReference{SourceIndex: i, Quote: "q"})
		}
		return out
	}
	mostly := &CitedAnswer{TLDR: "Summary.", Parts: []AnswerPart{
		{Markdown: "## Topic\n\nBody {cite:0}", References: refs(2, 3)},
		{Markdown: "More {cite:0}", References: refs(1)},
	}}
	if !mostlyOutside(mostly, sources) || citesOnlyOutside(mostly, sources) {
		t.Fatal("two of three references outside: mostly, not only")
	}
	even := &CitedAnswer{Parts: []AnswerPart{{References: refs(1, 2)}}}
	if mostlyOutside(even, sources) {
		t.Error("half is not mostly")
	}
	if mostlyOutside(&CitedAnswer{}, sources) {
		t.Error("an answer without references is not outside-only")
	}

	got := withOutsideNotice(mostly, false)
	if !strings.HasPrefix(got.Parts[0].Markdown, outsideOpeningMostly+"\n\n## Topic") {
		t.Errorf("first part = %q", got.Parts[0].Markdown)
	}
	if got.TLDR != outsideTLDRMostly+" Summary." {
		t.Errorf("tldr = %q", got.TLDR)
	}
	if mostly.TLDR != "Summary." || strings.HasPrefix(mostly.Parts[0].Markdown, "Your library") {
		t.Error("the original answer must stay as it was")
	}
	if again := withOutsideNotice(got, false); again.Parts[0].Markdown != got.Parts[0].Markdown || again.TLDR != got.TLDR {
		t.Error("the notice is added once")
	}
	only := &CitedAnswer{Parts: []AnswerPart{{Markdown: "Body", References: refs(2)}}}
	if !citesOnlyOutside(only, sources) {
		t.Fatal("every reference outside")
	}
	if got := withOutsideNotice(only, true); !strings.HasPrefix(got.Parts[0].Markdown, outsideOpeningOnly) || got.TLDR != outsideTLDROnly {
		t.Errorf("got %+v", got)
	}
}

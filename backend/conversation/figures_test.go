package conversation

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

func withFigures(t *testing.T, figs ...db.DocumentFigure) {
	t.Helper()
	prev := listDocumentFigures
	t.Cleanup(func() { listDocumentFigures = prev })
	listDocumentFigures = func(ids []string) ([]db.DocumentFigure, error) {
		var out []db.DocumentFigure
		for _, id := range ids {
			for _, f := range figs {
				if f.DocumentID == id {
					out = append(out, f)
				}
			}
		}
		return out, nil
	}
}

func docFigure(doc, key, label, caption string, page int) db.DocumentFigure {
	kind := "figure"
	if strings.HasPrefix(key, "table") {
		kind = "table"
	}
	return db.DocumentFigure{DocumentID: doc, Key: key, Kind: kind, Label: label, Caption: label + ": " + caption, Page: page, Width: 800, Height: 400}
}

func offered(sources []Source) []string {
	var out []string
	for _, s := range sources {
		if s.Figure != nil {
			out = append(out, s.DocID+"/"+s.Figure.Key)
		}
	}
	return out
}

func TestAttachFigures(t *testing.T) {
	table := docFigure("a", "table-1", "Table 1", "Throughput of each layout.", 6)
	table.Body = "Layout  One belt\nWide  520"
	withFigures(t,
		docFigure("a", "figure-1", "Figure 1", "The stages of the parcel sorter.", 2),
		docFigure("a", "figure-2", "Figure 2", "Weather in the pilot week.", 9),
		table,
		docFigure("b", "figure-1", "Figure 1", "A gull in flight.", 1),
	)
	sources := []Source{
		{DocID: "a", Page: 5, ChunkIndex: 3, Text: "Table 1 lists the averages.", Description: "Sorting", FileName: "a.pdf"},
		{DocID: "b", Page: 4, ChunkIndex: 1, Text: "Gulls glide."},
		{DocID: "ext", External: true, Text: "Figure 1 is elsewhere."},
	}

	got := attachFigures(context.Background(), "How do the stages of the sorter work?", sources, false)
	if !reflect.DeepEqual(got[:3], sources) {
		t.Fatal("the passages changed place or content")
	}
	want := map[string]bool{"a/figure-1": true, "a/table-1": true} // by its caption, and by a passage that names it
	if ids := offered(got); len(ids) != 2 || !want[ids[0]] || !want[ids[1]] {
		t.Fatalf("offered %v, want %v", ids, want)
	}
	for _, s := range got[3:] {
		if s.Figure.Key == "table-1" {
			if s.Text != "Table 1: Throughput of each layout.\n\nLayout  One belt\nWide  520" || s.Page != 6 || s.Description != "Sorting" {
				t.Errorf("table source = %+v", s)
			}
		}
	}

	// Named in the question, it is offered whatever the passages say.
	if ids := offered(attachFigures(context.Background(), "Explain Figure 2", sources, false)); len(ids) == 0 || ids[0] != "a/figure-2" {
		t.Errorf("a figure named in the question: offered %v", ids)
	}
	// A question nothing bears on gets none, so the prompt stays as it was.
	plain := []Source{{DocID: "b", Page: 4, Text: "Gulls glide."}}
	if got := attachFigures(context.Background(), "Who funded the study?", plain, false); len(got) != 1 {
		t.Errorf("offered %v for an unrelated question", offered(got))
	}
	// Whole papers: everything they hold that fits.
	if ids := offered(attachFigures(context.Background(), "Summarize", sources[:1], true)); len(ids) != 3 {
		t.Errorf("full text offered %v, want all three", ids)
	}
}

func TestAttachFigures_CarriedOver(t *testing.T) {
	withFigures(t, docFigure("a", "figure-1", "Figure 1", "The stages.", 2))
	carried := []Source{
		{DocID: "a", Page: 1, Text: "Figure 1 shows the stages."},
		{DocID: "a", Page: 2, Text: "Figure 1: The stages.", Figure: &SourceFigure{Key: "figure-1", Label: "Figure 1"}},
		{DocID: "a", Page: 3, Text: "Figure 7: Gone.", Figure: &SourceFigure{Key: "figure-7", Label: "Figure 7"}},
	}
	got := attachFigures(context.Background(), "What are the stages?", carried, false)
	if len(got) != 3 {
		t.Fatalf("got %d sources, want the carried figure once: %v", len(got), offered(got))
	}
	if got[1].Figure == nil || got[1].Figure.Width != 800 {
		t.Errorf("the carried figure was not refreshed: %+v", got[1].Figure)
	}
	if got[2].Figure != nil {
		t.Error("a figure its paper no longer has can still be shown")
	}
	if carried[2].Figure == nil {
		t.Error("the caller's sources were modified")
	}
}

func TestAttachFigures_StaysWithinItsBudget(t *testing.T) {
	var figs []db.DocumentFigure
	for _, n := range []string{"1", "2", "3", "4", "5", "6", "7", "8", "9"} {
		f := docFigure("a", "table-"+n, "Table "+n, "Throughput of the sorter.", 1)
		f.Body = strings.Repeat("row  of  cells\n", 400)
		f.Mentions = []string{"Table " + n + " lists the throughput."}
		figs = append(figs, f)
	}
	withFigures(t, figs...)
	got := attachFigures(context.Background(), "throughput of the sorter", []Source{{DocID: "a", Text: "x"}}, false)
	total := 0
	for _, s := range got[1:] {
		total += len(s.Text) + len(s.Figure.context)
		if !strings.Contains(s.Figure.promptContext(), "more rows") {
			t.Error("a cut table does not say so")
		}
	}
	if len(got) < 3 || len(got) > 1+maxFigureSources || total > maxFigureSourceChars {
		t.Errorf("offered %d items of %d characters", len(got)-1, total)
	}
}

func figureSources() []Source {
	fig := func(doc, key, label string) Source {
		return Source{DocID: doc, Page: 2, Text: label + ": The stages of the sorter.", SectionHeading: label,
			Figure: &SourceFigure{Key: key, Kind: "figure", Label: label, Caption: label + ": The stages of the sorter.", context: label + " is explained here."}}
	}
	return []Source{
		{DocID: "a", Page: 1, Text: "The router looks the destination up."},
		{DocID: "b", Page: 1, Text: "Gulls glide over the harbour."},
		fig("a", "figure-1", "Figure 1"),
		fig("a", "figure-2", "Figure 2"),
		fig("b", "figure-1", "Figure 1"),
	}
}

func TestSettleFigures(t *testing.T) {
	ref := func(n int) []AnswerReference { return []AnswerReference{{SourceIndex: n, Quote: "q"}} }
	answer := &CitedAnswer{Parts: []AnswerPart{
		{Markdown: "a", References: ref(1), Figures: []int{3, 3, 5, 1, 99, 0}}, // its own paper's figure only, once
		{Markdown: "b", References: ref(1), Figures: []int{3, 4}},              // 3 is shown above
		{Markdown: "c", References: ref(5)},                                    // cited, so shown
		{Markdown: "d", Figures: []int{4}},                                     // cites nothing
	}}
	settleFigures(answer, figureSources())
	want := [][]int{{3}, {4}, {5}, nil}
	for i, p := range answer.Parts {
		if !reflect.DeepEqual(p.Figures, want[i]) {
			t.Errorf("part %d shows %v, want %v", i, p.Figures, want[i])
		}
	}

	// A later check took the citation away: its figure goes too, in a copy.
	answer.Parts[0].References = nil
	pruned := pruneFigures(context.Background(), answer, figureSources())
	if pruned.Parts[0].Figures != nil || len(pruned.Parts[1].Figures) != 1 {
		t.Errorf("pruned = %+v", pruned.Parts)
	}
	if len(answer.Parts[0].Figures) != 1 {
		t.Error("pruneFigures modified its input")
	}
}

func TestSettleFigures_Limit(t *testing.T) {
	var sources []Source
	var part AnswerPart
	for i := 1; i <= 8; i++ {
		sources = append(sources, Source{DocID: "a", Figure: &SourceFigure{Key: "k"}})
		part.Figures = append(part.Figures, i)
	}
	part.References = []AnswerReference{{SourceIndex: 8}}
	answer := &CitedAnswer{Parts: []AnswerPart{part}}
	settleFigures(answer, sources)
	if n := len(answer.Parts[0].Figures); n != maxShownFigures {
		t.Errorf("shows %d, want %d", n, maxShownFigures)
	}
}

func TestAnswerSchemaFor(t *testing.T) {
	type items struct {
		Required   []string                   `json:"required"`
		Properties map[string]json.RawMessage `json:"properties"`
	}
	read := func(raw json.RawMessage) items {
		var s struct {
			JSONSchema struct {
				Schema struct {
					Properties struct {
						Parts struct {
							Items items `json:"items"`
						} `json:"parts"`
					} `json:"properties"`
				} `json:"schema"`
			} `json:"json_schema"`
		}
		if err := json.Unmarshal(raw, &s); err != nil {
			t.Fatalf("invalid schema: %v", err)
		}
		return s.JSONSchema.Schema.Properties.Parts.Items
	}
	with := read(answerSchemaFor(figureSources()))
	// Strict structured output wants every property required.
	if _, ok := with.Properties["figures"]; !ok || len(with.Required) != len(with.Properties) {
		t.Errorf("schema with figures: required %v of %d properties", with.Required, len(with.Properties))
	}
	without := read(answerSchemaFor([]Source{{DocID: "a"}}))
	if _, ok := without.Properties["figures"]; ok || len(without.Properties) == 0 {
		t.Error("an answer without figures has them in its schema")
	}
}

func TestFiguresInThePrompt(t *testing.T) {
	msgs, ctxStr := buildAnswerMessages("q", figureSources(), nil, nil, answerHistory{})
	if system := buildMessagesSystem(t, msgs); !strings.Contains(system, "## Figures and tables") {
		t.Error("the prompt does not explain the figures")
	}
	for _, want := range []string{"Figure 1 (figure), Page: 2", "[context after]\nFigure 2 is explained here."} {
		if !strings.Contains(ctxStr, want) {
			t.Errorf("context lacks %q:\n%s", want, ctxStr)
		}
	}
	msgs, _ = buildAnswerMessages("q", figureSources()[:2], nil, nil, answerHistory{})
	if strings.Contains(buildMessagesSystem(t, msgs), "## Figures and tables") {
		t.Error("an answer without figures pays for their instructions")
	}
}

func TestStreamedFigures(t *testing.T) {
	var all []SSEEvent
	v, e := newTestVerifier(figureSources(), &all)
	feedInPieces(e, `{"tldr":"t","parts":[`+
		`{"markdown":"It routes {cite:0}.","references":[{"source_index":1,"quote":"The router looks the destination up"}],"figures":[3, 5]},`+
		`{"markdown":"Gulls {cite:0}.","figures":[],"references":[{"source_index":2,"quote":"Gulls glide over the harbour"}]}`+
		`]}`, 3)
	var ends []struct {
		Figures []int `json:"figures"`
	}
	for _, ev := range all {
		if ev.Event == "part_end" {
			var d struct {
				Figures []int `json:"figures"`
			}
			if err := json.Unmarshal([]byte(ev.Data), &d); err != nil {
				t.Fatal(err)
			}
			ends = append(ends, d)
		}
	}
	if len(ends) != 2 || !reflect.DeepEqual(ends[0].Figures, []int{3}) || ends[1].Figures != nil {
		t.Errorf("part_end events carry %+v, want figure 3 on the first alone", ends)
	}
	if len(v.parts) != 2 || !reflect.DeepEqual(v.parts[0].Figures, []int{3}) {
		t.Errorf("verified parts = %+v", v.parts)
	}
}

func TestPruneToCitedSources_KeepsShownFigures(t *testing.T) {
	answer := &CitedAnswer{Parts: []AnswerPart{{References: []AnswerReference{{SourceIndex: 2}}, Figures: []int{5}}}}
	kept := pruneToCitedSources(answer, figureSources())
	if len(kept) != 2 || kept[1].Figure == nil || kept[1].DocID != "b" || answer.Parts[0].Figures[0] != 2 {
		t.Errorf("kept %+v, figures %v", kept, answer.Parts[0].Figures)
	}
}

func TestShownFiguresCountAsCited(t *testing.T) {
	_, _, cited := answerBodyAndCitations(`{"tldr":"t","parts":[{"markdown":"a","references":[{"source_index":1}],"figures":[3]}]}`, "", 5)
	if !reflect.DeepEqual(cited, []int{0, 2}) {
		t.Errorf("cited = %v", cited)
	}
}

func TestCloneAnswerCopiesFigures(t *testing.T) {
	a := &CitedAnswer{Parts: []AnswerPart{{Figures: []int{1}}}}
	cloneAnswer(a).Parts[0].Figures[0] = 9
	if a.Parts[0].Figures[0] != 1 {
		t.Error("the copy shares its figures")
	}
}

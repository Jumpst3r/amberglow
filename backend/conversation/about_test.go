package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/llm"
)

func aboutAnswer() (string, []Source) {
	sources := []Source{
		{DocID: "a", ChunkIndex: 1, Text: "The wide layout sorted 520 parcels an hour.", Description: "Sorting"},
		{DocID: "b", ChunkIndex: 2, Text: "Belts jam in wet weather.", Description: "Belts"},
		{DocID: "a", ChunkIndex: 3, Text: "Energy use rose by a third.", Description: "Sorting"},
	}
	answer := CitedAnswer{TLDR: "Wide is faster.", Parts: []AnswerPart{
		{
			Markdown: "The **wide layout** sorts $520$ parcels an hour, the most of the three. {cite:0}\n\n- Belts jam more often when the weather is wet {cite:1}\n- Energy use rises by a third with the second belt {cite:2}",
			References: []AnswerReference{
				{SourceIndex: 1, Quote: "sorted 520 parcels"}, {SourceIndex: 2, Quote: "Belts jam"}, {SourceIndex: 3, Quote: "Energy use rose"},
			},
		},
		{Markdown: "A closing remark on maintenance costs.", References: []AnswerReference{{SourceIndex: 2, Quote: "Belts jam"}}},
	}}
	b, _ := json.Marshal(answer)
	return string(b), sources
}

func TestPassageOf(t *testing.T) {
	structured, sources := aboutAnswer()
	for _, tt := range []struct {
		name, text, around string
		want               []string
	}{
		{"a sentence, as rendered", "The wide layout sorts 520 parcels an hour, the most of the three.", "", []string{sources[0].Text}},
		{"a few words", "wide layout", "The **wide layout** sorts", []string{sources[0].Text}},
		{"two list items", "Belts jam more often when the weather is wet\nEnergy use rises by a third with the second belt", "", []string{sources[1].Text, sources[2].Text}},
		{"a paragraph citing nothing itself", "closing remark on maintenance costs", "", []string{sources[1].Text}},
		{"text of something else", "quantum annealing of proteins in vitro", "", nil},
		{"no words", "…", "", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			around, cited := passageOf(structured, sources, tt.text)
			var got []string
			for _, s := range cited {
				got = append(got, s.Text)
			}
			if strings.Join(got, "|") != strings.Join(tt.want, "|") {
				t.Errorf("cited %q, want %q", got, tt.want)
			}
			if !strings.HasPrefix(around, tt.around) || (tt.around == "") != (around == "") {
				t.Errorf("around = %q, want %q…", around, tt.around)
			}
			if strings.Contains(around, "{cite") {
				t.Errorf("around has markers: %q", around)
			}
		})
	}
}

func TestResolveAboutNeedsAParent(t *testing.T) {
	_, status, err := resolveAbout(context.Background(), "r@example.org", &createRequest{About: &aboutRequest{Text: "x"}})
	if status != 400 || !errors.Is(err, errAboutNeedsParent) {
		t.Errorf("status %d, err %v", status, err)
	}
	if a, _, err := resolveAbout(context.Background(), "r@example.org", &createRequest{About: &aboutRequest{Text: " "}}); a != nil || err != nil {
		t.Errorf("an empty selection: %v, %v", a, err)
	}
}

func aboutFigureHistory() (answerHistory, Source) {
	fig := figureSource(Source{DocID: "a", Description: "Sorting", FileName: "a.pdf"}, docFigure("a", "figure-2", "Figure 2", "Parcels an hour.", 4))
	return answerHistory{
		Turns: []priorTurn{{Query: "How fast is it?"}},
		About: &aboutContext{About: About{DocID: "a", Figure: "figure-2", Kind: "figure", Label: "Figure 2", Paper: "Sorting"}, sources: []Source{fig}},
	}, fig
}

func TestAboutInThePrompts(t *testing.T) {
	hist, _ := aboutFigureHistory()
	if p := hist.plannerContext(); !strings.Contains(p, "Figure 2 of “Sorting”") || !strings.Contains(p, "Parcels an hour.") {
		t.Errorf("planner context: %s", p)
	}
	q := hist.questionSection("why?")
	if !strings.Contains(q, "pointed at Figure 2 of “Sorting”, which is among the sources above") || !strings.Contains(q, "why?") {
		t.Errorf("question section: %s", q)
	}
	gone := *hist.About
	gone.sources = nil
	hist.About = &gone
	if q := hist.questionSection("why?"); !strings.Contains(q, "not among the sources") {
		t.Errorf("a figure that may not be used: %s", q)
	}
	hist.About = &aboutContext{About: About{Text: "wide layout\nis faster"}, around: "The paragraph."}
	if q := hist.questionSection("why?"); !strings.Contains(q, "> wide layout\n> is faster") || !strings.Contains(q, "> The paragraph.") {
		t.Errorf("a passage: %s", q)
	}
	hist.About = nil
	if q := hist.questionSection("why?"); strings.Contains(q, "What the question is about") {
		t.Errorf("no about: %s", q)
	}
}

// Asked to put a passage in simpler words, the previous answer must not be
// written again whole.
func TestAboutPlan(t *testing.T) {
	hist, _ := aboutFigureHistory()
	for in, want := range map[followUpKind]followUpKind{followUpReformat: followUpDrillDown, followUpNewTopic: followUpElaborate, followUpDrillDown: followUpDrillDown} {
		if got := hist.About.aboutPlan(queryPlan{followUp: in}).followUp; got != want {
			t.Errorf("%s -> %s, want %s", in, got, want)
		}
		if got := (answerHistory{}).About.aboutPlan(queryPlan{followUp: in}).followUp; got != in {
			t.Errorf("without about: %s -> %s", in, got)
		}
	}
}

func TestAboutSources(t *testing.T) {
	hist, fig := aboutFigureHistory()
	found := []Source{{DocID: "b", ChunkIndex: 7, Text: "Something weak."}}
	if got := withAboutSources(hist, found); len(got) != 2 || got[1].Text != fig.Text {
		t.Errorf("sources = %+v", got)
	}
	if got := withAboutSources(hist, []Source{fig}); len(got) != 1 {
		t.Errorf("a source already there was added again: %+v", got)
	}
	if e := hist.evidence(evidenceNone); e != evidenceStrong {
		t.Errorf("evidence = %v", e)
	}
	if e := (answerHistory{}).evidence(evidenceWeak); e != evidenceWeak {
		t.Errorf("evidence without about = %v", e)
	}
}

func TestAboutImage(t *testing.T) {
	prev := openFigureImage
	t.Cleanup(func() { openFigureImage = prev })
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 32)...)
	openFigureImage = func(_ context.Context, doc, key string) ([]byte, error) {
		if doc != "a" || key != "figure-2" {
			t.Errorf("opened %s/%s", doc, key)
		}
		return png, nil
	}
	hist, fig := aboutFigureHistory()
	sources := []Source{{DocID: "b", Text: "x"}, fig}
	base := []llm.Message{{Role: "system", Content: "s"}, {Role: "user", Content: "q"}}
	msgs := withAboutImage(context.Background(), base, answerModel, hist, sources)
	if len(msgs[1].Images) != 1 || !strings.Contains(msgs[1].Images[0].Intro, "[Source 2], Figure 2 of “Sorting”") {
		t.Fatalf("messages = %+v", msgs)
	}
	if len(base[1].Images) != 0 {
		t.Error("the caller's messages were changed")
	}

	// The checks, which have the caption alone, leave what was read off the
	// image, and only that.
	answer := &CitedAnswer{Parts: []AnswerPart{{
		Markdown:   "The blue line falls after noon and stays low. {cite:0}\n\nThe belts jam in wet weather every autumn. {cite:1}",
		References: []AnswerReference{{SourceIndex: 2, Quote: "Parcels an hour."}, {SourceIndex: 1, Quote: "x"}},
	}}}
	lines := splitAnswerLines(answer.Parts[0].Markdown)
	claims, _ := collectClaims(answer, [][]answerLine{lines}, [][]answerBlock{layoutBlocks(lines)}, sources, nil, false)
	if len(claims) != 1 || !strings.Contains(claims[0].text, "belts jam") {
		t.Errorf("claims checked: %+v", claims)
	}
	for _, c := range collectRepairClaims(answer, sources) {
		if strings.Contains(c.plain, "blue line") {
			t.Error("the quote of what was read off the image would be repaired")
		}
	}
	if note := figureReviewNote(sources); !strings.Contains(note, "image of [Source 2] in view") {
		t.Errorf("review note: %s", note)
	}

	// Without the image the question is still answered.
	openFigureImage = func(context.Context, string, string) ([]byte, error) { return nil, errors.New("gone") }
	hist, fig = aboutFigureHistory()
	if msgs := withAboutImage(context.Background(), base, answerModel, hist, []Source{fig}); len(msgs[1].Images) != 0 || fig.Figure.seen {
		t.Error("an image that could not be read was sent or marked as seen")
	}
}

func TestQuestionAbout(t *testing.T) {
	for raw, want := range map[string]string{
		``: "why?",
		`{"doc_id":"a","figure":"figure-2","label":"Figure 2","paper":"Sorting"}`: "why? (asked about Figure 2 of “Sorting”)",
		`{"text":"the wide\nlayout"}`: "why? (asked about this passage: “the wide layout”)",
	} {
		if got := questionAbout("why?", json.RawMessage(raw)); got != want {
			t.Errorf("%s: %q", raw, got)
		}
	}
}

func TestRouteScopeAbout(t *testing.T) {
	if (routeScope{FollowUp: true}).systemPrompt() == (routeScope{FollowUp: true, About: true}).systemPrompt() {
		t.Error("the router is not told of the selection")
	}
}

// What a reader points at is read with their own rights: a passage from
// their own conversations, a figure of a paper they may read and the
// question is asked of.
func TestResolveAboutAccess(t *testing.T) {
	requireReuseTestDB(t)
	colA, _ := seedReuseFixture(t)
	const conv = "ab0a0000-0000-4000-8000-000000000001"
	cleanup := func() { db.DB.Exec(`DELETE FROM conversations WHERE user_email = $1`, reuseReader) }
	cleanup()
	t.Cleanup(cleanup)
	structured, sources := aboutAnswer()
	for i := range sources {
		sources[i].DocID = map[string]string{"a": reuseDocA, "b": reuseDocC}[sources[i].DocID]
	}
	raw, _ := json.Marshal(sources)
	if err := db.InsertConversation(&db.Conversation{ID: conv, UserEmail: reuseReader, Query: "q", StructuredAnswer: structured, Sources: raw}); err != nil {
		t.Fatal(err)
	}
	for _, doc := range []string{reuseDocA, reuseDocC} {
		if _, err := db.DB.Exec(`INSERT INTO document_figures (document_id, key, position, kind, label, caption, page, body, mentions, width, height, content_type)
			VALUES ($1, 'figure-1', 0, 'figure', 'Figure 1', 'Figure 1: Parcels.', 2, '', '[]', 800, 400, 'image/png')`, doc); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	passage := func(email string) *aboutContext {
		a, _, err := resolveAbout(ctx, email, &createRequest{ParentID: conv, About: &aboutRequest{Text: "Belts jam more often when the weather is wet\nEnergy use rises by a third with the second belt", ConversationID: conv}})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	if a := passage(reuseOwner); len(a.sources) != 0 || a.Text == "" {
		t.Errorf("a passage of someone else's conversation gave its sources: %+v", a.sources)
	}
	hist := answerHistory{Reader: reuseReader, About: passage(reuseReader)}
	if n := len(hist.About.sources); n != 2 {
		t.Fatalf("%d sources, want 2", n)
	}
	settleAbout(ctx, &hist, reuseOwner, CollectionScope{IDs: []string{colA}})
	if got := hist.About.sources; len(got) != 1 || got[0].DocID != reuseDocA {
		t.Errorf("sources = %+v, want only the paper still shared", got)
	}

	figure := func(doc string) (*aboutContext, int) {
		a, status, _ := resolveAbout(ctx, reuseReader, &createRequest{ParentID: conv, About: &aboutRequest{DocID: doc, Figure: "figure-1"}})
		return a, status
	}
	if a, status := figure(reuseDocA); status != 0 || a.Label != "Figure 1" || len(a.sources) != 1 || a.sources[0].Figure == nil {
		t.Errorf("a readable figure: %+v, status %d", a, status)
	}
	if a, status := figure(reuseDocC); a != nil || status != 404 {
		t.Errorf("a figure of an unreadable paper: %+v, status %d", a, status)
	}

	// Stored with the conversation, and part of the history after it.
	a, _ := figure(reuseDocA)
	const follow = "ab0a0000-0000-4000-8000-000000000002"
	if err := db.InsertConversation(&db.Conversation{ID: follow, UserEmail: reuseReader, Query: "why?", StructuredAnswer: structured, Sources: raw, ParentConversationID: conv, About: a.json()}); err != nil {
		t.Fatal(err)
	}
	if rows, err := db.ListFollowUps(conv); err != nil || len(rows) != 1 || !strings.Contains(string(rows[0].About), "figure-1") {
		t.Errorf("follow-ups: %+v, %v", rows, err)
	}
	if c, err := db.GetConversation(follow); err != nil || !strings.Contains(string(c.About), "Figure 1") {
		t.Errorf("conversation: %+v, %v", c, err)
	}
	if c, err := db.GetConversation(conv); err != nil || c.About != nil {
		t.Errorf("a question about nothing in particular: %s, %v", c.About, err)
	}
	if h := loadHistory(ctx, reuseReader, conv, "", ""); len(h.Turns) != 2 || !strings.Contains(h.Turns[1].Query, "asked about Figure 1") {
		t.Errorf("history: %+v", h.Turns)
	}
	exported, err := db.ListConversationsFullByUser(reuseReader)
	if err != nil || len(exported) != 2 {
		t.Fatalf("export: %d, %v", len(exported), err)
	}
	if !strings.Contains(string(exported[0].About)+string(exported[1].About), "figure-1") {
		t.Error("the export lacks what a question was about")
	}
}

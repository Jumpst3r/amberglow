package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"go.opentelemetry.io/otel/attribute"
	oteltrace "go.opentelemetry.io/otel/trace"

	"github.com/Jumpst3r/amberglow/backend/blob"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/llm"
	"github.com/Jumpst3r/amberglow/backend/logging"
)

// Asking about something on the page.
//
// A reader can point at what their follow-up is about: a passage they
// selected in an answer, or a figure or table an answer showed. The question
// can then be as short as "why?", and what it is about need not be guessed
// from the conversation:
//
//   - the planner resolves the question against it (plannerContext), and a
//     search about it starts from its papers (retrieveMultiDoc);
//   - what it rests on is always among the sources: the passages the
//     selected text cites, or the figure itself (withAboutSources). With
//     those there the evidence gate has nothing left to decide;
//   - the answer model is told what is meant (questionSection), and is shown
//     the image of a figure when it takes images (withAboutImage).

const (
	maxAboutRunes = 1200
	// maxAboutAround bounds the text around a short selection.
	maxAboutAround  = 600
	maxAboutSources = 6
	// maxAboutImageBytes is what an image may weigh to be sent to the model.
	maxAboutImageBytes = 8 << 20
)

// About is what a follow-up was asked about: Text, or a figure or table of
// a paper. It is stored with the conversation and shown with the question.
type About struct {
	Text string `json:"text,omitempty"`
	// DocID and Figure (the key inside its paper) name a figure or table;
	// the rest describes it.
	DocID  string `json:"doc_id,omitempty"`
	Figure string `json:"figure,omitempty"`
	Kind   string `json:"kind,omitempty"`
	Label  string `json:"label,omitempty"`
	Paper  string `json:"paper,omitempty"`
}

// aboutRequest is About as a client asks for it.
type aboutRequest struct {
	// Text is a passage of an answer, as the reader saw it, and
	// ConversationID the turn whose answer it is from.
	Text           string `json:"text"`
	ConversationID string `json:"conversation_id"`
	DocID          string `json:"doc_id"`
	Figure         string `json:"figure"`
}

// aboutContext is About with what the pipelines need of it.
type aboutContext struct {
	About
	// around is the paragraph a short selection stands in.
	around string
	// sources are what the passage cites, or the figure itself.
	sources []Source
}

var (
	errAboutNeedsParent = errors.New("about needs parent_id: it points at something in an earlier answer")
	errAboutGone        = errors.New("this figure is no longer available")
)

// resolveAbout checks what a request points at and reads what it rests on;
// nil when it points at nothing. The caller answers an error with status.
func resolveAbout(ctx context.Context, email string, req *createRequest) (about *aboutContext, status int, err error) {
	r := req.About
	if r == nil || (strings.TrimSpace(r.Text) == "" && r.Figure == "") {
		return nil, 0, nil
	}
	if req.ParentID == "" {
		return nil, http.StatusBadRequest, errAboutNeedsParent
	}
	if r.Figure != "" {
		a, err := aboutFigure(email, r.DocID, r.Figure)
		if err != nil {
			return nil, http.StatusNotFound, err
		}
		return a, 0, nil
	}
	a := &aboutContext{About: About{Text: truncateWithEllipsis(r.Text, maxAboutRunes)}}
	if conv, err := db.GetConversation(r.ConversationID); err != nil || conv.UserEmail != email {
		// The text alone still says what is meant.
		logging.Ctx(ctx).Warnf("[about] the answer a passage is from was not found: %v", err)
	} else {
		a.around, a.sources = passageOf(conv.StructuredAnswer, decodeStoredSources(conv.Sources), a.Text)
	}
	return a, 0, nil
}

func aboutFigure(email, docID, key string) (*aboutContext, error) {
	if _, ok := db.ReadableDocumentOwner(email, docID); !ok {
		return nil, errAboutGone
	}
	f, err := db.GetDocumentFigure(docID, key)
	if err != nil || f == nil {
		return nil, errAboutGone
	}
	doc, err := db.GetDocument(docID)
	if err != nil {
		return nil, errAboutGone
	}
	paper := Source{DocID: docID, FileName: doc.FileName, Authors: doc.Authors, Description: doc.Description, Version: doc.Version}
	return &aboutContext{
		About: About{
			DocID: docID, Figure: f.Key, Kind: f.Kind, Label: f.Label,
			Paper: firstNonEmpty(doc.Description, doc.FileName),
		},
		sources: []Source{figureSource(paper, *f)},
	}, nil
}

// json is what is stored of a, nil for nothing.
func (a *aboutContext) json() json.RawMessage {
	if a == nil {
		return nil
	}
	out, err := json.Marshal(a.About)
	if err != nil {
		return nil
	}
	return out
}

// response is a as the reply carries it, nil for nothing.
func (a *aboutContext) response() *About {
	if a == nil {
		return nil
	}
	return &a.About
}

// name is a figure or table in words, "" for a passage.
func (a About) name() string {
	if a.Label == "" {
		return ""
	}
	if a.Paper == "" {
		return a.Label
	}
	return fmt.Sprintf("%s of “%s”", a.Label, a.Paper)
}

// questionAbout is an earlier question with what it was asked about, for the
// history a later one is read against.
func questionAbout(query string, raw json.RawMessage) string {
	var a About
	if len(raw) == 0 || json.Unmarshal(raw, &a) != nil {
		return query
	}
	if name := a.name(); name != "" {
		return fmt.Sprintf("%s (asked about %s)", query, name)
	}
	if a.Text != "" {
		return fmt.Sprintf("%s (asked about this passage: “%s”)", query, truncateWithEllipsis(strings.Join(strings.Fields(a.Text), " "), 200))
	}
	return query
}

// plannerContext says what the question is about, for the query planner.
func (a *aboutContext) plannerContext() string {
	if a == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("What the reader points at with this question: ")
	if name := a.name(); name != "" {
		b.WriteString(name)
		if len(a.sources) > 0 {
			fmt.Fprintf(&b, ". Its caption: %s", truncateWithEllipsis(a.sources[0].Figure.Caption, maxAboutAround))
		}
	} else {
		fmt.Fprintf(&b, "this passage of an earlier answer: “%s”", a.Text)
		if a.around != "" {
			fmt.Fprintf(&b, "\nThe paragraph it stands in: “%s”", a.around)
		}
	}
	b.WriteString("\n“This”, “it” and a question without a subject mean that, not the last answer as a whole: \"standalone_question\" names it, and \"search_queries\" search for its subject matter.\n")
	return b.String()
}

// questionSection says what the question is about, for the answer model.
func (a *aboutContext) questionSection() string {
	if a == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("## What the question is about\n\n")
	if name := a.name(); name != "" {
		where := "which is among the sources above"
		if !a.hasSources() {
			where = "which is not among the sources above: say so where the answer would need it"
		}
		fmt.Fprintf(&b, "The reader pointed at %s, %s. The question is about it.\n\n", name, where)
		return b.String()
	}
	fmt.Fprintf(&b, "The reader selected this passage of an earlier answer, and the question is about it:\n\n> %s\n\n", strings.ReplaceAll(a.Text, "\n", "\n> "))
	if a.around != "" {
		fmt.Fprintf(&b, "It stands in this paragraph:\n\n> %s\n\n", a.around)
	}
	b.WriteString("The passage says what is meant. It is not a source: what you say about it still needs a [primary] block above, and where those do not bear it out, say so. Answer about the passage only; do not repeat the rest of that answer.\n\n")
	return b.String()
}

// searchText is a's own words, as a search variant when the planner failed.
func (a *aboutContext) searchText() string {
	if a == nil {
		return ""
	}
	if a.Figure != "" && len(a.sources) > 0 {
		return truncateRunes(a.sources[0].Figure.Caption, 300)
	}
	return truncateRunes(a.Text, 300)
}

// docIDs are the library papers a is from, in order.
func (a *aboutContext) docIDs() []string {
	if a == nil {
		return nil
	}
	return priorTurn{Sources: a.sources}.focusDocIDs()
}

// hasSources reports whether anything a rests on may be used (settleAbout).
func (a *aboutContext) hasSources() bool { return a != nil && len(a.sources) > 0 }

// aboutPlan fits the plan to a question that points at something. Asked to
// put a passage "in simpler words", the planner reads the question as
// reworking the previous answer, which would be answered with all of that
// answer again; and a question about something in the conversation is never
// a new topic.
func (a *aboutContext) aboutPlan(plan queryPlan) queryPlan {
	if a == nil {
		return plan
	}
	switch plan.followUp {
	case followUpReformat:
		plan.followUp = followUpDrillDown
	case followUpNewTopic, "":
		plan.followUp = followUpElaborate
	}
	return plan
}

// evidence is how strong a question's evidence counts as, given what its
// search found: a question that points at something has that to go on.
func (h answerHistory) evidence(found evidenceLevel) evidenceLevel {
	if h.About.hasSources() {
		return evidenceStrong
	}
	return found
}

// settleAbout drops the sources hist.About may not use: those whose paper is
// gone, no longer readable by the reader or outside the question's scope,
// the checks a carried passage gets.
func settleAbout(ctx context.Context, hist *answerHistory, searchUserID string, scope CollectionScope) {
	if hist.About == nil {
		return
	}
	kept, _ := carriedSources(ctx, *hist, searchUserID, scope, hist.About.sources)
	if len(scope.DocIDs) == 1 {
		// One paper is open: it is answered from that paper alone.
		kept = slices.DeleteFunc(kept, func(s Source) bool { return s.External })
	}
	about := *hist.About
	about.sources = kept
	hist.About = &about
	kind := "passage"
	if about.Figure != "" {
		kind = about.Kind
	}
	oteltrace.SpanFromContext(ctx).SetAttributes(
		attribute.String("rag.about", kind),
		attribute.Int("rag.about.sources", len(kept)),
	)
}

// withAboutSources adds to sources what the question points at rests on,
// unless it is there. Call settleAbout first.
func withAboutSources(hist answerHistory, sources []Source) []Source {
	if !hist.About.hasSources() {
		return sources
	}
	merged, _, _ := mergeCarried(sources, hist.About.sources)
	return merged
}

// openFigureImage reads a figure's stored image; tests replace it.
var openFigureImage = func(ctx context.Context, docID, key string) ([]byte, error) {
	obj, err := blob.Open(ctx, blob.FigureBlobName(docID, key))
	if err != nil {
		return nil, err
	}
	defer obj.Close()
	if obj.Size() == 0 || obj.Size() > maxAboutImageBytes {
		return nil, fmt.Errorf("image of %d bytes", obj.Size())
	}
	return io.ReadAll(io.LimitReader(obj, maxAboutImageBytes))
}

// aboutImageIntro precedes the image. It lifts figuresAppendix's rule that
// figures are known by their caption alone, for this one.
const aboutImageIntro = `The image below is [Source %d], %s, which the question is about. For this one you have the image itself, not only its caption, so the rule against describing what you would have to see does not apply to it: read it, and explain what it shows where that answers the question. Say only what can be made out. Give a value read off an axis as approximate, and say so when the image is too small or unclear to tell. Cite [Source %d] for what you read from it, quoting its caption.`

// withAboutImage adds the image of the figure the question is about to the
// answer prompt, when model takes images. The figure is marked as seen, so
// that the checks which only have its caption leave what is said about its
// image alone. Without the image the question is answered from the caption
// and the paper's text.
func withAboutImage(ctx context.Context, messages []llm.Message, model string, hist answerHistory, sources []Source) []llm.Message {
	if hist.About == nil || hist.About.Figure == "" || len(messages) == 0 || !llm.TakesImages(model) {
		return messages
	}
	for i := range sources {
		f := sources[i].Figure
		if f == nil || sources[i].DocID != hist.About.DocID || f.Key != hist.About.Figure {
			continue
		}
		data, err := openFigureImage(ctx, sources[i].DocID, f.Key)
		if err != nil {
			logging.Ctx(ctx).Warnf("[about] figure image not read (answering from its caption): %v", err)
			return messages
		}
		contentType := http.DetectContentType(data)
		if contentType != "image/png" && contentType != "image/jpeg" {
			return messages
		}
		out := append([]llm.Message(nil), messages...)
		last := &out[len(out)-1]
		last.Images = append(last.Images[:len(last.Images):len(last.Images)], llm.Image{
			ContentType: contentType, Data: data, Width: f.Width, Height: f.Height,
			Intro: fmt.Sprintf(aboutImageIntro, i+1, hist.About.name(), i+1),
		})
		f.seen = true
		oteltrace.SpanFromContext(ctx).SetAttributes(attribute.Bool("rag.about.image", true))
		return out
	}
	return messages
}

// citesSeenFigure reports whether any of the cited sources (0-based) is a
// figure whose image the answer model was shown.
func citesSeenFigure(sources []Source, cited []int) bool {
	for _, i := range cited {
		if i >= 0 && i < len(sources) && sources[i].Figure != nil && sources[i].Figure.seen {
			return true
		}
	}
	return false
}

// ── Finding a selected passage in its answer ─────────────────

var partCiteRe = regexp.MustCompile(`\{cite:(\d+)\}`)

// passageOf finds the paragraphs, list items or table rows of a stored
// answer that text was selected from, and returns the first one's text, when
// it says more than text does, and the passages they cite. The reader's
// selection is what the page shows, without markdown and with citation
// numbers and formulas set, so it is matched by its words.
func passageOf(structured string, sources []Source, text string) (around string, cited []Source) {
	var answer CitedAnswer
	if json.Unmarshal([]byte(structured), &answer) != nil {
		return "", nil
	}
	want := passageWords(text)
	if len(want) == 0 {
		return "", nil
	}
	seen := map[int]bool{}
	add := func(refs []AnswerReference, n int) {
		if n < 0 || n >= len(refs) {
			return
		}
		i := refs[n].SourceIndex - 1
		if i < 0 || i >= len(sources) || seen[i] || len(cited) == maxAboutSources || strings.TrimSpace(sources[i].Text) == "" {
			return
		}
		seen[i] = true
		cited = append(cited, sources[i])
	}
	for _, part := range answer.Parts {
		matched, marked := false, false
		for _, line := range strings.Split(part.Markdown, "\n") {
			plain := strings.TrimSpace(partCiteRe.ReplaceAllString(line, ""))
			have := passageWords(plain)
			if !sharesPassage(want, have) {
				continue
			}
			matched = true
			if around == "" && len(have) > len(want)+3 {
				around = truncateWithEllipsis(plain, maxAboutAround)
			}
			for _, m := range partCiteRe.FindAllStringSubmatch(line, -1) {
				marked = true
				var n int
				if _, err := fmt.Sscanf(m[1], "%d", &n); err == nil {
					add(part.References, n)
				}
			}
		}
		// A paragraph without a marker of its own rests on its part's.
		if matched && !marked {
			for n := range part.References {
				add(part.References, n)
			}
		}
	}
	return around, cited
}

// sharesPassage reports whether a selection and a line of the answer are of
// the same passage: most of the shorter one's words are in the other. A
// selection of a few words has to be there whole.
func sharesPassage(selected, line map[string]bool) bool {
	if len(line) == 0 {
		return false
	}
	shared := 0
	for w := range selected {
		if line[w] {
			shared++
		}
	}
	if len(selected) <= 4 {
		return shared == len(selected)
	}
	return shared >= 3 && float64(shared) >= 0.7*float64(min(len(selected), len(line)))
}

func passageWords(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		out[w] = true
	}
	return out
}

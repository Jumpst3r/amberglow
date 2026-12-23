package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"go.opentelemetry.io/otel/attribute"
	oteltrace "go.opentelemetry.io/otel/trace"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/llm"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/rag"
)

// Figures and tables in answers.
//
// The papers' figures and tables (rag/figures_detect.go) take part in an
// answer as sources of their own: the text of one is its caption, with a
// table's cells below it, so it is cited, quoted, checked, listed and opened
// in the PDF like any passage. On top of that a part of the answer can show
// one: its number goes in AnswerPart.Figures, and the client draws the image
// under that part.
//
// attachFigures adds the ones that bear on the question once the passages are
// chosen. They never take a passage's place, and never count as evidence for
// answering at all: the evidence gate has judged the passages alone. The
// model decides which to show and where (figuresAppendix), and settleFigures
// holds that choice to a few rules in code.

// SourceFigure marks a source that is a figure or table of its paper.
type SourceFigure struct {
	Key     string `json:"key"`   // names it inside its paper: "figure-2"
	Kind    string `json:"kind"`  // rag.FigureKindFigure or FigureKindTable
	Label   string `json:"label"` // as printed: "Figure 2"
	Caption string `json:"caption"`
	Width   int    `json:"width"`
	Height  int    `json:"height"`
	// context is what the paper says about it, and cut whether Text leaves
	// out the end of the table. For the prompt only.
	context string
	cut     bool
	// seen is set when the answer model was shown the image itself
	// (withAboutImage).
	seen bool
}

const (
	// maxFigureSources bounds the figures and tables an answer is offered,
	// and maxFigureSourceChars their text: some 2,500 tokens in all.
	maxFigureSources     = 8
	maxFigureSourceChars = 9000
	// The same when the papers are read in full, which costs many times
	// that already.
	maxFullTextFigureSources     = 12
	maxFullTextFigureSourceChars = 16000
	// maxFigureContextShare is the most of a known context window (in
	// characters, see fullContextCharsPerToken) that they may take.
	maxFigureContextShare = 0.1
	// maxTableChars and maxFigureContextChars bound one table's text and
	// what the paper says about one item.
	maxTableChars         = 2400
	maxFigureContextChars = 600
	// minFigureScore is the least a figure must score to be offered
	// (scoreFigure).
	minFigureScore = 1.0
	// maxShownFigures bounds the figures and tables one answer shows, and
	// maxCitedFigures those shown because a part cites them although the
	// model did not ask to show them.
	maxShownFigures = 4
	maxCitedFigures = 2
)

// listDocumentFigures is db.ListDocumentFigures, replaced in tests.
var listDocumentFigures = func(docIDs []string) ([]db.DocumentFigure, error) {
	if db.DB == nil {
		return nil, nil
	}
	return db.ListDocumentFigures(docIDs)
}

// attachFigures appends to sources the figures and tables of their papers
// that bear on the question. The sources keep their order and numbers. One
// that is there already, carried over from the previous answer, is kept and
// refreshed. fullText says the sources are the papers' whole text. A failure
// leaves the sources as they are: figures are an addition to an answer.
func attachFigures(ctx context.Context, question string, sources []Source, fullText bool) []Source {
	var docIDs []string
	first := map[string]Source{}
	for _, s := range sources {
		if s.External || s.DocID == "" {
			continue
		}
		if _, ok := first[s.DocID]; !ok {
			first[s.DocID] = s
			docIDs = append(docIDs, s.DocID)
		}
	}
	docIDs = libraryDocIDs(docIDs)
	if len(docIDs) == 0 {
		return sources
	}
	figures, err := listDocumentFigures(docIDs)
	if err != nil {
		logging.Ctx(ctx).Warnf("[figures] list figures (answering without): %v", err)
		return sources
	}
	limit, budget := maxFigureSources, maxFigureSourceChars
	if fullText {
		limit, budget = maxFullTextFigureSources, maxFullTextFigureSourceChars
	}
	if window := llm.ContextTokens(); window > 0 {
		budget = min(budget, int(float64(window)*fullContextCharsPerToken*maxFigureContextShare))
	}

	out := append([]Source(nil), sources...)
	byKey := map[string]db.DocumentFigure{}
	for _, f := range figures {
		byKey[figureID(f.DocumentID, f.Key)] = f
	}
	present := map[string]bool{}
	for i, s := range out {
		if s.Figure == nil {
			continue
		}
		id := figureID(s.DocID, s.Figure.Key)
		f, ok := byKey[id]
		if !ok || present[id] {
			// Its paper was read again and has it no more: what the caption
			// says can still be cited, but there is no image to show.
			out[i].Figure = nil
			continue
		}
		present[id] = true
		out[i].Figure = figureSource(s, f).Figure
		limit--
		budget -= len(s.Text)
	}

	perDoc := 3
	switch {
	case fullText:
		perDoc = limit
	case len(docIDs) <= 2:
		perDoc = 6
	case len(docIDs) <= 4:
		perDoc = 4
	}
	taken := map[string]int{}
	added := 0
	for _, f := range rankFigures(question, sources, docIDs, figures, fullText) {
		if added >= limit {
			break
		}
		if present[figureID(f.DocumentID, f.Key)] || taken[f.DocumentID] >= perDoc {
			continue
		}
		s := figureSource(first[f.DocumentID], f)
		cost := len(s.Text) + len(s.Figure.context)
		if cost > budget {
			continue
		}
		budget -= cost
		taken[f.DocumentID]++
		added++
		out = append(out, s)
	}
	oteltrace.SpanFromContext(ctx).SetAttributes(
		attribute.Int("rag.figures.known", len(figures)),
		attribute.Int("rag.figures.offered", added+len(present)),
	)
	return out
}

// figureQuestion is the text a question's figures are chosen by: the
// question as asked, which may name one, and as resolved by the conversation.
func figureQuestion(query string, hist answerHistory) string {
	if resolved := hist.resolvedQuery(query); resolved != query {
		return query + "\n" + resolved
	}
	return query
}

func figureID(docID, key string) string { return docID + "\x00" + key }

// figureSource is a figure or table as a source; paper is any source of the
// same paper.
func figureSource(paper Source, f db.DocumentFigure) Source {
	text := strings.TrimSpace(f.Caption)
	cut := false
	if body := strings.Trim(f.Body, "\n"); strings.TrimSpace(body) != "" {
		var kept string
		kept, cut = cutAtLine(body, maxTableChars)
		text += "\n\n" + kept
	}
	mentions := ""
	for _, m := range f.Mentions {
		if len(mentions)+len(m) > maxFigureContextChars {
			break
		}
		if mentions != "" {
			mentions += "\n"
		}
		mentions += m
	}
	return Source{
		DocID:          paper.DocID,
		FileName:       paper.FileName,
		Page:           f.Page,
		SectionHeading: f.Label,
		Text:           text,
		Authors:        paper.Authors,
		Description:    paper.Description,
		Version:        paper.Version,
		ChunkIndex:     -1,
		Role:           RoleBody,
		Figure: &SourceFigure{
			Key:     f.Key,
			Kind:    f.Kind,
			Label:   f.Label,
			Caption: strings.TrimSpace(f.Caption),
			Width:   f.Width,
			Height:  f.Height,
			context: mentions,
			cut:     cut,
		},
	}
}

// promptContext is what follows the item's text in the prompt: what the
// paper says about it, which may be read but not quoted from here.
func (f *SourceFigure) promptContext() string {
	context := f.context
	if f.cut {
		context = strings.TrimSpace("The table has more rows in the paper than are given here.\n" + context)
	}
	if context == "" {
		return ""
	}
	return "\n[context after]\n" + context + "\n[/context after]"
}

// cutAtLine returns the lines of s that fit in limit bytes, and whether any
// were left out.
func cutAtLine(s string, limit int) (string, bool) {
	if len(s) <= limit {
		return s, false
	}
	if i := strings.LastIndexByte(s[:limit], '\n'); i > 0 {
		return s[:i], true
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit], true
}

var (
	asksForFigureRe = regexp.MustCompile(`(?i)\b(?:figures?|fig|diagrams?|plots?|charts?|graphs?|curves?|images?|pictures?|visuali[sz]\w*|illustrat\w*|architectures?|pipelines?|workflows?|overview|show me|look like|looks like)\b`)
	asksForTableRe  = regexp.MustCompile(`(?i)\b(?:tables?|compar\w*|numbers?|results?|scores?|benchmarks?|accurac\w+|performance|ablations?|hyper-?parameters?|datasets?|how (?:much|many|well)|better|best|outperform\w*)\b`)
)

// rankFigures orders the figures and tables that bear on the question, best
// first. What counts:
//
//   - the question names it ("explain Figure 3");
//   - a retrieved passage names it: the search found the text that discusses
//     it. The better the passage's place, the more it counts;
//   - its caption, or what the paper says about it, shares words with the
//     question, rarer words counting for more;
//   - it is printed on the page of a retrieved passage;
//   - the question asks for something of its kind, a plot or a comparison.
//
// The last two only add to one of the others. When the papers are read in
// full, every passage is there and nothing is left out for want of a sign,
// so the ones the paper itself refers to most come next.
func rankFigures(question string, sources []Source, docIDs []string, figures []db.DocumentFigure, fullText bool) []db.DocumentFigure {
	docRank := map[string]int{}
	for i, id := range docIDs {
		docRank[id] = i
	}
	named := map[string]bool{}
	for _, key := range rag.FigureRefKeys(question) {
		named[key] = true
	}
	mentioned, nearby := map[string]float64{}, map[string]float64{}
	if !fullText {
		for i, s := range sources {
			if s.External || s.Figure != nil {
				continue
			}
			weight := 1 / (1 + float64(i)/6)
			for _, key := range rag.FigureRefKeys(s.Text) {
				id := figureID(s.DocID, key)
				mentioned[id] = math.Max(mentioned[id], weight)
			}
			page := pageID(s.DocID, s.Page)
			nearby[page] = math.Max(nearby[page], weight)
		}
	}

	type words struct{ caption, context map[string]float64 }
	texts := make([]words, len(figures))
	df := map[string]int{}
	for i, f := range figures {
		texts[i] = words{placementTerms(f.Caption), placementTerms(strings.Join(f.Mentions, " "))}
		for t := range texts[i].caption {
			df[t]++
		}
	}
	asked := placementTerms(question)
	for _, w := range []string{"figure", "table", "diagram", "plot", "chart", "show", "explain"} {
		delete(asked, placementStem(w))
	}
	total := 0.0
	for t, boost := range asked {
		asked[t] = boost * math.Log(1+float64(len(figures)+1)/float64(df[t]+1))
		total += asked[t]
	}
	shared := func(have map[string]float64) float64 {
		if total == 0 {
			return 0
		}
		sum := 0.0
		for t, w := range asked {
			if _, ok := have[t]; ok {
				sum += w
			}
		}
		return sum / total
	}
	wantsFigure, wantsTable := asksForFigureRe.MatchString(question), asksForTableRe.MatchString(question)

	type scored struct {
		f     db.DocumentFigure
		score float64
	}
	var ranked []scored
	for i, f := range figures {
		score := 0.0
		if named[f.Key] {
			score += 10 / (1 + float64(docRank[f.DocumentID])/4)
		}
		score += 2.5 * mentioned[figureID(f.DocumentID, f.Key)]
		score += 4*shared(texts[i].caption) + 1.5*shared(texts[i].context)
		if fullText {
			score += minFigureScore + 0.2*float64(len(f.Mentions))
		}
		if score > 0 {
			score += 0.5 * nearby[pageID(f.DocumentID, f.Page)]
			if f.Kind == rag.FigureKindFigure && wantsFigure || f.Kind == rag.FigureKindTable && wantsTable {
				score += 0.5
			}
		}
		if score >= minFigureScore {
			ranked = append(ranked, scored{f, score})
		}
	}
	sort.SliceStable(ranked, func(a, b int) bool { return ranked[a].score > ranked[b].score })
	out := make([]db.DocumentFigure, len(ranked))
	for i, r := range ranked {
		out[i] = r.f
	}
	return out
}

func pageID(docID string, page int) string { return neighborKey(docID, page) }

// hasFigures reports whether any source is a figure or table that can be
// shown.
func hasFigures(sources []Source) bool {
	for _, s := range sources {
		if s.Figure != nil {
			return true
		}
	}
	return false
}

// figuresAppendix is added to the answer prompt when figures or tables are
// among the sources.
const figuresAppendix = `## Figures and tables

Some sources are figures or tables of the papers. Their header names them, as in "[Source 12] Figure 2 (figure), Page: 5". The [primary] block of one is its caption, followed for a table by the table's own text, columns apart; its [context after] is what the paper says about it. They are sources like any other: cite one with {cite:N}, quoting its caption or, for a number in a table, the table's row as printed.

The reader can also be shown the item itself, exactly as printed in the paper. To show one, put its [Source N] number in a part's "figures" array: the image appears directly below that part's text, with its label, its caption and its paper.

- Show an item when seeing it helps the reader understand the answer: the architecture or procedure you are explaining, the plot behind a trend you report, the table your numbers come from. When the question asks about a figure or table that is among the sources, show it. Leave "figures" empty where nothing listed fits; a loosely related image is worse than none.
- Show each item once, and three at most in one answer. Prefer the one that carries the point over several that repeat it.
- End the part right after the paragraph that discusses the item, so the image follows that paragraph, and name it there by its label ("Figure 2 of Smith et al. (2021) shows ..."). That part must also cite the item or its paper.
- You are given a figure's caption, not its image. Say only what its caption and the papers' text state about it. Never describe curves, colours, positions or values you would have to see.
- Do not copy out a table that you show. Write a table of your own only to select or combine what the reader needs.
- "figures" takes only numbers of sources marked (figure) or (table).`

// citedAnswerFiguresSchema is citedAnswerSchema with the "figures" array in
// every part.
var citedAnswerFiguresSchema = func() json.RawMessage {
	s := strings.Replace(string(citedAnswerSchema),
		`"required": ["markdown", "references"],`,
		`"required": ["markdown", "references", "figures"],`, 1)
	s = strings.Replace(s,
		`"markdown": { "type": "string" },`,
		`"markdown": { "type": "string" },
              "figures": { "type": "array", "items": { "type": "integer" } },`, 1)
	return json.RawMessage(s)
}()

// answerSchemaFor is the output schema of an answer from these sources: a
// part can only show figures where there are some to show.
func answerSchemaFor(sources []Source) json.RawMessage {
	if hasFigures(sources) {
		return citedAnswerFiguresSchema
	}
	return citedAnswerSchema
}

// figureGuidance is the prompt section of the figures among the sources.
func figureGuidance(sources []Source) string {
	if !hasFigures(sources) {
		return ""
	}
	return "\n\n" + figuresAppendix
}

// figureReviewNote follows the sources in the prompts that review and revise
// a draft (critique.go), which do not carry the answer contract.
func figureReviewNote(sources []Source) string {
	if !hasFigures(sources) {
		return ""
	}
	return "\n\nSources marked (figure) or (table) are figures and tables of the papers: the [primary] block is the caption, with a table's own text below it. A part's \"figures\" array holds the [Source N] numbers of those the reader is shown as an image directly below that part. Keep each on the part that discusses it, which must cite the same paper; show each once and three at most, and none that does not help." + seenFigureNote(sources)
}

// seenFigureNote tells a reviewer, who only has the caption, that the
// answer's writer had the image (withAboutImage).
func seenFigureNote(sources []Source) string {
	for i, s := range sources {
		if s.Figure != nil && s.Figure.seen {
			return fmt.Sprintf(" The draft was written with the image of [Source %d] in view, which you do not have: what it describes of that image is not unsupported because the caption leaves it out. Keep those descriptions as they are.", i+1)
		}
	}
	return ""
}

// figurePlacer settles which figures the parts of one answer show, part by
// part in order.
type figurePlacer struct {
	sources []Source
	shown   map[int]bool
	cited   int
}

func newFigurePlacer(sources []Source) *figurePlacer {
	return &figurePlacer{sources: sources, shown: map[int]bool{}}
}

// figure returns the figure numbered n (1-based), nil when n is not one that
// can be shown.
func (p *figurePlacer) figure(n int) *Source {
	if n < 1 || n > len(p.sources) || p.sources[n-1].Figure == nil {
		return nil
	}
	return &p.sources[n-1]
}

// settle cuts part.Figures down to those the part may show: a figure or
// table among the sources, of a paper the part cites (the references are
// verified by now, so an image never stands beside text its paper does not
// back), not shown above, and no more than maxShownFigures in the answer.
// An item the part cites is shown as well (up to maxCitedFigures): its
// caption or its cells are the evidence, so the reader sees them.
func (p *figurePlacer) settle(part *AnswerPart) {
	papers := map[string]bool{}
	for _, r := range part.References {
		if r.SourceIndex >= 1 && r.SourceIndex <= len(p.sources) {
			papers[p.sources[r.SourceIndex-1].DocID] = true
		}
	}
	var kept []int
	show := func(n int) bool {
		s := p.figure(n)
		if s == nil || p.shown[n] || !papers[s.DocID] || len(p.shown) >= maxShownFigures {
			return false
		}
		p.shown[n] = true
		kept = append(kept, n)
		return true
	}
	for _, n := range part.Figures {
		show(n)
	}
	for _, r := range part.References {
		if p.cited < maxCitedFigures && show(r.SourceIndex) {
			p.cited++
		}
	}
	part.Figures = kept
}

// settleFigures settles the figures of a whole verified answer (figurePlacer).
func settleFigures(answer *CitedAnswer, sources []Source) {
	if answer == nil {
		return
	}
	p := newFigurePlacer(sources)
	for i := range answer.Parts {
		p.settle(&answer.Parts[i])
	}
}

// pruneFigures drops the figures of parts that no longer cite their paper
// after the final checks edited the answer. Unlike settleFigures it adds
// none, so what the reader saw while the answer was written does not grow.
// answer is returned as it is when nothing goes, and never modified.
func pruneFigures(ctx context.Context, answer *CitedAnswer, sources []Source) *CitedAnswer {
	if answer == nil {
		return nil
	}
	out, shown := answer, 0
	for i, part := range answer.Parts {
		p := newFigurePlacer(sources)
		p.cited = maxCitedFigures
		settled := part
		p.settle(&settled)
		shown += len(settled.Figures)
		if len(settled.Figures) == len(part.Figures) {
			continue
		}
		if out == answer {
			out = cloneAnswer(answer)
		}
		out.Parts[i].Figures = settled.Figures
	}
	if hasFigures(sources) {
		oteltrace.SpanFromContext(ctx).SetAttributes(attribute.Int("rag.figures.shown", shown))
	}
	return out
}

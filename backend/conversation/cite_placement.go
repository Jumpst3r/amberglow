package conversation

import (
	"math"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.opentelemetry.io/otel/attribute"
	oteltrace "go.opentelemetry.io/otel/trace"
)

// Citation placement: putting each marker on the sentence its quote
// supports, decided in code.
//
// The model writes the markers, and it often writes fewer than the
// references it lists, or numbers them out of step with the list: a part
// lists six quotes, its prose carries {cite:0} to {cite:2}, and the other
// three have no marker at all. The client shows such references at the end
// of the part, stacked on its last sentence, and the sentences they support
// read as uncited. Or a paragraph's closing sentence collects the markers of
// the sentences before it.
//
// placeCitations scores every reference's quote against every sentence of
// its part by shared content words, numbers and names (weighted by how rare
// they are in the part), and:
//
//  1. gives a reference with no marker one on the sentence its quote
//     clearly matches best, anywhere in the part's prose;
//  2. moves a marker to a sentence of the same section that its quote
//     clearly matches better, when the sentence it leaves keeps another
//     marker, collects markers that belong elsewhere, or sums up; or when
//     the new sentence is not one the marker already vouches for (an
//     uncited sentence right before it) and is uncited, or the quote does
//     not match the old one at all;
//  3. adds a reference's marker to an uncited claim after it, with no
//     marker of its own or later in its paragraph or list item, when the
//     quote clearly supports both.
//
// It never removes a reference, never moves a marker across a heading or
// out of or into a table row, fenced block, display formula or lead-in,
// and leaves a marker where it is when no sentence is clearly better. The
// references are then renumbered in the order their markers first appear,
// so the numbers read in sequence. It is the first step of the integrity
// pass (integrity.go), so the checks after it judge each sentence by the
// quotes that belong to it.

// citePlacementEnabled reads CITE_PLACEMENT: "off" leaves the markers where
// the model put them.
func citePlacementEnabled() bool {
	return !strings.EqualFold(strings.TrimSpace(os.Getenv("CITE_PLACEMENT")), "off")
}

// placementOutcome counts what placement did, for the integrity span.
type placementOutcome struct {
	// placed: references without a marker given one; moved: markers moved
	// to another sentence; added: markers repeated on an uncited claim.
	placed, moved, added int
	// left: references whose quote fits another sentence clearly better,
	// or that have no marker, left as they are.
	left int
	// unmarked: claim-like sentences carrying no marker in the end;
	// uncovered: those of them that no later marker in their paragraph or
	// list item vouches for either.
	unmarked, uncovered int
}

func (o placementOutcome) changed() bool { return o.placed+o.moved+o.added > 0 }

func setPlacementAttrs(span oteltrace.Span, o placementOutcome) {
	span.SetAttributes(
		attribute.Int("rag.placement.placed", o.placed),
		attribute.Int("rag.placement.moved", o.moved),
		attribute.Int("rag.placement.added", o.added),
		attribute.Int("rag.placement.left", o.left),
		attribute.Int("rag.placement.unmarked_claims", o.unmarked),
		attribute.Int("rag.placement.uncovered_claims", o.uncovered),
	)
}

// Placement thresholds. A quote matches a sentence clearly when they share
// at least two terms (or one number or name) and the fit (shared weight
// over the root of the sentence's weight) reaches placementClearFit. A
// sentence is clearly better than another at placementRatio times its fit
// and placementMargin more; one in another paragraph or list item needs
// placementCrossRatio. A quote whose fit stays under placementWeakFit does
// not support the sentence carrying it.
const (
	placementClearFit   = 0.9
	placementWeakFit    = 0.35
	placementRatio      = 1.6
	placementCrossRatio = 2.2
	placementMargin     = 0.4
	// placementTieRatio: an unmarked reference whose quote fits two
	// sentences of the same block about as well goes on the later one, so
	// its marker vouches for both.
	placementTieRatio = 0.85
	// placementBothRatio: a quote supports the sentence it is on as well
	// as an uncited one before it when its fit there is at least this share
	// of its fit on the uncited one.
	placementBothRatio = 0.7
	// placementMassFloor keeps a short sentence from winning on one word.
	placementMassFloor = 8.0
)

// placeSentence is one sentence of a part that placement scores.
type placeSentence struct {
	line, seg int
	block     int
	section   int
	frame     int
	terms     map[string]float64 // term → boost
	mass      float64
	papers    map[int]bool // papers the sentence (or its block) names
	target    bool         // may receive a marker
	claim     bool
	summing   bool // sums up or qualifies what came before
}

// placeCitations returns answer with its markers placed (answer itself is
// never modified; it is returned as it is when nothing moves). x may be nil.
func placeCitations(answer *CitedAnswer, sources []Source, x *paperIndex) (*CitedAnswer, placementOutcome) {
	var total placementOutcome
	if answer == nil {
		return answer, total
	}
	var out *CitedAnswer
	for pi, part := range answer.Parts {
		md, o := placePart(part, sources, x)
		total.placed += o.placed
		total.moved += o.moved
		total.added += o.added
		total.left += o.left
		total.unmarked += o.unmarked
		total.uncovered += o.uncovered
		if !o.changed() {
			continue
		}
		if out == nil {
			out = cloneAnswer(answer)
		}
		out.Parts[pi].Markdown = md
		renumberByAppearance(&out.Parts[pi])
	}
	if out == nil {
		return answer, total
	}
	return out, total
}

// placePart places one part's markers and returns its new markdown.
func placePart(part AnswerPart, sources []Source, x *paperIndex) (string, placementOutcome) {
	var o placementOutcome
	nrefs := len(part.References)
	if nrefs == 0 || strings.TrimSpace(part.Markdown) == "" {
		return part.Markdown, o
	}
	lines := splitAnswerLines(part.Markdown)
	blocks := layoutBlocks(lines)
	sents, pinned := placementSentences(lines, blocks, nrefs, x)
	if len(sents) == 0 {
		return part.Markdown, o
	}
	// Where each reference's markers are: sentence indices.
	pos := make([][]int, nrefs)
	for si, s := range sents {
		for _, n := range uniqueInts(citedIndices(lines[s.line].segs[s.seg].text, nrefs)) {
			pos[n] = append(pos[n], si)
		}
	}
	refTerms := make([]map[string]float64, nrefs)
	for r, ref := range part.References {
		refTerms[r] = placementTerms(ref.Quote)
	}
	fit, shared := placementFits(sents, refTerms, part.References, sources, x)
	clear := func(r, s int) bool {
		return sents[s].target && shared[r][s] && fit[r][s] >= placementClearFit
	}
	marked := func(s int) int {
		n := 0
		for r := range pos {
			for _, p := range pos[r] {
				if p == s {
					n++
				}
			}
		}
		return n
	}
	changed := false

	// 1. References without a marker.
	for r := 0; r < nrefs; r++ {
		if pinned[r] || len(pos[r]) > 0 {
			continue
		}
		best := -1
		for s := range sents {
			if clear(r, s) && (best < 0 || fit[r][s] > fit[r][best]) {
				best = s
			}
		}
		if best < 0 {
			o.left++
			continue
		}
		// About as good a fit in another block: no telling which it
		// supports. Later in the same block: the later sentence, whose
		// marker covers both.
		ambiguous := false
		for s := range sents {
			if s != best && sents[s].block != sents[best].block && clear(r, s) && fit[r][s] >= placementTieRatio*fit[r][best] {
				ambiguous = true
			}
		}
		if ambiguous {
			o.left++
			continue
		}
		for s := best + 1; s < len(sents) && sents[s].block == sents[best].block; s++ {
			if clear(r, s) && fit[r][s] >= placementTieRatio*fit[r][best] {
				best = s
			}
		}
		pos[r] = []int{best}
		o.placed++
		changed = true
	}

	// 2. Markers on a sentence another one fits clearly better.
	better := func(r, c int) int {
		best := -1
		for s := range sents {
			if s == c || !clear(r, s) || sents[s].section != sents[c].section || sents[s].frame != sents[c].frame {
				continue
			}
			ratio := placementRatio
			if sents[s].block != sents[c].block {
				ratio = placementCrossRatio
			}
			if fit[r][s] < ratio*fit[r][c] || fit[r][s]-fit[r][c] < placementMargin {
				continue
			}
			if best < 0 || fit[r][s] > fit[r][best] {
				best = s
			}
		}
		return best
	}
	// A sentence collects markers that belong elsewhere when two or more
	// of its quotes fit other sentences clearly better.
	collector := map[int]bool{}
	misfits := map[int]int{}
	for r := 0; r < nrefs; r++ {
		if !pinned[r] && len(pos[r]) == 1 && better(r, pos[r][0]) >= 0 {
			misfits[pos[r][0]]++
		}
	}
	for s, n := range misfits {
		if n >= 2 {
			collector[s] = true
		}
	}
	// mayStrip: moving r from c to b may leave c without a marker. A
	// sentence that collects others' markers or sums up may lose its
	// own; else only when b is not already vouched for by the marker (it
	// does not come right before c) and is uncited, or the quote does not
	// fit c at all.
	mayStrip := func(r, b, c int) bool {
		switch {
		case collector[c] || sents[c].summing:
			return true
		case inSpan(sents, pos, b, c):
			return false
		}
		return marked(b) == 0 || fit[r][c] < placementWeakFit
	}
	moved := make([]bool, nrefs)
	for iter := 0; iter <= nrefs; iter++ {
		bestR, bestTo, bestGain := -1, -1, 0.0
		for r := 0; r < nrefs; r++ {
			if pinned[r] || moved[r] || len(pos[r]) != 1 {
				continue
			}
			c := pos[r][0]
			b := better(r, c)
			if b < 0 {
				continue
			}
			if marked(c) == 1 && !mayStrip(r, b, c) {
				continue
			}
			if gain := fit[r][b] - fit[r][c]; bestR < 0 || gain > bestGain {
				bestR, bestTo, bestGain = r, b, gain
			}
		}
		if bestR < 0 {
			break
		}
		pos[bestR] = []int{bestTo}
		moved[bestR] = true
		o.moved++
		changed = true
	}

	// 3. An uncited claim after the last marker of its paragraph or list
	// item, which no marker vouches for: when the quote of the marker
	// before it clearly supports both, the marker goes on it too.
	for r := 0; r < nrefs; r++ {
		if pinned[r] || len(pos[r]) != 1 {
			continue
		}
		c := pos[r][0]
		if !clear(r, c) {
			continue
		}
		for s := c + 1; s < len(sents) && sents[s].block == sents[c].block; s++ {
			if marked(s) > 0 || laterMarked(sents, pos, s) {
				break
			}
			if sents[s].claim && clear(r, s) && fit[r][c] >= placementBothRatio*fit[r][s] &&
				fit[r][s] >= placementRatio*maxOtherFit(fit, pos, r, s) {
				pos[r] = append(pos[r], s)
				o.added++
				changed = true
				break
			}
		}
	}

	// What is left: references a better sentence was refused for, and
	// claims without a marker.
	for r := 0; r < nrefs; r++ {
		if !pinned[r] && len(pos[r]) == 1 && !moved[r] && better(r, pos[r][0]) >= 0 {
			o.left++
		}
	}
	for s := range sents {
		if !sents[s].claim || marked(s) > 0 {
			continue
		}
		o.unmarked++
		covered := false
		for t := s + 1; t < len(sents) && sents[t].block == sents[s].block; t++ {
			if marked(t) > 0 {
				covered = true
				break
			}
		}
		if !covered {
			o.uncovered++
		}
	}
	if !changed {
		return part.Markdown, o
	}

	// Rewrite the sentences whose markers changed.
	before := make([]map[int]bool, len(sents))
	after := make([]map[int]bool, len(sents))
	for s := range sents {
		before[s] = map[int]bool{}
		after[s] = map[int]bool{}
		for _, n := range citedIndices(lines[sents[s].line].segs[sents[s].seg].text, nrefs) {
			before[s][n] = true
		}
	}
	for r := range pos {
		for _, s := range pos[r] {
			after[s][r] = true
		}
	}
	for s := range sents {
		seg := &lines[sents[s].line].segs[sents[s].seg]
		drop := map[int]bool{}
		for n := range before[s] {
			if !after[s][n] {
				drop[n] = true
			}
		}
		var add []int
		for n := range after[s] {
			if !before[s][n] {
				add = append(add, n)
			}
		}
		sort.Ints(add)
		if len(drop) == 0 && len(add) == 0 {
			continue
		}
		text := stripCiteMarkers(seg.text, drop)
		if len(add) > 0 {
			text = addCiteMarkers(text, add)
		}
		seg.text = text
	}
	return renderAnswerLines(lines), o
}

// inSpan reports whether sentence b is vouched for already by the marker on
// sentence c: b comes before c in the same block with no marker between.
func inSpan(sents []placeSentence, pos [][]int, b, c int) bool {
	if b >= c || sents[b].block != sents[c].block {
		return false
	}
	for s := b; s < c; s++ {
		for r := range pos {
			for _, p := range pos[r] {
				if p == s {
					return false
				}
			}
		}
	}
	return true
}

// laterMarked reports whether a sentence after s in its block carries a
// marker.
func laterMarked(sents []placeSentence, pos [][]int, s int) bool {
	for r := range pos {
		for _, p := range pos[r] {
			if p > s && sents[p].block == sents[s].block {
				return true
			}
		}
	}
	return false
}

// maxOtherFit is the best fit to sentence s of another placed quote, or 0.
func maxOtherFit(fit [][]float64, pos [][]int, r, s int) float64 {
	best := 0.0
	for q := range pos {
		if q != r && len(pos[q]) > 0 && fit[q][s] > best {
			best = fit[q][s]
		}
	}
	return best
}

// placementSentences lists the part's prose sentences, and which references
// are pinned: marked where placement never touches (a table row, a fenced
// block, a heading, a display formula, a lead-in) or out of range.
func placementSentences(lines []answerLine, blocks []answerBlock, nrefs int, x *paperIndex) ([]placeSentence, []bool) {
	pinned := make([]bool, nrefs)
	blockOf := make([]int, len(lines))
	for i := range blockOf {
		blockOf[i] = -1
	}
	for bi, b := range blocks {
		for li := b.start; li < b.end; li++ {
			blockOf[li] = bi
		}
	}
	var sents []placeSentence
	inMath := false
	blockNames := map[int]map[int]bool{}
	for li, l := range lines {
		if l.fixed {
			if t := strings.TrimSpace(l.raw); strings.HasPrefix(t, "$$") && strings.Count(t, "$$") == 1 {
				inMath = !inMath
			}
			for _, n := range citedIndices(l.raw, nrefs) {
				pinned[n] = true
			}
			continue
		}
		bi := blockOf[li]
		for si, seg := range l.segs {
			if l.table || inMath || seg.leadIn || bi < 0 {
				for _, n := range citedIndices(seg.text, nrefs) {
					pinned[n] = true
				}
				continue
			}
			b := blocks[bi]
			s := placeSentence{line: li, seg: si, block: bi, section: b.section, frame: b.frame}
			s.terms = placementTerms(seg.text)
			plain := strings.TrimSpace(citeMarkerRe.ReplaceAllString(seg.text, ""))
			s.target = len(s.terms) >= 3 && strings.Count(plain, "$")%2 == 0 && !strings.HasSuffix(plain, "?")
			s.claim = s.target && len(s.terms) >= 4 && !strings.HasSuffix(plain, ":")
			s.summing = summingSentence(plain)
			if x != nil {
				s.papers = x.namedSet(seg.text)
				if _, ok := blockNames[bi]; !ok {
					// The block's subject: what its opening (lead-in
					// included) names.
					names := map[int]bool{}
					for k := 0; k < len(l.segs) && k <= si; k++ {
						for p := range x.namedSet(l.segs[k].text) {
							names[p] = true
						}
						if !l.segs[k].leadIn {
							break
						}
					}
					blockNames[bi] = names
				}
				if len(s.papers) == 0 {
					s.papers = blockNames[bi]
				}
			}
			sents = append(sents, s)
		}
	}
	return sents, pinned
}

// placementFits scores every quote against every sentence: the weight of
// the terms they share over the root of the sentence's weight, a term
// weighing more the fewer of the part's sentences carry it. A sentence that
// names the quote's paper gets a quarter more; one that names only other
// papers loses a third. shared[r][s] reports at least two shared terms, or
// one number or name.
func placementFits(sents []placeSentence, refTerms []map[string]float64, refs []AnswerReference, sources []Source, x *paperIndex) ([][]float64, [][]bool) {
	df := map[string]int{}
	for _, s := range sents {
		for t := range s.terms {
			df[t]++
		}
	}
	n := float64(len(sents))
	weight := func(t string, boost float64) float64 {
		d := df[t]
		if d == 0 {
			d = 1
		}
		return boost * math.Log(1+n/float64(d))
	}
	for i := range sents {
		m := 0.0
		for t, b := range sents[i].terms {
			m += weight(t, b)
		}
		sents[i].mass = math.Max(m, placementMassFloor)
	}
	fit := make([][]float64, len(refTerms))
	shared := make([][]bool, len(refTerms))
	for r, q := range refTerms {
		fit[r] = make([]float64, len(sents))
		shared[r] = make([]bool, len(sents))
		paper := -1
		if x != nil {
			paper = x.paperOf(sources, refs[r].SourceIndex)
		}
		for s := range sents {
			sum, count, strong := 0.0, 0, false
			for t, b := range sents[s].terms {
				if _, ok := q[t]; !ok {
					continue
				}
				sum += weight(t, b)
				count++
				if b > 1 {
					strong = true
				}
			}
			f := sum / math.Sqrt(sents[s].mass)
			if paper >= 0 && len(sents[s].papers) > 0 {
				if sents[s].papers[paper] {
					f *= 1.25
				} else {
					f *= 0.65
				}
			}
			fit[r][s] = f
			shared[r][s] = count >= 2 || (count == 1 && strong)
		}
	}
	return fit, shared
}

var (
	placementMathRe   = regexp.MustCompile(`\$[^$\n]+\$`)
	placementNumberRe = regexp.MustCompile(`\d+(?:[.,]\d+)?`)
)

// placementStopwords are common words that say nothing about which
// sentence a quote supports.
var placementStopwords = map[string]bool{
	"our": true, "use": true, "used": true, "uses": true, "using": true, "show": true, "shows": true,
	"shown": true, "between": true, "more": true, "most": true, "all": true, "any": true,
	"one": true, "two": true, "there": true, "here": true, "about": true, "over": true,
	"under": true, "after": true, "before": true, "while": true, "because": true,
	"however": true, "thus": true, "therefore": true, "what": true, "who": true, "how": true,
	"where": true, "whether": true, "been": true, "being": true, "does": true, "did": true,
	"them": true, "his": true, "her": true, "she": true, "him": true, "its": true, "itself": true,
	"themselves": true, "rather": true, "instead": true, "without": true, "within": true,
	"through": true, "across": true, "upon": true, "onto": true, "out": true, "even": true,
	"same": true, "own": true, "very": true, "much": true, "many": true, "several": true,
	"well": true, "just": true, "must": true, "should": true, "could": true, "might": true,
	"shall": true, "had": true, "having": true, "per": true, "etc": true, "al": true,
	"et": true, "who's": true, "you": true, "your": true, "we": true, "us": true,
	"report": true, "reports": true, "reported": true, "describe": true, "describes": true,
	"described": true, "state": true, "states": true, "note": true, "notes": true,
	"argue": true, "argues": true, "propose": true, "proposes": true, "present": true,
	"presents": true, "study": true, "studies": true, "results": true, "result": true,
	"retrieved": true, "passage": true, "cited": true, "section": true,
}

// placementTerms is a text's terms with their boost: stemmed content words
// (1, or 1.8 for an acronym or camel-case name) and numbers of two digits
// or more ("#45", 2.5; a year 1). Markers and inline formulas are left out.
func placementTerms(s string) map[string]float64 {
	s = citeMarkerRe.ReplaceAllString(s, " ")
	s = placementMathRe.ReplaceAllString(s, " ")
	out := map[string]float64{}
	add := func(t string, boost float64) {
		if b, ok := out[t]; !ok || boost > b {
			out[t] = boost
		}
	}
	for _, num := range placementNumberRe.FindAllString(s, -1) {
		num = strings.ReplaceAll(num, ",", ".")
		if len(num) < 2 {
			continue
		}
		boost := 2.5
		if len(num) == 4 && (strings.HasPrefix(num, "19") || strings.HasPrefix(num, "20")) {
			boost = 1
		}
		add("#"+num, boost)
	}
	for _, w := range wordRe.FindAllString(s, -1) {
		if isDigits(w) {
			continue
		}
		lw := strings.ToLower(w)
		if utf8.RuneCountInString(lw) < 3 || dedupeStopwords[lw] || placementStopwords[lw] {
			continue
		}
		boost := 1.0
		if distinctiveToken(w) {
			boost = 1.8
		}
		add(placementStem(lw), boost)
	}
	return out
}

func isDigits(s string) bool {
	for _, r := range s {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return s != ""
}

// placementStem folds a lower-case word's common English endings and cuts
// it to six letters, so "execution", "executes" and "executed" meet, as do
// "stepping" and "step".
func placementStem(w string) string {
	r := []rune(w)
	has := func(suf string) bool { return strings.HasSuffix(string(r), suf) }
	cut := func(n int) { r = r[:len(r)-n] }
	switch {
	case len(r) > 4 && has("ies"):
		cut(3)
		r = append(r, 'i')
	case len(r) > 4 && has("sses"):
		cut(2)
	case len(r) > 3 && has("s") && !has("ss") && !has("us") && !has("is"):
		cut(1)
	}
	switch {
	case len(r) > 5 && has("ing"):
		cut(3)
	case len(r) > 4 && has("ed"):
		cut(2)
	case len(r) > 5 && has("ly"):
		cut(2)
	}
	if n := len(r); n > 3 && r[n-1] == r[n-2] && !strings.ContainsRune("aeiouls", r[n-1]) {
		r = r[:n-1] // "stepp" → "step"
	}
	if n := len(r); n > 0 && r[n-1] == 'y' {
		r[n-1] = 'i'
	}
	if len(r) > 6 {
		r = r[:6]
	}
	return string(r)
}

var summingRe = regexp.MustCompile(`(?i)^(?:\*\*|__)?(?:overall|in short|in summary|in sum|to summari[sz]e|taken together|together|collectively|thus|therefore|hence|consequently|as a result|these|this|such|that|the findings|the results|the evidence|in (?:all|both|each) cases?|the (?:retrieved|cited|quoted) (?:passages?|descriptions?|texts?|sources?))\b`)

// summingSentence reports whether a sentence sums up or qualifies what came
// before it ("Taken together, …", "These checks …", "The findings are
// therefore …", "The retrieved passage does not …").
func summingSentence(s string) bool {
	if summingRe.MatchString(s) {
		return true
	}
	l := strings.ToLower(s)
	return strings.Contains(l, " therefore ") || strings.Contains(l, " overall ") || strings.Contains(l, "taken together")
}

// renumberByAppearance reorders a part's references to the order their
// markers first appear in its markdown, references without a marker last,
// and renumbers the markers to match.
func renumberByAppearance(part *AnswerPart) {
	n := len(part.References)
	indexMap := make([]int, n)
	for i := range indexMap {
		indexMap[i] = -1
	}
	order := make([]int, 0, n)
	for _, r := range citedIndices(part.Markdown, n) {
		if indexMap[r] < 0 {
			indexMap[r] = len(order)
			order = append(order, r)
		}
	}
	for r := 0; r < n; r++ {
		if indexMap[r] < 0 {
			indexMap[r] = len(order)
			order = append(order, r)
		}
	}
	same := true
	for i, r := range order {
		if i != r {
			same = false
		}
	}
	if same {
		return
	}
	refs := make([]AnswerReference, n)
	for i, r := range order {
		refs[i] = part.References[r]
	}
	part.Markdown = remapCiteMarkers(part.Markdown, indexMap)
	part.References = refs
}

// Repeated markers.
//
// After placement and the edits, a reference's marker often stands on two
// sentences in a row of one paragraph or list item ("A holds {cite:3}. B
// follows {cite:3}."), or twice in one sentence. dedupeMarkers, the last
// edit of the integrity pass, merges them:
//
//   - the same marker twice in a sentence: only its last is kept;
//   - the same marker on sentences of a block in a row (consecutive, or
//     with only unmarked sentences between them): it is kept on as few of
//     them as leave every one vouched for, and among those on the sentence
//     its quote fits best (placementFits). A sentence that loses it is
//     vouched for when it sums up or qualifies what came before ("These
//     checks …"), when it keeps another marker whose quote fits it about as
//     well (or the quote does not clearly fit it at all), or when the next
//     marker of its block is this one (a marker vouches for the uncited
//     sentences before it); the unmarked claims between them must stay
//     vouched for too. So when the best fit is the first sentence and the
//     second, a claim, has no marker of its own, the marker stays on the
//     second only, covering both.
//
// A reference keeps at least one marker, so none is removed, and markers in
// table rows, fenced blocks, headings, formulas and lead-ins are left as
// they are.

// maxDedupeRun bounds the sentences in a row whose subsets are tried.
const maxDedupeRun = 8

// dedupeMarkers returns answer with repeated markers merged and how many
// markers it removed (answer itself is never modified; it is returned as it
// is when nothing changes). x may be nil.
func dedupeMarkers(answer *CitedAnswer, sources []Source, x *paperIndex) (*CitedAnswer, int) {
	if answer == nil {
		return answer, 0
	}
	var out *CitedAnswer
	total := 0
	for pi, part := range answer.Parts {
		md, n := dedupePart(part, sources, x)
		if n == 0 {
			continue
		}
		total += n
		if out == nil {
			out = cloneAnswer(answer)
		}
		out.Parts[pi].Markdown = md
		renumberByAppearance(&out.Parts[pi])
	}
	if out == nil {
		return answer, 0
	}
	return out, total
}

// dedupePart merges one part's repeated markers.
func dedupePart(part AnswerPart, sources []Source, x *paperIndex) (string, int) {
	nrefs := len(part.References)
	if nrefs == 0 || !strings.Contains(part.Markdown, "{cite:") {
		return part.Markdown, 0
	}
	lines := splitAnswerLines(part.Markdown)
	blocks := layoutBlocks(lines)
	sents, _ := placementSentences(lines, blocks, nrefs, x)
	if len(sents) == 0 {
		return part.Markdown, 0
	}
	removed := 0
	seg := func(s int) *answerSeg { return &lines[sents[s].line].segs[sents[s].seg] }

	// 1. The same marker twice in a sentence.
	for s := range sents {
		text, n := dropRepeatedInSentence(seg(s).text, nrefs)
		if n > 0 {
			seg(s).text = text
			removed += n
		}
	}

	// 2. The same marker on sentences of a block in a row: with only
	// unmarked sentences between them.
	marks := make([]map[int]bool, len(sents))
	for s := range sents {
		marks[s] = map[int]bool{}
		for _, n := range citedIndices(seg(s).text, nrefs) {
			marks[s][n] = true
		}
	}
	refTerms := make([]map[string]float64, nrefs)
	for r, ref := range part.References {
		refTerms[r] = placementTerms(ref.Quote)
	}
	fit, shared := placementFits(sents, refTerms, part.References, sources, x)
	clear := func(r, s int) bool { return shared[r][s] && fit[r][s] >= placementClearFit }
	// covered: s, without a marker of its own, is vouched for by r as the
	// next marker of its block.
	covered := func(r, s int) bool {
		for t := s + 1; t < len(sents) && sents[t].block == sents[s].block; t++ {
			if len(marks[t]) > 0 {
				return marks[t][r]
			}
		}
		return false
	}
	// vouched: s, without r, is still vouched for: when it sums up or
	// qualifies what came before (as placement lets such a sentence lose
	// its marker); by another marker of its own whose quote fits it about
	// as well (any, when r's quote does not clearly fit it); or, with no
	// marker of its own, by r further on.
	vouched := func(r, s int) bool {
		if sents[s].summing {
			return true
		}
		others := false
		for q := range marks[s] {
			if q == r {
				continue
			}
			others = true
			if !clear(r, s) || fit[q][s] >= placementBothRatio*fit[r][s] {
				return true
			}
		}
		return !others && covered(r, s)
	}
	for r := 0; r < nrefs; r++ {
		for start := 0; start < len(sents); {
			if !marks[start][r] {
				start++
				continue
			}
			// The run: start and the sentences of its block carrying r
			// with only unmarked sentences between them.
			run := []int{start}
			next := start + 1
			for t := start + 1; t < len(sents) && sents[t].block == sents[start].block; t++ {
				if marks[t][r] {
					run = append(run, t)
					next = t + 1
					continue
				}
				if len(marks[t]) > 0 {
					break
				}
			}
			if len(run) < 2 || len(run) > maxDedupeRun {
				start = next
				continue
			}
			best := run[0]
			for _, s := range run {
				if fit[r][s] >= fit[r][best] {
					best = s
				}
			}
			// The claims between the run's sentences are vouched for by
			// r now, and must stay so.
			var between []int
			for t := run[0] + 1; t < run[len(run)-1]; t++ {
				if len(marks[t]) == 0 && sents[t].claim {
					between = append(between, t)
				}
			}
			// The smallest set of the run's sentences to keep r on that
			// leaves the others vouched for; among those, one with the
			// best fit, then the highest total fit.
			keep, keepScore := -1, [3]float64{}
			for mask := 1; mask < 1<<len(run); mask++ {
				for i, s := range run {
					if mask&(1<<i) != 0 {
						marks[s][r] = true
					} else {
						delete(marks[s], r)
					}
				}
				ok := true
				size, sum, hasBest := 0, 0.0, 0.0
				for i, s := range run {
					if mask&(1<<i) != 0 {
						size++
						sum += fit[r][s]
						if s == best {
							hasBest = 1
						}
					} else if !vouched(r, s) {
						ok = false
					}
				}
				for _, t := range between {
					if ok && !covered(r, t) {
						ok = false
					}
				}
				if !ok {
					continue
				}
				score := [3]float64{-float64(size), hasBest, sum}
				if keep < 0 || score[0] > keepScore[0] ||
					(score[0] == keepScore[0] && (score[1] > keepScore[1] || (score[1] == keepScore[1] && score[2] > keepScore[2]))) {
					keep, keepScore = mask, score
				}
			}
			if keep < 0 {
				keep = 1<<len(run) - 1
			}
			for i, s := range run {
				if keep&(1<<i) != 0 {
					marks[s][r] = true
					continue
				}
				delete(marks[s], r)
				seg(s).text = stripCiteMarkers(seg(s).text, map[int]bool{r: true})
				removed++
			}
			start = next
		}
	}
	if removed == 0 {
		return part.Markdown, 0
	}
	return renderAnswerLines(lines), removed
}

// dropRepeatedInSentence keeps only the last of a sentence's markers for
// each reference, and counts the markers it removed.
func dropRepeatedInSentence(s string, nrefs int) (string, int) {
	ms := citeWithSpaceRe.FindAllStringSubmatchIndex(s, -1)
	last := map[int]int{}
	for i, m := range ms {
		n, err := strconv.Atoi(s[m[4]:m[5]])
		if err == nil && n >= 0 && n < nrefs {
			last[n] = i
		}
	}
	if len(last) == len(ms) {
		return s, 0
	}
	var b strings.Builder
	prev, removed := 0, 0
	for i, m := range ms {
		n, err := strconv.Atoi(s[m[4]:m[5]])
		if err != nil || n < 0 || n >= nrefs || last[n] == i {
			continue
		}
		b.WriteString(s[prev:m[0]])
		if m[3] > m[2] && strings.HasPrefix(s[m[1]:], "{cite:") {
			b.WriteString(" ")
		}
		prev = m[1]
		removed++
	}
	b.WriteString(s[prev:])
	return b.String(), removed
}

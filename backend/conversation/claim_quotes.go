package conversation

import (
	"os"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.opentelemetry.io/otel/attribute"
	oteltrace "go.opentelemetry.io/otel/trace"
)

// Claim quotes: a quote of its own for each claim sentence, found in code.
//
// The model often cites a paragraph once, at its end: three claims, one
// marker, one quote, which states one of them. The support check judges a
// marker's quote against its sentence and the uncited sentences before it,
// so the other claims rest on a quote that does not state them, although
// the passages the paragraph cites often do, in a sentence the model did
// not quote.
//
// quoteClaims runs after placement and before the support check, so the
// check judges each sentence by a quote of its own. For each claim sentence
// with no marker of its own, in a paragraph or list item whose markers cite
// the sources S, it scores every sentence of S's passages against it, as
// placement scores quotes (placementFits: shared content words, numbers
// and names, weighted by how rare they are in the part). When one fits
// clearly (claimQuoteFit), shares enough of the claim's terms (names of
// papers and years left out, and not only acronyms), and fits better than
// every quote of its block (claimQuoteRatio times and placementMargin
// more), it becomes a new reference, the passage's words exactly, with a
// marker on the sentence. A passage of the context outside S may give the
// quote only at a higher bar (claimQuoteOtherFit, more of the claim's
// terms, and claimQuoteCrossRatio over S's best), and only when it is of a
// paper the sentence or its block names.
//
// It never edits the prose, never removes a reference or marker, and leaves
// table rows, fenced blocks, headings, display formulas, lead-ins,
// questions and sentences summing up alone. A candidate is a sentence of
// the passage's own text (the neighbouring chunks the prompt showed are not
// at hand in the final pass), of six words to longQuoteRunes, verified as
// the model's quotes are (QuoteFoundIn); bibliography passages give none.
// A sentence naming papers takes no quote from another paper's passage. At
// most maxClaimQuotes are added per answer, the best fits first.

// claimQuotesEnabled reads CLAIM_QUOTES: "off" adds no quotes.
func claimQuotesEnabled() bool {
	return !strings.EqualFold(strings.TrimSpace(os.Getenv("CLAIM_QUOTES")), "off")
}

const (
	// claimQuoteFit: the fit (placementFits) a passage sentence needs on
	// a claim to be quoted for it; claimQuoteOtherFit for a passage the
	// block does not cite.
	claimQuoteFit      = 1.3
	claimQuoteOtherFit = 1.8
	// The terms a claim and its quote share: claimQuoteMinShared or more,
	// claimQuoteMinCover of the claim's; or one fewer and
	// claimQuoteShortCover of them, for a short claim. Names alone do not
	// make a match: claimQuoteMinPlain of them are words or numbers.
	claimQuoteMinShared  = 4
	claimQuoteMinCover   = 0.3
	claimQuoteShortCover = 0.6
	claimQuoteMinPlain   = 2
	claimQuoteOtherCover = 0.5
	// claimQuoteRatio: the quote fits the claim at least this many times
	// better than the best quote of its block (and placementMargin more).
	claimQuoteRatio = 1.5
	// claimQuoteCrossRatio: a passage the block does not cite must fit this
	// many times better than the best sentence of those it cites.
	claimQuoteCrossRatio = 1.5
	// maxClaimQuotes caps the quotes added per answer.
	maxClaimQuotes = 12
	// minQuoteWords: a candidate quote has at least this many words.
	minQuoteWords = 6
)

// claimQuoteOutcome counts what quoteClaims did, for the integrity span.
type claimQuoteOutcome struct {
	// candidates: claim sentences without a marker in a cited block;
	// quoted: those given a quote (other: from a passage the block does not
	// cite; reused: an existing reference's quote); rejected: those for
	// which no passage sentence fit clearly; capped: fits left out over
	// maxClaimQuotes.
	candidates, quoted, other, reused, rejected, capped int
}

func setClaimQuoteAttrs(span oteltrace.Span, o claimQuoteOutcome) {
	span.SetAttributes(
		attribute.Int("rag.placement.quoted", o.quoted),
		attribute.Int("rag.placement.quote_candidates", o.candidates),
		attribute.Int("rag.placement.quote_rejected", o.rejected),
		attribute.Int("rag.placement.quoted_other", o.other),
		attribute.Int("rag.placement.quoted_reused", o.reused),
		attribute.Int("rag.placement.quote_capped", o.capped),
	)
}

// passageSentence is a candidate quote: a sentence of a source's text.
type passageSentence struct {
	source int // 1-based, as AnswerReference.SourceIndex
	text   string
	terms  map[string]float64
}

// claimQuote is a quote found for one sentence of a part.
type claimQuote struct {
	part, sent int
	cand       passageSentence
	fit        float64
	other      bool
}

// quoteClaims returns answer with quotes added for its claim sentences
// (answer itself is never modified; it is returned as it is when none is
// added). x may be nil: no quote then comes from a passage the block does
// not cite.
func quoteClaims(answer *CitedAnswer, sources []Source, x *paperIndex) (*CitedAnswer, claimQuoteOutcome) {
	var o claimQuoteOutcome
	if answer == nil || len(sources) == 0 {
		return answer, o
	}
	passages := make([][]passageSentence, len(sources))
	split := func(i int) []passageSentence {
		if passages[i] == nil {
			passages[i] = passageSentences(sources[i], i+1)
		}
		return passages[i]
	}
	type partWork struct {
		lines []answerLine
		sents []placeSentence
	}
	work := make([]partWork, len(answer.Parts))
	var found []claimQuote
	for pi, part := range answer.Parts {
		lines, sents, qs, n, rejected := partClaimQuotes(pi, part, sources, x, split)
		work[pi] = partWork{lines, sents}
		o.candidates += n
		o.rejected += rejected
		found = append(found, qs...)
	}
	if len(found) == 0 {
		return answer, o
	}
	sort.SliceStable(found, func(a, b int) bool { return found[a].fit > found[b].fit })
	if len(found) > maxClaimQuotes {
		o.capped = len(found) - maxClaimQuotes
		found = found[:maxClaimQuotes]
	}
	out := cloneAnswer(answer)
	byPart := map[int][]claimQuote{}
	for _, q := range found {
		byPart[q.part] = append(byPart[q.part], q)
	}
	for pi, qs := range byPart {
		part := &out.Parts[pi]
		w := work[pi]
		for _, q := range qs {
			ref := -1
			for r, existing := range part.References {
				if sameQuote(existing, q.cand) {
					ref = r
					break
				}
			}
			if ref < 0 {
				part.References = append(part.References, AnswerReference{
					SourceIndex: q.cand.source,
					Quote:       q.cand.text,
					Page:        quotePage(q.cand.text, sources[q.cand.source-1], nil),
				})
				ref = len(part.References) - 1
			} else {
				o.reused++
			}
			seg := &w.lines[w.sents[q.sent].line].segs[w.sents[q.sent].seg]
			seg.text = addCiteMarkers(seg.text, []int{ref})
			o.quoted++
			if q.other {
				o.other++
			}
		}
		part.Markdown = renderAnswerLines(w.lines)
		renumberByAppearance(part)
	}
	return out, o
}

// sameQuote reports whether a reference already quotes a candidate: the
// same source, and one quote holding the other.
func sameQuote(ref AnswerReference, c passageSentence) bool {
	if ref.SourceIndex != c.source {
		return false
	}
	a, b := foldForMatch(ref.Quote), foldForMatch(c.text)
	return a != "" && b != "" && (strings.Contains(a, b) || strings.Contains(b, a))
}

// partClaimQuotes finds the quotes for one part's claim sentences. It
// returns the part's lines and sentences (for applying them), the quotes,
// and how many sentences it looked for one for and found none.
func partClaimQuotes(pi int, part AnswerPart, sources []Source, x *paperIndex, split func(int) []passageSentence) ([]answerLine, []placeSentence, []claimQuote, int, int) {
	nrefs := len(part.References)
	if nrefs == 0 || strings.TrimSpace(part.Markdown) == "" {
		return nil, nil, nil, 0, 0
	}
	lines := splitAnswerLines(part.Markdown)
	blocks := layoutBlocks(lines)
	sents, _ := placementSentences(lines, blocks, nrefs, x)
	if len(sents) == 0 {
		return nil, nil, nil, 0, 0
	}
	text := func(s int) string { return lines[sents[s].line].segs[sents[s].seg].text }
	marks := make([][]int, len(sents))
	blockRefs := map[int][]int{}
	for s := range sents {
		marks[s] = uniqueInts(citedIndices(text(s), nrefs))
		blockRefs[sents[s].block] = append(blockRefs[sents[s].block], marks[s]...)
	}
	// The sentences to find a quote for, and the sources their blocks cite.
	type want struct {
		sent    int
		cited   map[int]bool // 0-based source indices
		blockRs []int
	}
	var wants []want
	for s := range sents {
		if !sents[s].claim || sents[s].summing || len(marks[s]) > 0 {
			continue
		}
		rs := uniqueInts(blockRefs[sents[s].block])
		cited := map[int]bool{}
		for _, r := range rs {
			if i := part.References[r].SourceIndex - 1; i >= 0 && i < len(sources) {
				cited[i] = true
			}
		}
		if len(cited) == 0 {
			continue
		}
		wants = append(wants, want{s, cited, rs})
	}
	if len(wants) == 0 {
		return lines, sents, nil, 0, 0
	}
	// Every candidate: the cited sources' sentences, and, with a paper
	// index, those of the other sources.
	var cands []passageSentence
	isCited := map[int]bool{}
	for _, w := range wants {
		for i := range w.cited {
			isCited[i] = true
		}
	}
	for i := range sources {
		if !isCited[i] && x == nil {
			continue
		}
		cands = append(cands, split(i)...)
	}
	if len(cands) == 0 {
		return lines, sents, nil, len(wants), len(wants)
	}
	// One fit table for the part's quotes and the candidates together.
	refs := make([]AnswerReference, 0, nrefs+len(cands))
	terms := make([]map[string]float64, 0, nrefs+len(cands))
	for _, r := range part.References {
		refs = append(refs, r)
		terms = append(terms, placementTerms(r.Quote))
	}
	for _, c := range cands {
		refs = append(refs, AnswerReference{SourceIndex: c.source})
		terms = append(terms, c.terms)
	}
	fit, _ := placementFits(sents, terms, refs, sources, x)
	// enough: the quote shares enough of the claim's terms (see
	// claimQuoteMinShared); from a passage the block does not cite, also
	// claimQuoteOtherCover of them.
	enough := func(q, claim map[string]float64, other bool) bool {
		if len(claim) == 0 {
			return false
		}
		shared, plain := 0, 0
		for t, b := range claim {
			if _, ok := q[t]; ok {
				shared++
				if b <= 1 || strings.HasPrefix(t, "#") {
					plain++
				}
			}
		}
		cover := float64(shared) / float64(len(claim))
		if other && (shared < claimQuoteMinShared || cover < claimQuoteOtherCover) {
			return false
		}
		return plain >= claimQuoteMinPlain &&
			(shared >= claimQuoteMinShared && cover >= claimQuoteMinCover ||
				shared >= claimQuoteMinShared-1 && cover >= claimQuoteShortCover)
	}
	var out []claimQuote
	rejected := 0
	for _, w := range wants {
		s := w.sent
		existing := 0.0
		for _, r := range w.blockRs {
			if fit[r][s] > existing {
				existing = fit[r][s]
			}
		}
		own := map[int]bool{}
		if x != nil {
			own = x.namedSet(text(s))
		}
		claim := claimTerms(text(s), own, x)
		bestIn, bestOut := -1, -1
		for ci, c := range cands {
			f := fit[nrefs+ci][s]
			i := c.source - 1
			if f < claimQuoteFit || !enough(c.terms, claim, !w.cited[i]) {
				continue
			}
			paper := x.paperOf(sources, c.source)
			if len(own) > 0 && (paper < 0 || !own[paper]) {
				continue // the sentence names other papers
			}
			if w.cited[i] {
				if bestIn < 0 || f > fit[nrefs+bestIn][s] {
					bestIn = ci
				}
				continue
			}
			if paper < 0 || !sents[s].papers[paper] {
				continue // a paper the sentence and its block do not name
			}
			if bestOut < 0 || f > fit[nrefs+bestOut][s] {
				bestOut = ci
			}
		}
		pick, other := bestIn, false
		inFit := 0.0
		if bestIn >= 0 {
			inFit = fit[nrefs+bestIn][s]
		}
		if bestOut >= 0 {
			f := fit[nrefs+bestOut][s]
			if f >= claimQuoteOtherFit && f >= claimQuoteCrossRatio*inFit && f-inFit >= placementMargin {
				pick, other = bestOut, true
			}
		}
		if pick < 0 {
			rejected++
			continue
		}
		f := fit[nrefs+pick][s]
		if f < claimQuoteRatio*existing || f-existing < placementMargin {
			rejected++
			continue
		}
		out = append(out, claimQuote{part: pi, sent: s, cand: cands[pick], fit: f, other: other})
	}
	return lines, sents, out, len(wants), rejected
}

// claimTerms are the terms of a claim that a quote must share: the
// sentence's, without the names of the papers it names (with their authors
// and years), which say whom the claim is about, not what it says, and
// without years.
func claimTerms(s string, named map[int]bool, x *paperIndex) map[string]float64 {
	if x != nil && len(named) > 0 {
		b := []byte(s)
		for p := range named {
			for _, m := range x.mentionSpans(s, p) {
				for i := m.start; i < m.end; i++ {
					b[i] = ' '
				}
			}
		}
		s = string(b)
	}
	terms := placementTerms(s)
	for t, boost := range terms {
		if strings.HasPrefix(t, "#") && boost <= 1 {
			delete(terms, t)
		}
	}
	return terms
}

// passageSentences cuts a source's own text into candidate quotes: its
// sentences, whitespace collapsed, of minQuoteWords words to
// longQuoteRunes, each verified against the text as a model's quote is.
// A bibliography passage gives none.
func passageSentences(s Source, sourceIndex int) []passageSentence {
	if s.Role == roleReferences || strings.TrimSpace(s.Text) == "" {
		return []passageSentence{}
	}
	text := s.Text
	if s.Figure != nil {
		text = s.Figure.Caption // a table's cells are no sentences
	}
	flat := strings.Join(strings.Fields(text), " ")
	out := []passageSentence{}
	seen := map[string]bool{}
	for _, seg := range splitSentences(flat) {
		t := strings.TrimSpace(seg.text)
		if t == "" || seen[t] || utf8.RuneCountInString(t) > longQuoteRunes || len(strings.Fields(t)) < minQuoteWords {
			continue
		}
		if r, _ := utf8.DecodeRuneInString(t); !unicode.IsUpper(r) && !unicode.IsDigit(r) {
			continue // a fragment cut off mid-sentence
		}
		if !QuoteFoundIn(t, s.Text) {
			continue
		}
		seen[t] = true
		out = append(out, passageSentence{source: sourceIndex, text: t, terms: placementTerms(t)})
	}
	return out
}

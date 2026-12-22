package conversation

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

// No silent loss of a paper.
//
// A list or table answer presents papers as items. When the support or
// provenance check would remove a claim that is the last mention of a paper
// the answer presents that way (its list item, its table row, the passage
// under a lead-in naming it, or a sentence naming it), the paper would leave
// the answer on the first pass's word alone. So such a removal is not
// planned. Re-credits and corrections come first as for any claim
// (planEdits); what would have been a removal becomes, in this order:
//
//   - corrected: the first pass's own weaker sentence (it is told which
//     claims are a paper's only mention), when it passes the correction
//     rules with what keeping needs (correctedKeep);
//   - reported: when the claim's support is another paper's text about it,
//     that paper's account, citing the same quote: "According to B, “…”"
//     with a short clause of the quote that names A, or, for a
//     bibliography entry, "Only listed in the references of B (“venue”)";
//   - hedged: when the support is the paper's own text, the quote itself,
//     as what the paper states;
//   - filled: a table row keeps its place with its cited cells filled in
//     (fillTableCells), contradicted rows included;
//   - as written: when no such form can be built.
//
// A kept sentence stays in its item's form: the item's lead-in, or the bold
// title it opens with (itemLabel), stays in front, and the paper kept is
// the one the item is about (keepCandidates), not a paper whose text is
// quoted about it. Quotes are whole sentences or clauses, short
// (keepQuote). A kept sentence, re-credit or correction that leaves a
// paper's only mention with nothing but bibliographic facts, when the
// claim was unsupported, says that nothing shows more (bibliographyCaveat).
//
// Every such claim goes to the second judge, first. Only a judge that says
// the paper does not belong in the answer ("remove") removes it; a judge
// that rejects the weaker form keeps the claim as written; a judge that
// times out, fails or is not reached, or is switched off
// (ATTRIBUTION_SECOND_JUDGE=off, or ATTRIBUTION_CHECK=off, when no judge is
// called at all), leaves the weaker form. In a reformat follow-up a table row about a paper
// is never removed: the reader asked for the same answer in another shape.

// Forms a last mention is kept in (rag.attribution.kept_<form>).
const (
	keepReported  = "reported"
	keepHedged    = "hedged"
	keepFilled    = "filled"
	keepAsWritten = "as_written"
)

// lastMentionKeep is how a claim that is the last mention of a paper is
// kept, and what the second judge said of removing it.
type lastMentionKeep struct {
	paper int
	form  string
	// neverRemove marks a table row of a reformat follow-up.
	neverRemove bool
	// removeConfirmed is set when the second judge confirmed the removal.
	removeConfirmed bool
}

// reformatFollowUp reports whether the request is a reformat follow-up (the
// query planner's reading, kept in the request's stats).
func reformatFollowUp(ctx context.Context) bool {
	s := statsFrom(ctx)
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.FollowUp == string(followUpReformat)
}

// claimPapers are the papers claim c mentions: those its text names,
// those it is about (its subject, inherited from a lead-in or an earlier
// sentence when its text names none) and those its lead-in names, which
// goes with the claim when it is the last one under it. Without
// provenance the subject is not set, and the lead-in stands in for it.
func claimPapers(c attributionClaim, leadIn string, x *paperIndex) map[int]bool {
	out := map[int]bool{}
	if x == nil {
		return out
	}
	own, subject := c.own, c.subject
	if own == nil && subject == nil {
		own = x.namedSet(c.text)
	}
	for p := range x.namedSet(leadIn) {
		out[p] = true
	}
	for p := range own {
		out[p] = true
	}
	for p := range subject {
		out[p] = true
	}
	return out
}

// presentsAsItem reports whether claim c presents paper p as an item of the
// answer: it is a list item or table row, its lead-in names p, or its own
// text does.
func presentsAsItem(c attributionClaim, b answerBlock, leadIn string, p int, x *paperIndex) bool {
	if b.table || b.bullet {
		return true
	}
	if x.namedSet(leadIn)[p] {
		return true
	}
	if c.own != nil {
		return c.own[p]
	}
	return x.namedSet(c.text)[p]
}

// mentionedOutsideClaims lists the papers named by cited sentences that no
// claim covers (past the check's input bounds): those stay as they are.
func mentionedOutsideClaims(work *CitedAnswer, lines [][]answerLine, claims []attributionClaim, x *paperIndex) map[int]bool {
	inClaim := map[[3]int]bool{}
	for _, c := range claims {
		for _, q := range c.span {
			inClaim[[3]int{c.part, q.line, q.seg}] = true
		}
	}
	out := map[int]bool{}
	for pi, pl := range lines {
		refCount := len(work.Parts[pi].References)
		for li, l := range pl {
			for si, s := range l.segs {
				if s.drop || inClaim[[3]int{pi, li, si}] || len(citedIndices(s.text, refCount)) == 0 {
					continue
				}
				for p := range x.namedSet(s.text) {
					out[p] = true
				}
			}
		}
	}
	return out
}

// markOnlyMentions tells the first pass which claims are the answer's only
// mention of a paper it presents as an item ("only_mention"), so it writes
// what their evidence does support rather than nothing.
func markOnlyMentions(work *CitedAnswer, lines [][]answerLine, blocks [][]answerBlock, claims []attributionClaim, inputs []claimInput, x *paperIndex) {
	if x == nil {
		return
	}
	count := map[int]int{}
	papers := make([]map[int]bool, len(claims))
	for i, c := range claims {
		papers[i] = claimPapers(c, inputs[i].LeadIn, x)
		for p := range papers[i] {
			count[p]++
		}
	}
	outside := mentionedOutsideClaims(work, lines, claims, x)
	for i, c := range claims {
		for _, p := range sortedKeys(papers[i]) {
			if count[p] == 1 && !outside[p] && presentsAsItem(c, blocks[c.part][c.block], inputs[i].LeadIn, p, x) {
				inputs[i].OnlyMention = paperID(p)
				break
			}
		}
	}
}

func sortedKeys(m map[int]bool) []int {
	out := make([]int, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Ints(out)
	return out
}

// guardLastMentions replaces every planned removal (but the relevance
// check's) that would take the last mention of a paper presented as an
// item with a keep edit (see the comment at the top of this file), and,
// in a reformat follow-up, every planned removal of a table row about a
// paper. Claims are taken in order, so of several removals of one paper's
// mentions only the first is kept. A paper's only mention that a re-credit
// or correction leaves with nothing but bibliographic facts, when the
// claim was unsupported, says that nothing shows more (bibliographyCaveat).
func guardLastMentions(work *CitedAnswer, lines [][]answerLine, blocks [][]answerBlock, claims []attributionClaim, inputs []claimInput, verdicts []claimVerdict, plans []plannedEdit, x *paperIndex, sources []Source, reformat bool) {
	if x == nil {
		return
	}
	papers := make([]map[int]bool, len(claims))
	alive := mentionedOutsideClaims(work, lines, claims, x)
	for i, c := range claims {
		papers[i] = claimPapers(c, inputs[i].LeadIn, x)
		if plans[i].kind != editRemove {
			for p := range papers[i] {
				alive[p] = true
			}
		}
	}
	for i, c := range claims {
		p := &plans[i]
		if p.kind != editRemove || len(papers[i]) == 0 {
			if inputs[i].OnlyMention != "" {
				caveatBibliographyOnly(p, c, verdicts[i], x, sources)
			}
			continue
		}
		b := blocks[c.part][c.block]
		label := itemLabel(lines[c.part], b, c)
		framing := inputs[i].LeadIn + " " + label
		target := -1
		for _, q := range keepCandidates(c, framing, papers[i], x) {
			if !alive[q] && presentsAsItem(c, b, inputs[i].LeadIn, q, x) {
				target = q
				break
			}
		}
		reformatRow := reformat && c.table
		if target < 0 && !reformatRow {
			continue
		}
		if p.issue == issueOffTopic && !reformatRow {
			// The relevance check removes papers on purpose, and only once
			// the second judge confirms it.
			continue
		}
		if target < 0 {
			target = sortedKeys(papers[i])[0]
		}
		dead := map[int]bool{}
		for q := range papers[i] {
			if !alive[q] {
				dead[q] = true
			}
			alive[q] = true
		}
		keep := &lastMentionKeep{paper: target, neverRemove: reformatRow}
		p.keep = keep
		switch {
		case p.issue == issueOffTopic:
			// A reformat's row the relevance check would drop stays as it is.
			keep.form = keepAsWritten
		case c.table && fillable(c, lines[c.part]):
			keep.form = keepFilled
			p.kind = editFill
		case c.table:
			keep.form = keepAsWritten
		default:
			k := keepContext{c: c, leadIn: inputs[i].LeadIn, label: label, target: target, dead: dead, verdict: verdicts[i], part: work.Parts[c.part], x: x, sources: sources}
			text, form := k.sentence()
			keep.form = form
			if form != keepAsWritten {
				p.kind, p.text = editRewrite, text
			}
		}
		if keep.form == keepAsWritten {
			p.kind = editKeep
		}
	}
}

// keepCandidates orders the papers a claim mentions as candidates for the
// paper it keeps: those its lead-in or item label names first (the item
// is about them), then those none of its quotes come from (a paper whose
// text is quoted about another is the source, not the item), then the
// rest.
func keepCandidates(c attributionClaim, framing string, papers map[int]bool, x *paperIndex) []int {
	named := x.namedSet(framing)
	var first, second, rest []int
	for _, q := range sortedKeys(papers) {
		switch {
		case named[q]:
			first = append(first, q)
		case !c.quoted[q]:
			second = append(second, q)
		default:
			rest = append(rest, q)
		}
	}
	return append(append(first, second...), rest...)
}

// keepContext is what a kept sentence is built from.
type keepContext struct {
	c      attributionClaim
	leadIn string
	// label is the bold title the claim's item opens with when the answer
	// lines it up as the claim's own first words (no lead-in of its own).
	label   string
	target  int
	dead    map[int]bool
	verdict claimVerdict
	part    AnswerPart
	x       *paperIndex
	sources []Source
}

// labelled reports whether the item's lead-in or label names the target,
// so the kept sentence need not.
func (k keepContext) labelled() bool {
	return k.x.namedSet(k.leadIn)[k.target] || k.x.namedSet(k.label)[k.target]
}

// name is how a kept sentence names paper p: as the claim, its lead-in or
// the answer calls it, else by its short name or title.
func (k keepContext) name(p int) string {
	for _, text := range []string{k.c.text, k.leadIn, k.part.Markdown} {
		if n := k.x.displayName(text, p); n != "" {
			if strings.HasSuffix(n, " et al") {
				n += "."
			}
			return n
		}
	}
	return displayName(k.x, p)
}

// sentence is the kept sentence for the last mention of k.target and its
// form: the first pass's correction when it passes the correction rules
// held to what keeping needs (correctedKeep), else a sentence built from
// the cited quote (keepSentence). It returns keepAsWritten when neither
// can be had.
func (k keepContext) sentence() (string, string) {
	if text, ok := k.correctedKeep(); ok {
		return k.finish(text), keepCorrected
	}
	return k.keepSentence()
}

// correctedKeep takes the first pass's correction of the claim, which it
// was asked to write as the weakest true sentence for a paper's only
// mention, when it passes constrainCorrection with what keeping needs:
// it names every paper the claim was the last mention of (the item's
// label and lead-in count) and may drop the papers the answer mentions
// elsewhere; it may name the quoted papers, as the attributed form does;
// and it passes the provenance rule.
func (k keepContext) correctedKeep() (string, bool) {
	corrected := strings.TrimSpace(k.verdict.corrected)
	if corrected == "" || k.c.table {
		return "", false
	}
	framed := k.x.namedSet(k.leadIn + " " + k.label)
	held := k.c
	held.own = map[int]bool{}
	for p := range k.dead {
		if !framed[p] {
			held.own[p] = true
		}
	}
	held.subject = map[int]bool{}
	for _, set := range []map[int]bool{k.c.own, k.c.subject, framed} {
		for p := range set {
			held.subject[p] = true
		}
	}
	text, reason := constrainCorrection(corrected, held, len(k.part.References), k.x, k.part.References, k.sources, true, true)
	return text, reason == ""
}

// Forms a last mention is kept in, besides those above: the first pass's
// own weaker sentence (rag.attribution.kept_corrected).
const keepCorrected = "corrected"

// keepSentence builds the weaker form a last mention of paper target is
// kept in from the claim's quotes: hedged when one is target's own text
// ("Alder states: “…”"), reported when it is another paper's text about
// it ("According to Birch, “…”") or its bibliography ("Only listed in the
// references of Birch …"). It returns keepAsWritten when none can be
// built: no quote names target, or the sentence would fail the provenance
// rule.
func (k keepContext) keepSentence() (string, string) {
	c, x, sources, refs, target := k.c, k.x, k.sources, k.part.References, k.target
	own, other := -1, -1
	for _, n := range c.cites {
		if n < 0 || n >= len(refs) {
			continue
		}
		switch p := x.paperOf(sources, refs[n].SourceIndex); {
		case p == target && own < 0:
			if role := sources[refs[n].SourceIndex-1].Role; role != roleReferences && role != roleRelatedWork && role != roleFrontMatter {
				own = n
			}
		case p >= 0 && p != target && other < 0:
			other = n
		}
	}
	labelled := k.labelled()
	if own >= 0 {
		q := keepQuote(refs[own].Quote, nil, x)
		if q == "" {
			return "", keepAsWritten
		}
		text := fmt.Sprintf("The paper states: “%s” {cite:%d}.", q, own)
		if !labelled {
			name := k.name(target)
			text = fmt.Sprintf("%s %s: “%s” {cite:%d}.", name, agree(name, "states", "state"), q, own)
		}
		return k.finish(text), keepHedged
	}
	if other < 0 {
		return "", keepAsWritten
	}
	ref := refs[other]
	by := x.paperOf(sources, ref.SourceIndex)
	byName := k.name(by)
	var text string
	bibliography := sources[ref.SourceIndex-1].Role == roleReferences
	if bibliography {
		if !x.namedSet(ref.Quote)[target] {
			return "", keepAsWritten
		}
		entry := ""
		if q := bibliographyQuote(ref.Quote, target, x, labelled); q != "" {
			entry = fmt.Sprintf(" (“%s”)", q)
		}
		if labelled {
			text = fmt.Sprintf("Only listed in the references of %s%s {cite:%d}.", byName, entry, other)
		} else {
			name := k.name(target)
			text = fmt.Sprintf("%s %s only listed in the references of %s%s {cite:%d}.", name, agree(name, "is", "are"), byName, entry, other)
		}
	} else {
		q := keepQuote(ref.Quote, &target, x)
		if q == "" {
			return "", keepAsWritten
		}
		text = fmt.Sprintf("According to %s, “%s” {cite:%d}.", byName, q, other)
	}
	// The sentence, with the item's label, must name both papers as the
	// index knows them and pass the provenance rule it exists to satisfy.
	full := strings.TrimSpace(k.label + " " + text)
	named := x.namedSet(full)
	if !named[target] && !x.namedSet(k.leadIn)[target] || !named[by] {
		return "", keepAsWritten
	}
	roles := rolesOf([]AnswerReference{ref}, sources)
	if issue, _ := provenanceIssue(x, full, map[int]bool{target: true}, map[int]bool{by: true}, roles); issue != "" {
		return "", keepAsWritten
	}
	return k.finish(text), keepReported
}

// finish puts the item's label back in front of a kept sentence and, when
// the sentence states nothing but bibliographic facts and the claim was
// unsupported, adds that nothing shows more of the paper.
func (k keepContext) finish(text string) string {
	if unsupportedVerdict(k.verdict) && isBibliographicClaim(k.x, text) {
		text = addCaveat(text, k.bibliographyCaveat())
	}
	return withItemLabel(k.label, text, k.x)
}

// bibliographyCaveat is what a kept sentence resting on another paper's
// bibliography adds when the claim was unsupported: that the library gave
// nothing of the paper's own, or that the entry shows nothing of what it
// does.
func (k keepContext) bibliographyCaveat() string {
	for _, s := range k.sources {
		if p, ok := k.x.byDoc[s.DocID]; ok && p == k.target && s.Role != roleReferences && s.Role != roleRelatedWork && s.Role != roleFrontMatter {
			return "the cited entry says nothing about what it does"
		}
	}
	return "the library returned no passage from the paper itself"
}

// caveatBibliographyOnly adds the bibliography caveat to the re-credit or
// correction of a paper's only mention that leaves it with nothing but
// bibliographic facts ("Birch lists Alder in its references"), when the
// claim was unsupported.
func caveatBibliographyOnly(p *plannedEdit, c attributionClaim, v claimVerdict, x *paperIndex, sources []Source) {
	if !unsupportedVerdict(v) || c.table || p.text == "" || (p.kind != editRecredit && p.kind != editRewrite) {
		return
	}
	if !isBibliographicClaim(x, p.text) {
		return
	}
	target := -1
	for _, q := range sortedKeys(c.own) {
		if !c.quoted[q] {
			target = q
			break
		}
	}
	if target < 0 {
		return
	}
	k := keepContext{c: c, target: target, x: x, sources: sources}
	p.text = addCaveat(p.text, k.bibliographyCaveat())
}

func unsupportedVerdict(v claimVerdict) bool {
	return v.verdict == verdictUnsupported || v.verdict == verdictContradicted
}

// addCaveat joins caveat to the end of sentence text with a semicolon,
// before its citation markers.
func addCaveat(text, caveat string) string {
	cites := uniqueInts(citedIndices(text, 1<<30))
	s := strings.Join(strings.Fields(citeMarkerRe.ReplaceAllString(text, " ")), " ")
	s = strings.TrimRight(s, " .;,")
	if s == "" || strings.Contains(s, caveat) {
		return text
	}
	return addCiteMarkers(s+"; "+caveat+".", cites)
}

// agree picks the verb form for a paper named as name: plural after
// "Lovelace et al." or "Lovelace and Hopper", singular otherwise.
func agree(name, singular, plural string) string {
	if pluralNameRe.MatchString(name) {
		return plural
	}
	return singular
}

var pluralNameRe = regexp.MustCompile(`(?i)\bet al\b|^\p{Lu}[\p{L}'’-]+ (and|&) \p{Lu}[\p{L}'’-]+(\s*\(\d{4}[a-z]?\))?$`)

// displayName is how a kept sentence names paper p when the answer does
// not: the short name before its title's colon when there is one, else
// its title.
func displayName(x *paperIndex, p int) string {
	title := strings.TrimSpace(x.papers[p].title)
	for _, sep := range []string{":", " — ", " – "} {
		if i := strings.Index(title, sep); i > 0 {
			prefix := strings.TrimSpace(title[:i])
			if n := len(strings.Fields(prefix)); n >= 1 && n <= 3 && utf8.RuneCountInString(prefix) <= 30 && x.namedSet(prefix)[p] {
				return prefix
			}
			break
		}
	}
	return title
}

// itemLabel is the bold title a claim's item opens with when the answer
// writes it as the claim's own first words rather than as a lead-in
// ("**Lovelace et al. (2023), “Alder: Fast Commits.”** It …", "**Alder**
// commits …"): it is kept when the claim is rewritten, so the item still
// opens with its paper as the answer's other items do. "" when the claim
// does not open its block or its block is a table.
func itemLabel(pl []answerLine, b answerBlock, c attributionClaim) string {
	if b.table || len(c.span) == 0 {
		return ""
	}
	segs := blockSegs(pl, b)
	if len(segs) == 0 || segs[0] != c.span[0] {
		return ""
	}
	return boldOpening(segText(pl, c.span[0]))
}

// boldOpening is the bold run s opens with ("**…**"), or "" when it opens
// with none or the run cites.
func boldOpening(s string) string {
	if len(s) < 5 || (s[:2] != "**" && s[:2] != "__") {
		return ""
	}
	end := strings.Index(s[2:], s[:2])
	if end <= 0 {
		return ""
	}
	inner := strings.TrimSpace(s[2 : 2+end])
	if inner == "" || strings.Contains(inner, "{cite:") {
		return ""
	}
	return s[:2+end+2]
}

// withItemLabel puts label, when it names a paper, at the head of a
// rewritten claim that no longer opens with it: after a stop or colon as
// it was, else with a dash ("**Alder** — according to Birch, …"). Later
// mentions of the paper the label names, outside quotes, become "it".
func withItemLabel(label, text string, x *paperIndex) string {
	text = strings.TrimSpace(text)
	named := x.namedSet(label)
	if label == "" || len(named) == 0 || strings.HasPrefix(text, label) {
		// Bold words that name no paper are emphasis, not a title.
		return text
	}
	inner := strings.TrimSpace(label[2 : len(label)-2])
	plain := strings.Trim(strings.NewReplacer("“", "", "”", "", "\"", "").Replace(inner), " .:")
	if plain != "" && strings.Contains(strings.ToLower(text), strings.ToLower(plain)) {
		// The rewrite repeats the label's text itself.
		return text
	}
	if len(named) == 1 {
		for p := range named {
			text = pronounAfterLabel(text, p, x)
		}
	}
	end := strings.TrimRight(inner, "”\"’')]*_ ")
	if end != "" && strings.ContainsAny(end[len(end)-1:], ".:!?") {
		return label + " " + text
	}
	for _, w := range dashLowered {
		if strings.HasPrefix(text, w) {
			text = strings.ToLower(w[:1]) + text[1:]
			break
		}
	}
	return label + " — " + text
}

// dashLowered are the openings of kept sentences that are lower-cased
// after a dash.
var dashLowered = []string{"According to ", "Only listed ", "The paper ", "It ", "Its "}

// pronounAfterLabel replaces the mentions of paper p in text, but its
// first word and quoted text, with "it" ("its" for a possessive).
func pronounAfterLabel(text string, p int, x *paperIndex) string {
	spans := x.mentionSpans(text, p)
	// Last first, and of mentions starting together the longest, so a
	// short name inside a title is not replaced on its own.
	sort.Slice(spans, func(a, b int) bool {
		if spans[a].start != spans[b].start {
			return spans[a].start > spans[b].start
		}
		return spans[a].end > spans[b].end
	})
	last := len(text) + 1
	for _, m := range spans {
		if m.start == 0 || m.end > last || insideQuote(text, m.start) {
			continue
		}
		last = m.start
		rest := text[m.end:]
		switch {
		case strings.HasPrefix(rest, "’s"), strings.HasPrefix(rest, "'s"):
			n := len("'s")
			if strings.HasPrefix(rest, "’s") {
				n = len("’s")
			}
			text = text[:m.start] + "its" + rest[n:]
		default:
			text = text[:m.start] + "it" + rest
		}
	}
	return text
}

// insideQuote reports whether byte i of text falls inside curly quotes.
func insideQuote(text string, i int) bool {
	return strings.Count(text[:i], "“") > strings.Count(text[:i], "”")
}

// Bounds on the quote a kept sentence carries, in words: it is whole
// sentences or clauses, at most keepQuoteWords long when a clause naming
// the paper fits, never more than maxKeepQuoteWords.
const (
	keepQuoteWords    = 25
	maxKeepQuoteWords = 40
)

// keepQuote is the part of quote a kept sentence carries: the first of its
// sentences naming paper *about (any, when about is nil), whole when it is
// short enough, else cut at clause boundaries to one that names the paper
// (shortClause). It is "" when none names it or none is short enough.
func keepQuote(quote string, about *int, x *paperIndex) string {
	quote = strings.Join(strings.Fields(quote), " ")
	names := func(s string) bool { return about == nil || x.namedSet(s)[*about] }
	for _, s := range splitQuoteSentences(quote) {
		s = strings.TrimLeft(strings.TrimSpace(s), "•·▪◦*- ")
		if s == "" || !names(s) {
			continue
		}
		if q := shortClause(s, names); q != "" {
			return finishQuote(q)
		}
	}
	return ""
}

// bibliographyQuote is the part of a bibliography entry a kept sentence
// quotes: from the sentence giving target's title to the end, or only what
// follows it (the venue and year) when the item already names the paper
// (venueOnly); whole sentences, at most keepQuoteWords long.
func bibliographyQuote(entry string, target int, x *paperIndex, venueOnly bool) string {
	entry = strings.Join(strings.Fields(entry), " ")
	sentences := splitQuoteSentences(entry)
	start := -1
	for i, s := range sentences {
		for _, m := range x.mentionSpans(s, target) {
			if !m.surname && start < 0 {
				start = i
			}
		}
	}
	if start < 0 {
		return ""
	}
	if venueOnly {
		start++
	}
	var out []string
	words := 0
	for _, s := range sentences[start:] {
		n := len(strings.Fields(s))
		if words+n > keepQuoteWords {
			break
		}
		out = append(out, s)
		words += n
	}
	return finishQuote(strings.Join(out, " "))
}

// shortClause is s when it is at most keepQuoteWords long, else the
// longest clause of s, cut at clause boundaries, that names the paper
// (names) and is that short, else the shortest such clause at most
// maxKeepQuoteWords long, else s itself when that is. A clause is a run of
// s between two of its boundaries or its ends, less a conjunction it
// opens with.
func shortClause(s string, names func(string) bool) string {
	n := len(strings.Fields(s))
	if n <= keepQuoteWords {
		return s
	}
	best, bestN, fallback, fallbackN := "", 0, "", 0
	// Clauses run between boundaries, the sentence's ends included.
	bounds := append([]clauseBound{{end: 0, next: 0}}, clauseBoundaries(s)...)
	bounds = append(bounds, clauseBound{end: len(s), next: len(s)})
	for i := 0; i < len(bounds); i++ {
		for j := i + 1; j < len(bounds); j++ {
			if i == 0 && j == len(bounds)-1 || bounds[i].next > bounds[j].end {
				continue
			}
			cand := trimClauseWord(strings.TrimSpace(s[bounds[i].next:bounds[j].end]))
			w := len(strings.Fields(cand))
			if w < 4 || !names(cand) {
				continue
			}
			if w <= keepQuoteWords && w > bestN {
				best, bestN = cand, w
			}
			if w <= maxKeepQuoteWords && (fallback == "" || w < fallbackN) {
				fallback, fallbackN = cand, w
			}
		}
	}
	switch {
	case best != "":
		return best
	case fallback != "":
		return fallback
	case n <= maxKeepQuoteWords:
		return s
	}
	return ""
}

// trimClauseWord drops the conjunction a clause after a boundary opens
// with ("while Alder commits …" quotes "Alder commits …").
func trimClauseWord(s string) string {
	w, rest, ok := strings.Cut(s, " ")
	if ok && leadingClauseWords[strings.ToLower(w)] {
		return rest
	}
	return s
}

var leadingClauseWords = map[string]bool{
	"and": true, "but": true, "or": true, "yet": true, "so": true, "thus": true, "hence": true,
	"while": true, "whereas": true, "although": true, "though": true, "because": true, "since": true,
}

// clauseBound is a clause boundary of a sentence: the clause before it
// ends at end, the one after it starts at next.
type clauseBound struct{ end, next int }

// clauseWords open a clause after a comma.
var clauseWords = map[string]bool{
	"and": true, "but": true, "or": true, "nor": true, "yet": true, "so": true, "thus": true, "hence": true,
	"while": true, "whereas": true, "which": true, "who": true, "whose": true, "where": true, "when": true,
	"although": true, "though": true, "because": true, "since": true, "unless": true, "whereby": true,
	"allowing": true, "enabling": true, "making": true, "leading": true, "resulting": true,
}

// clauseBoundaries lists the clause boundaries of s outside brackets: a
// semicolon, a colon or a dash between words, or a comma before a word
// that opens a clause.
func clauseBoundaries(s string) []clauseBound {
	var out []clauseBound
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(', '[':
			depth++
			continue
		case ')', ']':
			if depth > 0 {
				depth--
			}
			continue
		}
		if depth > 0 {
			continue
		}
		switch {
		case (s[i] == ';' || s[i] == ':') && i+1 < len(s) && s[i+1] == ' ':
			out = append(out, clauseBound{i, i + 2})
		case s[i] == ',' && i+1 < len(s) && s[i+1] == ' ':
			w, _, _ := strings.Cut(s[i+2:], " ")
			if clauseWords[strings.ToLower(strings.Trim(w, ",;:"))] {
				out = append(out, clauseBound{i, i + 2})
			}
		case strings.HasPrefix(s[i:], " — "), strings.HasPrefix(s[i:], " – "):
			n := len(" — ")
			if strings.HasPrefix(s[i:], " – ") {
				n = len(" – ")
			}
			out = append(out, clauseBound{i, i + n})
		}
	}
	return out
}

// finishQuote trims what a quoted clause should not end on (a comma, a
// colon, the sentence's full stop) and turns its double quotes straight,
// so the kept sentence's own quotes stay paired.
func finishQuote(q string) string {
	q = strings.TrimRight(strings.TrimSpace(q), " ,;:")
	q = strings.TrimSuffix(q, ".")
	return strings.NewReplacer("“", "\"", "”", "\"").Replace(q)
}

// splitQuoteSentences cuts text after ". ", "! " and "? ".
func splitQuoteSentences(text string) []string {
	var out []string
	start := 0
	for i := 0; i+1 < len(text); i++ {
		if strings.IndexByte(".!?", text[i]) >= 0 && text[i+1] == ' ' {
			out = append(out, text[start:i+1])
			start = i + 2
		}
	}
	return append(out, text[start:])
}

// resolveKeep applies the second judge's word, or its absence, to a keep
// edit: judged says whether the judge answered for this claim, remove and
// confirm what it said.
func resolveKeep(p *plannedEdit, judged, remove, confirm bool) {
	k := p.keep
	switch {
	case judged && remove && !k.neverRemove:
		p.kind, p.apply, k.removeConfirmed = editRemove, true, true
	case judged && !confirm:
		// The weaker form is wrong, or the claim is right as written.
		p.apply = false
	default:
		p.apply = p.kind != editKeep
	}
}

// countKeeps counts what became of the last mentions once the plans are
// final.
func countKeeps(plans []plannedEdit, o *attributionOutcome) {
	for _, p := range plans {
		k := p.keep
		if k == nil {
			continue
		}
		switch {
		case p.kind == editRemove && p.apply && k.removeConfirmed:
			o.removedConfirmed++
		case p.kind == editRemove && p.apply:
			o.removedUnconfirmed++
		case !p.apply || p.kind == editKeep:
			o.keptAsWritten++
		case k.form == keepReported:
			o.keptReported++
		case k.form == keepHedged:
			o.keptHedged++
		case k.form == keepCorrected:
			o.keptCorrected++
		case k.form == keepFilled:
			o.keptFilled++
		}
	}
}

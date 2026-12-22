package conversation

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Planning and applying the support check's edits (attribution.go).

type editKind string

const (
	editKeep    editKind = ""
	editRemove  editKind = "remove"
	editRewrite editKind = "rewrite"
	editRecite  editKind = "recite"
	editMove    editKind = "move"
	// editRecredit cites, in place of a claim's quotes, a verified quote
	// of another source that states it, with the claim reworded to credit
	// that source's paper when it named another (text).
	editRecredit editKind = "recredit"
	// editFill replaces the cited cells of a table row with tableFiller,
	// so the row stays and no cell is left empty.
	editFill editKind = "fill"
)

// tableFiller is what a table cell says once the check found that nothing
// cited states what it said.
const tableFiller = "not stated in the retrieved passages"

// plannedEdit is what the check would do to one claim. apply is set once
// the edit is confirmed (or needs no confirming).
type plannedEdit struct {
	kind editKind
	// text is a rewrite's sentence; attributed marks one in the "B notes
	// that A …" form, for a provenance violation.
	text       string
	attributed bool
	move       string
	// reciteSource (0-based) and reciteQuote are the own passage a
	// provenance violation is re-cited to, or the source a recredit cites;
	// recitePaper is that source's paper ("P3"), for the second judge.
	reciteSource int
	reciteQuote  string
	recitePaper  string
	// reported marks a recredit to another paper's related work or
	// bibliography, given as that paper's account ("B notes that A …").
	reported bool
	// viaCorrection marks a rewrite whose correction cites another
	// reference of the part (reciteSource, reciteQuote): a re-credit.
	viaCorrection bool
	// keep is set for a claim that is the answer's last mention of a paper
	// (attribution_keep.go): the edit keeps the paper in a weaker form
	// instead of removing the claim, and only a second judge that says so
	// removes it.
	keep *lastMentionKeep
	// issue is why: the verdict, "provenance:<kind>", or a relevance issue
	// (issueOffTopic, issueTangential).
	issue  string
	reason string
	apply  bool
	// note is what the relevance check did with a claim it left as it was
	// ("relation", "capped", "reframe_<reason>"), for the trail.
	note string
}

func (p plannedEdit) provenance() bool { return strings.HasPrefix(p.issue, "provenance:") }

func (p plannedEdit) relevance() bool { return p.issue == issueOffTopic || p.issue == issueTangential }

// applyClaimVerdicts plans and applies the verdicts' edits without
// provenance or a second judge.
func applyClaimVerdicts(original, work *CitedAnswer, lines [][]answerLine, blocks [][]answerBlock, claims []attributionClaim, verdicts []claimVerdict) (*CitedAnswer, attributionOutcome) {
	var o attributionOutcome
	plans := planEdits(claims, verdicts, nil, nil, work, false, &o)
	for i := range plans {
		plans[i].apply = plans[i].kind != editKeep
	}
	return applyPlans(original, work, lines, blocks, claims, plans, nil, &o), o
}

// planEdits turns the verdicts into edits. A provenance violation is
// re-cited to a verified quote of its own passages, else re-credited to
// another shown source that states it (verifiedRecredit), else rewritten in
// the attributed form, else removed, whatever its verdict. Otherwise an
// unsupported claim whose citation belongs next door has it moved; an
// unsupported or contradicted one that another source of the answer states
// is re-credited to it (verifiedRecredit), else rewritten by a correction
// that passes constrainCorrection, else removed. A table row that would go
// for want of support keeps its place with its cited cells filled in
// (editFill), unless it was contradicted.
func planEdits(claims []attributionClaim, verdicts []claimVerdict, x *paperIndex, sources []Source, work *CitedAnswer, provenance bool, o *attributionOutcome) []plannedEdit {
	o.claims = len(claims)
	plans := make([]plannedEdit, len(claims))
	shown := shownSources(work, claims, len(sources))
	for i, c := range claims {
		v := verdicts[i]
		refs := work.Parts[c.part].References
		// Paper ids in the rewrites become names, in verdicts too, for
		// guardLastMentions.
		v.corrected = namePaperIDs(v.corrected, c, work.Parts[c.part].Markdown, x)
		if v.recredit != nil {
			r := *v.recredit
			r.corrected = namePaperIDs(r.corrected, c, work.Parts[c.part].Markdown, x)
			v.recredit = &r
		}
		verdicts[i] = v
		switch v.verdict {
		case verdictSupported:
			o.supported++
		case verdictPartial:
			o.partial++
		case verdictUnsupported:
			o.unsupported++
		case verdictContradicted:
			o.contradicted++
		}
		refCount := len(refs)
		// tryRecredit plans the first pass's re-credit when it verifies.
		tryRecredit := func(p *plannedEdit) {
			if v.recredit == nil {
				return
			}
			o.recreditOffered++
			r, reason := verifiedRecredit(v.recredit, c, shown, x, sources, provenance)
			if reason != "" {
				o.rejectRecredit(reason)
				return
			}
			p.kind, p.reciteSource, p.reciteQuote, p.recitePaper, p.text, p.reported = editRecredit, r.source, r.quote, r.paper, r.text, r.reported
		}
		// tryCorrection plans the first pass's correction when it passes
		// constrainCorrection; one that cites another reference of the part
		// instead (a re-credit written as a correction) is held to the same
		// rules with those references as its own.
		tryCorrection := func(p *plannedEdit, attributed bool) {
			if strings.TrimSpace(v.corrected) == "" {
				return
			}
			fixed, reason := constrainCorrection(v.corrected, c, refCount, x, refs, sources, attributed, provenance)
			if reason == "" {
				p.kind, p.text, p.attributed = editRewrite, fixed, attributed
				return
			}
			if reason == rejectForeignMarker {
				o.recreditOffered++
				fixed, n, why := correctionRecredit(v.corrected, c, refs, x, sources, provenance)
				if why == "" {
					p.kind, p.text, p.viaCorrection = editRewrite, fixed, true
					p.reciteSource, p.reciteQuote = refs[n].SourceIndex-1, refs[n].Quote
					if pp := x.paperOf(sources, refs[n].SourceIndex); pp >= 0 {
						p.recitePaper = paperID(pp)
					}
					return
				}
				o.rejectRecredit("correction_" + why)
			}
			o.reject(reason)
		}
		if c.prov != "" {
			o.provViolations++
			p := plannedEdit{kind: editRemove, issue: "provenance:" + c.prov}
			if v.recite != nil {
				o.reciteOffered++
			}
			if src, quote, ok := verifiedRecite(v.recite, c, sources, x); ok {
				p.kind, p.reciteSource, p.reciteQuote = editRecite, src, quote
				if pp := x.paperOf(sources, src+1); pp >= 0 {
					p.recitePaper = paperID(pp)
				}
			} else {
				if v.recite != nil {
					o.reject("recite_unverified")
				}
				tryRecredit(&p)
			}
			if p.kind == editRemove {
				tryCorrection(&p, true)
			}
			if p.kind == editRemove && fillable(c, partLines(work, c)) {
				p.kind = editFill
			}
			plans[i] = p
			continue
		}
		if v.verdict != verdictUnsupported && v.verdict != verdictContradicted {
			continue
		}
		p := plannedEdit{kind: editRemove, issue: string(v.verdict)}
		switch {
		case v.verdict == verdictUnsupported && v.move == "previous" && c.prev != nil,
			v.verdict == verdictUnsupported && v.move == "next" && c.next != nil:
			p.kind, p.move = editMove, v.move
		default:
			tryRecredit(&p)
			if p.kind == editRemove {
				tryCorrection(&p, false)
			}
			if p.kind == editRemove && v.verdict == verdictUnsupported && fillable(c, partLines(work, c)) {
				p.kind = editFill
			}
		}
		plans[i] = p
	}
	return plans
}

var paperIDRe = regexp.MustCompile(`\bP([1-9][0-9]{0,2})\b`)

// namePaperIDs replaces the ids of the papers table ("P3") that a first-pass
// rewrite names papers by with the names the answer calls them by (else
// their short names or titles), unless the claim itself has that word.
func namePaperIDs(s string, c attributionClaim, part string, x *paperIndex) string {
	if s == "" || x == nil {
		return s
	}
	own := map[string]bool{}
	for _, id := range paperIDRe.FindAllString(c.text+" "+c.leadIn, -1) {
		own[id] = true
	}
	return paperIDRe.ReplaceAllStringFunc(s, func(id string) string {
		var n int
		fmt.Sscanf(id, "P%d", &n)
		if n < 1 || n > len(x.papers) || own[id] {
			return id
		}
		for _, text := range []string{c.text, c.leadIn, part} {
			if name := x.displayName(text, n-1); name != "" {
				return name
			}
		}
		return displayName(x, n-1)
	})
}

// correctionRecredit validates a correction that cites references of the
// part other than the claim's own: a re-credit to quotes the answer already
// cites, which verification has found in their sources. The correction is
// held to constrainCorrection with the references it cites taken as the
// claim's own, their papers as the quoted ones (so it may name them), and
// must cite at least one of them. It returns the cleaned sentence and the
// first such reference, or the reason it is turned down.
func correctionRecredit(corrected string, c attributionClaim, refs []AnswerReference, x *paperIndex, sources []Source, provenance bool) (string, int, string) {
	if c.table {
		return "", 0, rejectTable
	}
	own := map[int]bool{}
	for _, n := range c.cites {
		own[n] = true
	}
	var cites []int
	first := -1
	for _, n := range uniqueInts(citedIndices(canonicalCiteMarkers(corrected), len(refs))) {
		cites = append(cites, n)
		if !own[n] && first < 0 {
			first = n
		}
	}
	if first < 0 {
		return "", 0, rejectNoMarker
	}
	moved := c
	moved.cites = cites
	moved.quoted = map[int]bool{}
	for _, n := range cites {
		if p := x.paperOf(sources, refs[n].SourceIndex); p >= 0 {
			moved.quoted[p] = true
		}
	}
	fixed, reason := constrainCorrection(corrected, moved, len(refs), x, refs, sources, true, provenance)
	if reason != "" {
		return "", 0, reason
	}
	return fixed, first, ""
}

// partLines is the claim's part cut into lines (for fillable, which only
// reads the claim's row).
func partLines(work *CitedAnswer, c attributionClaim) []answerLine {
	return splitAnswerLines(work.Parts[c.part].Markdown)
}

// fillable reports whether claim c is a table row whose cited cells can be
// filled in instead of the row being removed: none of them is its first
// cell, which says what the row is about.
func fillable(c attributionClaim, pl []answerLine) bool {
	if !c.table || len(c.span) != 1 {
		return false
	}
	q := c.span[0]
	if q.line >= len(pl) || q.seg >= len(pl[q.line].segs) {
		return false
	}
	_, ok := fillTableCells(pl[q.line].segs[q.seg].text, c.cites)
	return ok
}

// fillTableCells replaces each cell of row that carries a marker of cites
// with tableFiller. It reports false, changing nothing, when no cell does or
// the first cell does.
func fillTableCells(row string, cites []int) (string, bool) {
	set := map[int]bool{}
	for _, n := range cites {
		set[n] = true
	}
	cells := splitTableCells(row)
	// cells[0] is what precedes the first pipe, the last what follows the
	// last one; the row's cells lie between.
	if len(cells) < 3 {
		return row, false
	}
	changed := false
	for i := 1; i < len(cells)-1; i++ {
		hit := false
		for _, n := range citedIndices(cells[i], 1<<30) {
			if set[n] {
				hit = true
			}
		}
		if !hit {
			continue
		}
		if i == 1 {
			return row, false
		}
		cells[i] = " " + tableFiller + " "
		changed = true
	}
	if !changed {
		return row, false
	}
	return strings.Join(cells, "|"), true
}

// splitTableCells cuts a table row at its unescaped pipes outside inline
// code.
func splitTableCells(row string) []string {
	var cells []string
	start, code := 0, false
	for i := 0; i < len(row); i++ {
		switch row[i] {
		case '\\':
			i++
		case '`':
			code = !code
		case '|':
			if !code {
				cells = append(cells, row[start:i])
				start = i + 1
			}
		}
	}
	return append(cells, row[start:])
}

// shownSources lists the sources (0-based) whose text the first pass was
// shown: those the answer cites, then the own passages sent with
// provenance violations, each once.
func shownSources(work *CitedAnswer, claims []attributionClaim, n int) []int {
	seen := map[int]bool{}
	var out []int
	add := func(i int) {
		if i >= 0 && i < n && !seen[i] {
			seen[i] = true
			out = append(out, i)
		}
	}
	for _, p := range work.Parts {
		for _, r := range p.References {
			add(r.SourceIndex - 1)
		}
	}
	for _, c := range claims {
		for _, i := range c.candidates {
			add(i)
		}
	}
	return out
}

// recredit is a verified re-credit: the source (0-based) and quote to cite,
// the source's paper, and the claim's new wording ("" to keep it).
type recredit struct {
	source   int
	quote    string
	paper    string
	text     string
	reported bool
}

// Reasons a recredit is turned down.
const (
	rejectRecreditUnverified = "recredit_unverified"
	rejectRecreditSame       = "recredit_same"
	rejectRecreditSubject    = "recredit_subject"
)

// verifiedRecredit checks the checker's re-credit of an unsupported or
// contradicted claim to another source: the quote must be found, as quote
// verification finds quotes, in a source the checker was shown (shown)
// that the claim does not cite already, long enough to prove where it came
// from and not abridged. The claim, as it stands or as reworded, must then
// credit that source's paper by the provenance rule: name it, or give the
// statement as its account ("B notes that A …") when the source is its
// related work or bibliography, and name no paper the claim, its subject
// or the new source does not. A table row is never reworded. It returns the
// reason it is turned down, or "".
func verifiedRecredit(r *recreditChoice, c attributionClaim, shown []int, x *paperIndex, sources []Source, provenance bool) (recredit, string) {
	q := strings.Join(strings.Fields(r.quote), " ")
	if q == "" || HasEllipsis(q) || len(foldForMatch(q)) < MinEvidenceLen {
		return recredit{}, rejectRecreditUnverified
	}
	src, same := -1, -1
	for _, i := range shown {
		if !QuoteFoundIn(q, sources[i].Text) {
			continue
		}
		if c.citesSource(i) {
			if same < 0 {
				same = i
			}
			continue
		}
		src = i
		break
	}
	if x == nil {
		x = buildPaperIndex(sources, nil)
	}
	if src < 0 && same >= 0 {
		// The claim's own source, reworded, when that source is another
		// paper's text about the claim's subject: the claim misstated whose
		// account it is ("A does X" over B's related work), and the
		// rewording gives it as B's ("B notes that A …"); the rules below
		// hold it to that. Unreworded it would change nothing, and over the
		// subject's own text it is a correction, not a re-credit.
		if p := x.paperOf(sources, same+1); strings.TrimSpace(r.corrected) == "" || p < 0 || c.subject[p] || c.own[p] {
			return recredit{}, rejectRecreditSame
		}
		src = same
	}
	if src < 0 {
		return recredit{}, rejectRecreditUnverified
	}
	out := recredit{source: src, quote: q}
	paper := x.paperOf(sources, src+1)
	quoted := map[int]bool{}
	if paper >= 0 {
		quoted[paper] = true
		out.paper = paperID(paper)
	}
	ref := AnswerReference{SourceIndex: src + 1, Quote: q}
	roles := rolesOf([]AnswerReference{ref}, sources)
	text := c.text
	if corrected := strings.TrimSpace(r.corrected); corrected != "" {
		s, reason := constrainRecredit(corrected, c, x, sources[src])
		if reason != "" {
			return recredit{}, reason
		}
		out.text, text = s, s
	}
	// The provenance rule decides even with the provenance check off: a
	// recredit must not credit one paper with another's text.
	subject := c.subject
	if !provenance && subject == nil {
		subject = x.namedSet(c.text)
	}
	roles.otherWork = x.presentsOtherWork(c.leadIn, text, quoted)
	if issue, _ := provenanceIssue(x, text, subject, quoted, roles); issue != "" {
		return recredit{}, rejectRecreditSubject
	}
	role := sources[src].Role
	out.reported = role == roleRelatedWork || role == roleReferences || role == roleFrontMatter
	if out.reported && (paper < 0 || !x.namedSet(text)[paper]) {
		// Another paper's account of a work backs only a sentence that
		// gives it as that paper's ("B notes that A …").
		return recredit{}, rejectRecreditSubject
	}
	return out, ""
}

// citesSource reports whether the claim already cites source i (0-based).
func (c attributionClaim) citesSource(i int) bool {
	for _, s := range c.citeSources {
		if s == i {
			return true
		}
	}
	return false
}

// constrainRecredit validates a recredit's rewording as constrainCorrection
// does a correction (one line of prose, at most about twice the claim's
// length), its markers dropped (the new one is added when it is applied).
// It may name the papers the claim names or is about, and those of the new
// source: its own paper and the papers its text names.
func constrainRecredit(corrected string, c attributionClaim, x *paperIndex, src Source) (string, string) {
	if c.table {
		return "", rejectTable
	}
	if strings.ContainsAny(corrected, "\n\r") {
		return "", rejectMultiline
	}
	s := strings.Join(strings.Fields(citeMarkerRe.ReplaceAllString(canonicalCiteMarkers(corrected), " ")), " ")
	s = strings.TrimSpace(strings.ReplaceAll(s, " .", "."))
	if s == "" {
		return "", rejectEmpty
	}
	if strings.HasPrefix(s, "#") || strings.HasPrefix(s, "|") || listMarkerRe.MatchString(s) || strings.HasPrefix(s, ">") {
		return "", rejectStructure
	}
	if utf8.RuneCountInString(s) > 2*utf8.RuneCountInString(c.text)+40 {
		return "", rejectTooLong
	}
	allowed := x.namedSet(src.Text)
	if p, ok := x.byDoc[src.DocID]; ok {
		allowed[p] = true
	}
	for p := range x.namedSet(s) {
		if !c.own[p] && !c.subject[p] && !allowed[p] {
			return "", rejectNamesChanged
		}
	}
	return s, ""
}

// verifiedRecite checks the checker's re-citation of a provenance
// violation: a quote found, as quote verification finds quotes, in one of
// the claim's own passages, long enough to prove where it came from and
// not abridged. It returns the passage's source index and the quote.
//
// The checker also reads each paper's abstract, and may quote that: a quote
// not in the passage it names is then looked for in the other passages of
// the papers the claim is about (their own text, not their related work or
// bibliography), and cited from the first one that has it.
func verifiedRecite(r *reciteChoice, c attributionClaim, sources []Source, x *paperIndex) (int, string, bool) {
	if r == nil {
		return 0, "", false
	}
	q := strings.Join(strings.Fields(r.quote), " ")
	if HasEllipsis(q) || len(foldForMatch(q)) < MinEvidenceLen {
		return 0, "", false
	}
	if r.passage >= 0 && r.passage < len(c.candidates) {
		if src := c.candidates[r.passage]; src >= 0 && src < len(sources) && QuoteFoundIn(q, sources[src].Text) {
			return src, q, true
		}
	}
	if x == nil {
		return 0, "", false
	}
	about := map[int]bool{}
	for _, p := range c.uncovered {
		about[p] = true
	}
	if len(about) == 0 {
		for p := range c.subject {
			about[p] = true
		}
	}
	for i, s := range sources {
		p, ok := x.byDoc[s.DocID]
		if !ok || !about[p] || s.Role == roleReferences || s.Role == roleRelatedWork || s.Role == roleFrontMatter {
			continue
		}
		if QuoteFoundIn(q, s.Text) {
			return i, q, true
		}
	}
	return 0, "", false
}

// Reasons a correction is turned down (rag.attribution.corrections_rejected).
const (
	rejectTable         = "table"
	rejectEmpty         = "empty"
	rejectMultiline     = "multiline"
	rejectStructure     = "structure"
	rejectTooLong       = "too_long"
	rejectNoMarker      = "no_marker"
	rejectForeignMarker = "foreign_marker"
	rejectNamesChanged  = "names_changed"
	rejectProvenance    = "provenance"
)

// constrainCorrection validates the checker's rewrite of a claim and
// returns it cleaned up, or the reason it is turned down (the claim is then
// removed: removal is preferred to a doubtful rewrite). A correction must
// be one line of prose at most about twice the claim's length; cite at
// least one of the claim's own references and no other (markers past the
// part's references point at nothing and are dropped); name every paper
// the claim's own text names and no paper the claim is not about (for an
// attributed rewrite, the quoted papers may be added); and, with provenance
// on, pass the provenance rule itself. A table row is never rewritten.
func constrainCorrection(corrected string, c attributionClaim, refCount int, x *paperIndex, refs []AnswerReference, sources []Source, attributed, provenance bool) (string, string) {
	if c.table {
		return "", rejectTable
	}
	trimmed := strings.TrimSpace(corrected)
	if trimmed == "" {
		return "", rejectEmpty
	}
	if strings.ContainsAny(trimmed, "\n\r") {
		return "", rejectMultiline
	}
	s := strings.Join(strings.Fields(trimmed), " ")
	if strings.HasPrefix(s, "#") || strings.HasPrefix(s, "|") || listMarkerRe.MatchString(s) || strings.HasPrefix(s, ">") {
		return "", rejectStructure
	}
	if utf8.RuneCountInString(s) > 2*utf8.RuneCountInString(c.text)+40 {
		return "", rejectTooLong
	}
	s = canonicalCiteMarkers(s)
	own := make(map[int]bool, len(c.cites))
	for _, n := range c.cites {
		own[n] = true
	}
	kept, foreign := 0, false
	var keptCites []int
	s = citeMarkerRe.ReplaceAllStringFunc(s, func(m string) string {
		var n int
		fmt.Sscanf(m, "{cite:%d}", &n)
		switch {
		case own[n]:
			kept++
			keptCites = append(keptCites, n)
			return m
		case n >= 0 && n < refCount:
			foreign = true
		}
		return ""
	})
	if foreign {
		return "", rejectForeignMarker
	}
	if kept == 0 {
		return "", rejectNoMarker
	}
	s = strings.Join(strings.Fields(s), " ")
	if x != nil {
		names := x.namedSet(s)
		for p := range c.own {
			if !names[p] {
				return "", rejectNamesChanged
			}
		}
		for p := range names {
			if !c.own[p] && !c.subject[p] && !(attributed && c.quoted[p]) {
				return "", rejectNamesChanged
			}
		}
		if provenance {
			quoted := map[int]bool{}
			var kept []AnswerReference
			for _, n := range keptCites {
				if p := x.paperOf(sources, refs[n].SourceIndex); p >= 0 {
					quoted[p] = true
				}
				kept = append(kept, refs[n])
			}
			roles := rolesOf(kept, sources)
			roles.otherWork = x.presentsOtherWork(c.leadIn, s, quoted)
			if issue, _ := provenanceIssue(x, s, c.subject, quoted, roles); issue != "" {
				return "", rejectProvenance
			}
		}
	}
	return s, ""
}

// applyPlans edits work (a copy of original, cut into lines and blocks) by
// the plans marked for applying, in order: provenance edits, then
// corrections and removals, then citation moves; then dedupe, emptied
// lead-ins, unused references and grounding. A removed claim takes its
// whole passage with it; a correction replaces the whole passage but the
// bold title its item opens with (itemLabel). When the edits would leave
// no grounded part, original is returned. x may be nil.
func applyPlans(original, work *CitedAnswer, lines [][]answerLine, blocks [][]answerBlock, claims []attributionClaim, plans []plannedEdit, x *paperIndex, o *attributionOutcome) *CitedAnswer {
	changed := false
	removed := make([]map[int]bool, len(work.Parts))
	for i := range removed {
		removed[i] = map[int]bool{}
	}
	var rewritten []attributionClaim
	for stage := 0; stage < 3; stage++ {
		for i, c := range claims {
			p := plans[i]
			if !p.apply || p.kind == editKeep {
				continue
			}
			switch {
			case stage == 0 && p.provenance(),
				stage == 1 && !p.provenance() && p.kind != editMove,
				stage == 2 && p.kind == editMove:
			default:
				continue
			}
			pl := lines[c.part]
			last := c.span[len(c.span)-1]
			seg := &pl[last.line].segs[last.seg]
			switch p.kind {
			case editRemove:
				for _, q := range c.span {
					pl[q.line].segs[q.seg].drop = true
				}
				removed[c.part][c.block] = true
				switch {
				case p.provenance():
					o.provRemoved++
				case p.issue == issueOffTopic:
					o.relevanceRemoved++
				default:
					o.removed++
				}
			case editRewrite:
				label := itemLabel(pl, blocks[c.part][c.block], c)
				for _, q := range c.span[:len(c.span)-1] {
					pl[q.line].segs[q.seg].drop = true
				}
				seg.text = withItemLabel(label, p.text, x)
				rewritten = append(rewritten, c)
				switch {
				case p.keep != nil:
					// Counted with the last mentions (countKeeps).
				case p.viaCorrection:
					o.recredited++
				case p.attributed:
					o.provAttributed++
				case p.issue == issueTangential:
					o.relevanceReframed++
				default:
					o.rewritten++
				}
			case editRecite:
				refs := &work.Parts[c.part].References
				*refs = append(*refs, AnswerReference{SourceIndex: p.reciteSource + 1, Quote: p.reciteQuote})
				// The quotes from papers the claim is about stay; the others
				// credited it through another paper's text.
				drop := map[int]bool{}
				for _, n := range c.cites {
					if p, ok := c.citePapers[n]; !ok || !c.subject[p] {
						drop[n] = true
					}
				}
				seg.text = replaceCiteMarkers(seg.text, drop, len(*refs)-1)
				o.provRecited++
			case editRecredit:
				refs := &work.Parts[c.part].References
				*refs = append(*refs, AnswerReference{SourceIndex: p.reciteSource + 1, Quote: p.reciteQuote})
				n := len(*refs) - 1
				if p.text != "" {
					label := itemLabel(pl, blocks[c.part][c.block], c)
					for _, q := range c.span[:len(c.span)-1] {
						pl[q.line].segs[q.seg].drop = true
					}
					seg.text = withItemLabel(label, addCiteMarkers(p.text, []int{n}), x)
					rewritten = append(rewritten, c)
				} else {
					drop := map[int]bool{}
					for _, k := range c.cites {
						drop[k] = true
					}
					seg.text = replaceCiteMarkers(seg.text, drop, n)
				}
				if p.reported {
					o.reported++
				} else {
					o.recredited++
				}
			case editFill:
				filled, ok := fillTableCells(seg.text, c.cites)
				if !ok {
					continue
				}
				seg.text = filled
				o.tableFilled++
			case editMove:
				target := c.prev
				if p.move == "next" {
					target = c.next
				}
				if target == nil || seg.drop || pl[target.line].segs[target.seg].drop {
					continue
				}
				t := &pl[target.line].segs[target.seg]
				t.text = addCiteMarkers(t.text, c.cites)
				set := map[int]bool{}
				for _, n := range c.cites {
					set[n] = true
				}
				seg.text = stripCiteMarkers(seg.text, set)
				o.moved++
			}
			changed = true
		}
	}
	if !changed {
		return original
	}
	for _, c := range rewritten {
		if dedupeCorrection(lines[c.part], blocks[c.part][c.block], c.span[len(c.span)-1], len(work.Parts[c.part].References)) {
			o.deduped++
		}
	}
	for pi := range work.Parts {
		o.leadInsDropped += dropEmptiedLeadIns(lines[pi], blocks[pi], removed[pi], len(work.Parts[pi].References))
		work.Parts[pi].Markdown = renderAnswerLines(lines[pi])
		pruneUnusedReferences(&work.Parts[pi])
	}
	ok, counts := groundAnswerCounts(work)
	if !ok {
		o.keptOriginal = true
		o.rewritten, o.removed, o.deduped, o.leadInsDropped, o.moved = 0, 0, 0, 0, 0
		o.provRecited, o.provAttributed, o.provRemoved = 0, 0, 0
		o.relevanceRemoved, o.relevanceReframed = 0, 0
		o.recredited, o.reported, o.tableFilled = 0, 0, 0
		return original
	}
	o.sectionsDropped = counts.sectionsDropped
	o.partsDropped = len(original.Parts) - len(work.Parts)
	return work
}

var citeWithSpaceRe = regexp.MustCompile(`( ?)\{cite:(\d+)\}`)

// replaceCiteMarkers puts the marker of cite n where the first marker of a
// cite in drop was and removes the others; without any, it adds the marker
// as addCiteMarkers does. A table row keeps its cells this way.
func replaceCiteMarkers(s string, drop map[int]bool, n int) string {
	first := -1
	for _, m := range citeMarkerRe.FindAllStringSubmatchIndex(s, -1) {
		var k int
		fmt.Sscanf(s[m[2]:m[3]], "%d", &k)
		if drop[k] {
			first = m[0]
			break
		}
	}
	if first < 0 {
		return addCiteMarkers(s, []int{n})
	}
	marker := fmt.Sprintf("{cite:%d}", n)
	s = s[:first] + marker + s[first:]
	// The inserted marker is never in drop (n is a new reference).
	return stripCiteMarkers(s, drop)
}

// stripCiteMarkers removes the markers of cites in drop from s, with the
// space before a marker when nothing else follows it.
func stripCiteMarkers(s string, drop map[int]bool) string {
	if len(drop) == 0 {
		return s
	}
	var b strings.Builder
	last := 0
	for _, m := range citeWithSpaceRe.FindAllStringSubmatchIndex(s, -1) {
		var n int
		fmt.Sscanf(s[m[4]:m[5]], "%d", &n)
		if !drop[n] {
			continue
		}
		b.WriteString(s[last:m[0]])
		// Keep the space when another marker follows ("x {cite:0}{cite:1}").
		if m[3] > m[2] && strings.HasPrefix(s[m[1]:], "{cite:") {
			b.WriteString(" ")
		}
		last = m[1]
	}
	b.WriteString(s[last:])
	return b.String()
}

// addCiteMarkers adds markers for cites to s: after its last marker when it
// has one, else before its closing punctuation ("Writes are batched." gives
// "Writes are batched {cite:0}.").
func addCiteMarkers(s string, cites []int) string {
	if citeMarkerRe.MatchString(s) {
		return mergeCiteMarkers(s, cites)
	}
	var add strings.Builder
	seen := map[int]bool{}
	for _, n := range cites {
		if !seen[n] {
			seen[n] = true
			fmt.Fprintf(&add, "{cite:%d}", n)
		}
	}
	if add.Len() == 0 {
		return s
	}
	trimmed := strings.TrimRight(s, " \t")
	end := len(trimmed)
	for end > 0 && strings.IndexByte(".!?:;", trimmed[end-1]) >= 0 {
		end--
	}
	if end == 0 {
		return s
	}
	return trimmed[:end] + " " + add.String() + trimmed[end:] + s[len(trimmed):]
}

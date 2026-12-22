package conversation

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// Provenance: which paper a cited claim is about, and whether its quotes
// come from that paper.
//
// A verbatim quote can still credit the wrong paper. Paper B's related work
// or bibliography names paper A ("[12] shards the log by key"), and a
// sentence about A cites that line: the quote is in B, it says what the
// sentence says, and the support check passes it, yet A is credited through
// B's text. So every cited claim is matched, in code, against the names of
// the papers in the context (title, short name, first author): a claim that
// names a paper none of its quotes come from, without presenting the
// statement as what the quoted paper says ("B notes that A …", "according to
// B"), violates provenance, and so does a claim that cites only a
// bibliography entry for anything beyond bibliographic facts. A violation is
// re-cited to the named paper's own text when that supports it, rewritten
// to the attributed form, or removed (attribution.go). The same matcher
// keeps a correction from losing the paper it is about, and the summary
// from naming papers the final body no longer has (summary_check.go).

// Passage roles (Source.Role).
const (
	roleBody        = "body"
	roleRelatedWork = "related_work"
	roleReferences  = "references"
	roleFrontMatter = "front_matter"
)

// contextPaper is one paper of the answer's context and the names a
// sentence can call it by.
type contextPaper struct {
	docID string
	title string
	// abstract is the paper's abstract or overview summary, for the judges.
	abstract string
	// names are token sequences (lower-cased words) matched at word
	// boundaries: the full title and short names.
	names [][]string
	// secondary marks the names that are only an acronym or camel-case
	// word inside the title (keyed by their tokens joined by spaces): such
	// a word is often the paper's topic, not what it is called, and is
	// dropped when the context uses it as a topic (dropTopicNames).
	secondary map[string]bool
	// surname is the first author's surname as written; it matches before
	// "et al." in any case and, capitalised as written, on its own.
	surname string
	// leadAuthor is the first author's surname even when another paper
	// shares it (surname is then cleared), lower-cased.
	leadAuthor string
	// year is the publication year when known ("2019"): "Lovelace et al.
	// (2021)" does not name a paper of 2019.
	year string
}

// paperIndex is the context's papers, in first-seen order of sources.
type paperIndex struct {
	papers []contextPaper
	byDoc  map[string]int
	// relations are the papers' relation labels for a list or survey
	// question (relations.go), by paper; nil without labels.
	relations map[int]paperRelation
}

const maxPaperAbstractRunes = 600

// buildPaperIndex lists the distinct papers of sources with their names.
// A short name or surname that two papers share names neither.
func buildPaperIndex(sources []Source, overviews map[string]db.DocumentOverview) *paperIndex {
	x := &paperIndex{byDoc: map[string]int{}}
	type cand struct {
		paper   int
		primary bool
	}
	shortNames := map[string][]cand{}
	surnames := map[string][]int{}
	for _, s := range sources {
		if s.DocID == "" {
			continue
		}
		if _, ok := x.byDoc[s.DocID]; ok {
			continue
		}
		ov := overviews[s.DocID]
		title := strings.TrimSpace(ov.Description)
		if title == "" {
			title = sourcePaperTitle(s)
		}
		abstract := firstNonEmpty(ov.Abstract, ov.Summary)
		if abstract == "" && s.External {
			abstract = s.Text
		}
		p := contextPaper{docID: s.DocID, title: title, abstract: truncateRunes(strings.Join(strings.Fields(abstract), " "), maxPaperAbstractRunes), year: pubYear(ov.PubYear)}
		i := len(x.papers)
		x.byDoc[s.DocID] = i
		// A full title of three words or more: a shorter one ("Replicated
		// logs") reads as an ordinary phrase.
		if full := nameTokens(title); len(full) >= 3 && usableName(full) {
			p.names = append(p.names, full)
		}
		for _, n := range titleShortNames(title) {
			key := strings.Join(n.tokens, " ")
			shortNames[key] = append(shortNames[key], cand{i, n.primary})
		}
		if sn := leadAuthorSurname(firstNonEmpty(ov.Authors, s.Authors)); sn != "" {
			surnames[strings.ToLower(sn)] = append(surnames[strings.ToLower(sn)], i)
			p.surname = sn
			p.leadAuthor = strings.ToLower(sn)
		}
		x.papers = append(x.papers, p)
	}
	for key, cs := range shortNames {
		var primaries, all []int
		for _, c := range cs {
			all = appendUnique(all, c.paper)
			if c.primary {
				primaries = appendUnique(primaries, c.paper)
			}
		}
		owners := all
		switch {
		case len(primaries) == 1:
			// A short name before a title's colon wins over the same word
			// inside another title ("BERT: …" over "… a BERT variant").
			owners = primaries
		case len(primaries) > 1:
			owners = nil
		case len(all) > 1:
			owners = nil
		}
		if len(owners) == 1 {
			p := &x.papers[owners[0]]
			tokens := strings.Fields(key)
			if !hasName(p.names, tokens) {
				p.names = append(p.names, tokens)
				if len(primaries) == 0 {
					if p.secondary == nil {
						p.secondary = map[string]bool{}
					}
					p.secondary[key] = true
				}
			}
		}
	}
	// A secondary name that another paper's title or abstract uses is the
	// field's word for a topic ("Extending XYZ with …" beside abstracts
	// that discuss XYZ), not this paper's name.
	for i := range x.papers {
		var others []string
		for j, q := range x.papers {
			if j != i {
				others = append(others, q.title, q.abstract)
			}
		}
		x.papers[i].dropSecondaryIn(strings.Join(others, "\n"))
	}
	for _, ps := range surnames {
		if len(ps) > 1 {
			for _, i := range ps {
				x.papers[i].surname = ""
			}
		}
	}
	return x
}

// dropTopicNames drops the secondary names (see contextPaper.secondary)
// that the question uses: what the question asks about is its topic, and a
// sentence answering it uses the word without naming the one paper whose
// title happens to contain it.
func (x *paperIndex) dropTopicNames(question string) {
	if x == nil || strings.TrimSpace(question) == "" {
		return
	}
	for i := range x.papers {
		x.papers[i].dropSecondaryIn(question)
	}
}

// dropSecondaryIn removes the paper's secondary names that occur in text,
// matched as names are (nameAt), so "XYZ" goes when text has "XYZ-2".
func (p *contextPaper) dropSecondaryIn(text string) {
	if len(p.secondary) == 0 || text == "" {
		return
	}
	t := tokenize(text)
	kept := p.names[:0]
	for _, n := range p.names {
		key := strings.Join(n, " ")
		if p.secondary[key] && nameAt(t, n) >= 0 {
			delete(p.secondary, key)
			continue
		}
		kept = append(kept, n)
	}
	p.names = kept
}

func appendUnique(xs []int, x int) []int {
	for _, y := range xs {
		if y == x {
			return xs
		}
	}
	return append(xs, x)
}

func hasName(names [][]string, n []string) bool {
	for _, m := range names {
		if strings.Join(m, " ") == strings.Join(n, " ") {
			return true
		}
	}
	return false
}

// paper returns the index of the paper a source is from, or -1.
func (x *paperIndex) paperOf(sources []Source, sourceIndex int) int {
	i := sourceIndex - 1
	if x == nil || i < 0 || i >= len(sources) {
		return -1
	}
	if p, ok := x.byDoc[sources[i].DocID]; ok {
		return p
	}
	return -1
}

// nameHit is a paper named in a text: its index, the token position of
// its first mention and the position just past that mention.
type nameHit struct {
	paper, pos, end int
}

// textTokens is a text cut into words, citation markers left out: the
// lower-cased form and the form as written.
type textTokens struct {
	lower, orig []string
}

func tokenize(s string) textTokens {
	s = citeMarkerRe.ReplaceAllString(s, " ")
	var t textTokens
	for _, w := range wordRe.FindAllString(s, -1) {
		t.orig = append(t.orig, w)
		t.lower = append(t.lower, strings.ToLower(w))
	}
	return t
}

// named lists the papers text names, ordered by first mention.
func (x *paperIndex) named(text string) []nameHit {
	if x == nil || len(x.papers) == 0 {
		return nil
	}
	t := tokenize(text)
	var hits []nameHit
	for i, p := range x.papers {
		pos, end := -1, -1
		for _, n := range p.names {
			if at := nameAt(t, n); at >= 0 && (pos < 0 || at < pos || (at == pos && at+len(n) > end)) {
				pos, end = at, at+len(n)
			}
		}
		if p.surname != "" {
			if at := surnameAt(t, p.surname, p.year); at >= 0 && (pos < 0 || at < pos) {
				pos, end = at, at+1
				if at+2 < len(t.lower) && t.lower[at+1] == "et" && t.lower[at+2] == "al" {
					end = at + 3
				}
			}
		}
		if pos >= 0 {
			hits = append(hits, nameHit{paper: i, pos: pos, end: end})
		}
	}
	sort.SliceStable(hits, func(a, b int) bool { return hits[a].pos < hits[b].pos })
	return hits
}

// namedSet is named as a set of paper indices.
func (x *paperIndex) namedSet(text string) map[int]bool {
	out := map[int]bool{}
	for _, h := range x.named(text) {
		out[h.paper] = true
	}
	return out
}

// nameAt is the first position of name in t. A one-word name must be
// capitalised as written ("Chord routes …", not "a chord of …"); longer
// names match in any case.
func nameAt(t textTokens, name []string) int {
	if len(name) != 1 {
		return indexTokens(t.lower, name)
	}
	for i, w := range t.lower {
		if w == name[0] {
			if r, _ := utf8.DecodeRuneInString(t.orig[i]); unicode.IsUpper(r) {
				return i
			}
		}
	}
	return -1
}

func indexTokens(hay, needle []string) int {
	if len(needle) == 0 || len(needle) > len(hay) {
		return -1
	}
outer:
	for i := 0; i+len(needle) <= len(hay); i++ {
		for j, w := range needle {
			if hay[i+j] != w {
				continue outer
			}
		}
		return i
	}
	return -1
}

// surnameAt finds a first author's surname: before "et al." in any case,
// or alone when capitalised and long enough not to be a common word. A year
// right after "et al." ("(2021)", ", 2021") that is not the paper's (year,
// when known) names another paper by the same author.
func surnameAt(t textTokens, surname, year string) int {
	low := strings.ToLower(surname)
	bare := utf8.RuneCountInString(surname) >= 4 && !commonNameWords[low] && !commonSurnames[low]
	for i, w := range t.lower {
		if w != low {
			continue
		}
		if i+2 < len(t.lower) && t.lower[i+1] == "et" && t.lower[i+2] == "al" {
			if year != "" && i+3 < len(t.lower) && isYear(t.lower[i+3]) && t.lower[i+3] != year {
				continue
			}
			return i
		}
		if bare && t.orig[i] == capitalise(surname) {
			return i
		}
	}
	return -1
}

func isYear(w string) bool {
	return len(w) == 4 && (strings.HasPrefix(w, "19") || strings.HasPrefix(w, "20")) && strings.Trim(w, "0123456789") == ""
}

// pubYear is the four-digit year a stored publication year starts with,
// or "".
func pubYear(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 4 && isYear(s[:4]) {
		return s[:4]
	}
	return ""
}

func capitalise(s string) string {
	r, size := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(r)) + s[size:]
}

// nameTokens is a name as lower-cased words.
func nameTokens(s string) []string { return tokenize(s).lower }

// usableName reports whether a token sequence can name a paper: not one
// very short or common word.
func usableName(tokens []string) bool {
	if len(tokens) == 0 {
		return false
	}
	if len(tokens) == 1 {
		w := tokens[0]
		return utf8.RuneCountInString(w) >= 3 && !commonNameWords[w]
	}
	// Several words: at least one must be more than a function word.
	for _, w := range tokens {
		if utf8.RuneCountInString(w) >= 3 && !commonNameWords[w] {
			return true
		}
	}
	return false
}

type shortName struct {
	tokens []string
	// primary marks the name before a title's colon or dash, which is
	// what the paper is called; acronyms inside a title are secondary.
	primary bool
}

// titleShortNames are the names a paper goes by besides its full title: the
// part before a colon or dash when it is one to three words ("Spanner:
// Google's Globally Distributed Database"), an acronym in parentheses ("…
// Merge-Tree (LSM-Tree)"), and the title's acronyms and camel-case words
// ("MapReduce", "BERT", "GPT-3"). Common words and generic acronyms are
// left out.
func titleShortNames(title string) []shortName {
	var out []shortName
	add := func(raw string, primary bool) {
		tokens := nameTokens(raw)
		if !usableName(tokens) {
			return
		}
		for _, n := range out {
			if strings.Join(n.tokens, " ") == strings.Join(tokens, " ") {
				return
			}
		}
		out = append(out, shortName{tokens, primary})
	}
	for _, sep := range []string{":", " — ", " – ", " - "} {
		if i := strings.Index(title, sep); i > 0 {
			prefix := strings.TrimSpace(title[:i])
			if n := len(strings.Fields(prefix)); n >= 1 && n <= 3 && utf8.RuneCountInString(prefix) <= 30 {
				add(prefix, true)
			}
			break
		}
	}
	for rest := title; ; {
		i := strings.IndexByte(rest, '(')
		if i < 0 {
			break
		}
		j := strings.IndexByte(rest[i:], ')')
		if j < 0 {
			break
		}
		inner := strings.TrimSpace(rest[i+1 : i+j])
		if n := len(strings.Fields(inner)); n >= 1 && n <= 2 && hasUpper(inner) {
			add(inner, false)
		}
		rest = rest[i+j:]
	}
	if shouting(title) {
		// In a title set in capitals every word looks like an acronym.
		return out
	}
	for _, w := range strings.FieldsFunc(title, func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune(`:;,.()[]"'!?/`, r)
	}) {
		if distinctiveToken(w) {
			add(w, false)
		}
	}
	return out
}

// shouting reports whether a title is set in capitals: most of its words
// of four letters or more are all upper case.
func shouting(title string) bool {
	long, upper := 0, 0
	for _, w := range wordRe.FindAllString(title, -1) {
		if utf8.RuneCountInString(w) < 4 {
			continue
		}
		long++
		if strings.ToUpper(w) == w && strings.ToLower(w) != w {
			upper++
		}
	}
	return long >= 3 && 2*upper > long
}

func hasUpper(s string) bool {
	for _, r := range s {
		if unicode.IsUpper(r) {
			return true
		}
	}
	return false
}

// distinctiveToken reports whether a title word is an acronym or a
// camel-case name: two or more capitals ("BERT", "LSM-Tree", "ZooKeeper")
// or a capital after a lower-case letter ("MapReduce", "iPhone"), within
// one part of a hyphenated word: a title-case compound ("Low-Cost",
// "Device-as-Memory") is ordinary words.
func distinctiveToken(w string) bool {
	if utf8.RuneCountInString(w) < 3 {
		return false
	}
	for _, part := range strings.Split(w, "-") {
		upper, inner := 0, false
		prevLower := false
		for _, r := range part {
			if unicode.IsUpper(r) {
				upper++
				if prevLower {
					inner = true
				}
			}
			prevLower = unicode.IsLower(r)
		}
		if upper >= 2 || inner {
			return true
		}
	}
	return false
}

// leadAuthorSurname is the surname of the first name in an author list:
// "Ada Lovelace, Charles Babbage", "Ada Lovelace and Charles Babbage" and
// "Lovelace, A.; Babbage, C." all give "Lovelace". It is "" when too short.
func leadAuthorSurname(authors string) string {
	first := strings.Join(strings.Fields(authors), " ")
	if i := strings.Index(first, ";"); i > 0 {
		first = first[:i]
	}
	if i := strings.Index(first, " and "); i > 0 {
		first = first[:i]
	}
	if i := strings.Index(first, ", "); i > 0 {
		head := first[:i]
		if !strings.Contains(head, " ") {
			// "Lovelace, A." or "Lovelace, Ada, …": the surname comes first.
			return cleanSurname(head)
		}
		first = head
	}
	words := strings.Fields(first)
	if len(words) == 0 {
		return ""
	}
	last := words[len(words)-1]
	if len(words) > 1 && isInitials(last) {
		// "Lovelace A.": initials after the surname.
		return cleanSurname(words[0])
	}
	return cleanSurname(last)
}

func isInitials(w string) bool {
	w = strings.ReplaceAll(strings.ReplaceAll(w, ".", ""), "-", "")
	return w != "" && utf8.RuneCountInString(w) <= 3 && strings.ToUpper(w) == w
}

func cleanSurname(s string) string {
	s = strings.Trim(s, ".,;()[]{}\"'")
	if utf8.RuneCountInString(s) < 2 || !unicode.IsLetter([]rune(s)[0]) {
		return ""
	}
	return s
}

// commonNameWords are words and generic acronyms that never name a paper on
// their own.
var commonNameWords = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(`
		the a an and or of on in for to with from by at as via towards toward
		beyond revisiting rethinking understanding introduction survey overview
		case study studies analysis approach approaches method methods system
		systems model models learning towards new novel efficient fast scalable
		paper work more less what why how when where which who using use based
		part one two three first second deep large small data network networks
		ai ml llm llms nlp cnn cnns dnn dnns rnn rnns gnn gnns gan gans svm knn
		pca gpu gpus cpu cpus tpu api apis sql nosql rag iot http https tcp udp
		ip dns pdf url xml json ram ssd ssds hdd os vm vms rl ieee acm arxiv
		ii iii iv vi vii viii ix xi xii usa eu uk
		long short black white green brown young king wood hill rose may will
		bell ward price cook hall park
	`) {
		m[w] = true
	}
	return m
}()

// commonSurnames are surnames shared by so many authors that, without "et
// al.", they do not name one paper.
var commonSurnames = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(`
		chen wang zhang wu zhao zhou yang huang xu sun zhu hu guo lin he gao
		smith jones brown johnson williams miller davis wilson taylor anderson
		kim park choi kumar singh sharma gupta patel nguyen tran garcia
		martinez lopez rodriguez muller schmidt
	`) {
		m[w] = true
	}
	return m
}()

// attributionVerbs, after the quoted paper's name, present what follows as
// that paper's statement or its own relation to the other paper.
var attributionVerbs = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(`
		notes note noted reports report reported cites cite cited describes
		describe described mentions mention mentioned says say said states
		state stated argues argue argued claims claim claimed finds find found
		observes observe observed shows show showed surveys survey surveyed
		compares compare compared reviews review reviewed lists list listed
		discusses discuss discussed points point writes write wrote credits
		credit credited attributes attribute attributed contrasts contrast
		contrasted criticises criticizes criticise criticize extends extend
		extended builds build built improves improve improved adopts adopt
		adopted uses use used applies apply applied evaluates evaluate
		evaluated outperforms outperform outperformed replaces replace
		replaced
	`) {
		m[w] = true
	}
	return m
}()

// passiveReportVerbs, as past participles after an uncovered paper ("A is
// described as …", "A is listed in B's bibliography"), present what follows
// as someone's account of that paper, the citation saying whose.
var passiveReportVerbs = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(`
		described identified listed cited mentioned characterized characterised
		presented referred reported credited named classified categorized
		categorised grouped discussed surveyed reviewed noted catalogued
		cataloged counted included introduced summarized summarised
	`) {
		m[w] = true
	}
	return m
}()

var passiveAux = map[string]bool{"is": true, "are": true, "was": true, "were": true, "been": true, "being": true}

// reportedPassive reports whether an uncovered paper's mention is followed
// by a passive reporting verb: "A is described as …", "A was also listed
// in …", "A has been identified as …". Such a sentence says what is said of
// A, not what A's own text shows.
func reportedPassive(t textTokens, hits []nameHit, uncovered map[int]bool) bool {
	for _, h := range hits {
		if !uncovered[h.paper] || h.end <= 0 {
			continue
		}
		k := h.end
		if k < len(t.lower) && (t.lower[k] == "has" || t.lower[k] == "have") {
			k++
		}
		if k >= len(t.lower) || !passiveAux[t.lower[k]] {
			continue
		}
		k++
		// One adverb may sit between ("is also listed", "is often cited").
		for skip := 0; skip < 2 && k < len(t.lower); skip++ {
			if passiveReportVerbs[t.lower[k]] {
				return true
			}
			k++
		}
	}
	return false
}

// attributesTo reports whether text presents what it says about the
// uncovered papers as the statement of one of the quoted papers: "B notes
// that A …", "according to B, A …", B as the subject of the sentence with
// A after it ("B extends A"), or A in a reporting passive ("A is described
// in B as …", "A is listed as …", the citation naming who lists it). "B and
// A both …" is not attributed.
func attributesTo(text string, hits []nameHit, quoted, uncovered map[int]bool) bool {
	t := tokenize(text)
	if reportedPassive(t, hits, uncovered) {
		return true
	}
	firstUncovered := -1
	for _, h := range hits {
		if uncovered[h.paper] && (firstUncovered < 0 || h.pos < firstUncovered) {
			firstUncovered = h.pos
		}
	}
	for _, h := range hits {
		if !quoted[h.paper] {
			continue
		}
		// "according to B" anywhere.
		if h.pos >= 2 && t.lower[h.pos-2] == "according" && t.lower[h.pos-1] == "to" {
			return true
		}
		// "B notes / reports / …", the verb within a few words after B's
		// name and not after a conjunction ("B and A both use …" credits A
		// too).
		from := h.pos
		if h.end > from {
			from = h.end - 1
		}
		for k := from + 1; k < len(t.lower) && k <= from+4; k++ {
			if w := t.lower[k]; w == "and" || w == "or" || w == "both" {
				break
			}
			if attributionVerbs[t.lower[k]] {
				return true
			}
		}
		// B named first, not joined to A by a bare "and"/"or".
		if firstUncovered >= 0 && h.pos < firstUncovered {
			// The words after B's name: a title's own "and" joins nothing.
			after := h.pos + 1
			if h.end > after && h.end <= firstUncovered {
				after = h.end
			}
			between := t.lower[after:firstUncovered]
			joined := false
			for _, w := range between {
				if w == "and" || w == "or" || w == "both" {
					joined = true
				}
			}
			if !joined || len(between) > 6 {
				return true
			}
		}
	}
	return false
}

// bibliographicWords are the words a sentence stating only bibliographic
// facts uses besides names, numbers and function words.
var bibliographicWords = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(`
		published publishes publish publication publications appeared
		appears appear authored author
		authors coauthored written wrote write titled entitled title
		proceedings conference journal workshop symposium venue year edition
		volume issue pages cited cites cite citing lists listed list
		reference references referenced bibliography preprint arxiv doi paper
		papers work works article articles presented earlier later same team
		entry entries is are was were be been its it their this that these
		those there in at by of a an as to on and or the also both which
		with from under named called another other library retrieved your
		one
	`) {
		m[w] = true
	}
	return m
}()

// isBibliographicClaim reports whether a sentence states only bibliographic
// facts (who wrote a paper, its title, venue or year, that one paper cites
// another): after paper names, capitalised words (authors, venues), numbers
// and bibliographic words, nothing is left.
func isBibliographicClaim(x *paperIndex, text string) bool {
	t := tokenize(text)
	covered := make([]bool, len(t.lower))
	if x != nil {
		for _, p := range x.papers {
			for _, n := range p.names {
				for i := 0; i+len(n) <= len(t.lower); i++ {
					if indexTokens(t.lower[i:i+len(n)], n) == 0 {
						for j := i; j < i+len(n); j++ {
							covered[j] = true
						}
					}
				}
			}
		}
	}
	for i, w := range t.orig {
		if covered[i] || bibliographicWords[t.lower[i]] {
			continue
		}
		r, _ := utf8.DecodeRuneInString(w)
		if unicode.IsUpper(r) || unicode.IsDigit(r) {
			continue
		}
		if w == "et" || w == "al" || w == "s" {
			continue
		}
		return false
	}
	return true
}

// claimProvenance fills in which papers claim c names and is about, which
// its quotes come from, and its provenance issue; a violation is sent with
// the own passages of the papers it is about.
func claimProvenance(c *attributionClaim, in *claimInput, x *paperIndex, part AnswerPart, sources []Source, lines []answerLine, blocks []answerBlock, segs []segPos, k int) {
	c.own = x.namedSet(c.text)
	c.subject = c.own
	if len(c.subject) == 0 {
		// A passage that names a work by its authors or year ("Lovelace
		// and Babbage (2021) …") is about that work, not about the paper of
		// the sentence before it; only its lead-in still frames it.
		c.subject = inheritedSubject(x, lines, blocks, c.block, segs, k-len(c.span), !namesOtherWork(c.text, false))
	}
	c.quoted = map[int]bool{}
	c.citePapers = map[int]int{}
	refs := make([]AnswerReference, 0, len(c.cites))
	for _, n := range c.cites {
		ref := part.References[n]
		refs = append(refs, ref)
		if p := x.paperOf(sources, ref.SourceIndex); p >= 0 {
			c.quoted[p] = true
			c.citePapers[n] = p
		}
	}
	c.roles = rolesOf(refs, sources)
	c.leadIn = in.LeadIn
	c.roles.otherWork = x.presentsOtherWork(c.leadIn, c.text, c.quoted)
	c.allReferences = c.roles.allReferences
	c.prov, c.uncovered = provenanceIssue(x, c.text, c.subject, c.quoted, c.roles)
	if c.prov == "" {
		return
	}
	in.Provenance = provenanceDescription(x, c)
	about := c.uncovered
	if c.prov == provenanceBibliography && len(about) == 0 {
		for p := range c.subject {
			about = append(about, p)
		}
		sort.Ints(about)
	}
	if len(about) > 2 {
		about = about[:2]
	}
	for _, p := range about {
		taken := 0
		for si, s := range sources {
			if taken == maxOwnPassagesPerPaper {
				break
			}
			if x.byDoc[s.DocID] != p || s.Role == roleReferences || s.Role == roleRelatedWork || strings.TrimSpace(s.Text) == "" {
				continue
			}
			in.OwnText = append(in.OwnText, ownPassage{N: len(c.candidates), Paper: paperID(p), Text: truncateRunes(s.Text, maxOwnPassageRunes)})
			c.candidates = append(c.candidates, si)
			taken++
		}
	}
}

// quoteRoles is what a claim's quotes are, by passage role, for
// provenanceIssue.
type quoteRoles struct {
	// allReferences: every quote is a bibliography entry.
	allReferences bool
	// allOtherWork: every quote is from a related-work, bibliography or
	// front-matter passage, where a paper describes or lists other work.
	allOtherWork bool
	// otherWork: the claim or its lead-in presents a work the index does
	// not know by name (an author "et al." or a year, see namesOtherWork).
	otherWork bool
}

// rolesOf is quoteRoles for refs (otherWork left unset). A quote whose
// source is unknown counts as body text.
func rolesOf(refs []AnswerReference, sources []Source) quoteRoles {
	r := quoteRoles{allReferences: len(refs) > 0, allOtherWork: len(refs) > 0}
	for _, ref := range refs {
		role := ""
		if i := ref.SourceIndex - 1; i >= 0 && i < len(sources) {
			role = sources[i].Role
		}
		if role != roleReferences {
			r.allReferences = false
		}
		if role != roleReferences && role != roleRelatedWork && role != roleFrontMatter {
			r.allOtherWork = false
		}
	}
	return r
}

var (
	anyYearRe   = regexp.MustCompile(`\b(19|20)\d\d\b`)
	citedYearRe = regexp.MustCompile(`[(,]\s*(19|20)\d\d\b`)
)

// namesOtherWork reports whether text refers to a work the way an answer
// names a paper: by its authors ("Smith et al.") or its year ("(2024)",
// "Smith, 2024"; any year when anyYear, as in a lead-in).
func namesOtherWork(text string, anyYear bool) bool {
	t := tokenize(text)
	for i := 0; i+1 < len(t.lower); i++ {
		if t.lower[i] == "et" && t.lower[i+1] == "al" {
			return true
		}
	}
	text = citeMarkerRe.ReplaceAllString(text, " ")
	if anyYear {
		return anyYearRe.MatchString(text)
	}
	return citedYearRe.MatchString(text)
}

// presentsOtherWork reports whether a claim (text, under leadIn) presents
// a work by its authors or year that is none of the quoted papers. It is
// false when a quoted paper's first author is unknown, since "Smith et al."
// may then be that paper.
func (x *paperIndex) presentsOtherWork(leadIn, text string, quoted map[int]bool) bool {
	if !x.authorsKnown(quoted) {
		return false
	}
	return (namesOtherWork(leadIn, true) && !x.namesAuthorOf(leadIn, quoted)) ||
		(namesOtherWork(text, false) && !x.namesAuthorOf(text, quoted))
}

// authorsKnown reports whether every one of the papers has a known first
// author: without one, "Smith et al." may be the paper itself.
func (x *paperIndex) authorsKnown(papers map[int]bool) bool {
	if x == nil || len(papers) == 0 {
		return false
	}
	for p := range papers {
		if x.papers[p].leadAuthor == "" {
			return false
		}
	}
	return true
}

// namesAuthorOf reports whether text names the first author of one of the
// papers, even by a surname that two papers share: "Smith et al. (2024)"
// over Smith's own related work is that paper, not another work.
func (x *paperIndex) namesAuthorOf(text string, papers map[int]bool) bool {
	if x == nil || len(papers) == 0 {
		return false
	}
	t := tokenize(text)
	for p := range papers {
		if a := x.papers[p].leadAuthor; a != "" {
			for _, w := range t.lower {
				if w == a {
					return true
				}
			}
		}
	}
	return false
}

// provenanceIssue decides a claim's provenance: "bibliography" when it
// cites only bibliography entries for more than bibliographic facts,
// "other_paper" when it is about a paper none of its quotes come from and
// does not attribute the statement to a quoted paper, "other_work" when it
// presents a work the index does not know (by author or year) through
// nothing but another paper's related work, bibliography or front matter,
// without presenting it as that paper's account; "" otherwise. subject is
// used when text names no paper itself.
func provenanceIssue(x *paperIndex, text string, subject, quoted map[int]bool, roles quoteRoles) (string, []int) {
	hits := x.named(text)
	if len(hits) > 0 {
		subject = map[int]bool{}
		for _, h := range hits {
			subject[h.paper] = true
		}
	}
	var uncovered []int
	uncoveredSet := map[int]bool{}
	covered := false
	for p := range subject {
		if quoted[p] {
			covered = true
			continue
		}
		uncovered = append(uncovered, p)
		uncoveredSet[p] = true
	}
	sort.Ints(uncovered)
	if roles.allReferences {
		if isBibliographicClaim(x, text) {
			return "", nil
		}
		return provenanceBibliography, uncovered
	}
	if len(uncovered) > 0 && !attributesTo(text, hits, quoted, uncoveredSet) {
		return provenanceOtherPaper, uncovered
	}
	if roles.allOtherWork && roles.otherWork && !covered && len(uncovered) == 0 && !attributesTo(text, hits, quoted, uncoveredSet) {
		return provenanceOtherWork, nil
	}
	return "", nil
}

// inheritedSubject is the paper a passage that names none is about: the
// one its lead-in names, else (when beyondLeadIn) the nearest earlier
// sentence of its block (and of the list items it sits in) that names one,
// else the lead-in paragraph framing it, else the nearest heading that
// names one.
func inheritedSubject(x *paperIndex, lines []answerLine, blocks []answerBlock, bi int, segs []segPos, before int, beyondLeadIn bool) map[int]bool {
	b := blocks[bi]
	for j := bi; j >= 0; j = blocks[j].parent {
		if blocks[j].leadIn != "" {
			if s := x.namedSet(blocks[j].leadIn); len(s) > 0 {
				return s
			}
			break
		}
	}
	if !beyondLeadIn {
		return nil
	}
	for j := before; j >= 0 && j < len(segs); j-- {
		if s := x.namedSet(segText(lines, segs[j])); len(s) > 0 {
			return s
		}
	}
	for j := b.parent; j >= 0; j = blocks[j].parent {
		for _, p := range blockSegs(lines, blocks[j]) {
			if s := x.namedSet(segText(lines, p)); len(s) > 0 {
				return s
			}
		}
	}
	if b.frame >= 0 {
		if s := x.namedSet(blocks[b.frame].leadIn); len(s) > 0 {
			return s
		}
	}
	for i := len(b.headings) - 1; i >= 0; i-- {
		if s := x.namedSet(b.headings[i]); len(s) > 0 {
			return s
		}
	}
	return nil
}

// provenanceDescription is the issue as the checkers read it.
func provenanceDescription(x *paperIndex, c *attributionClaim) string {
	titles := func(ps []int) string {
		var out []string
		for _, p := range ps {
			out = append(out, fmt.Sprintf("%s (%s)", paperID(p), truncateRunes(x.papers[p].title, 120)))
		}
		return strings.Join(out, ", ")
	}
	var quoted []int
	for p := range c.quoted {
		quoted = append(quoted, p)
	}
	sort.Ints(quoted)
	if c.prov == provenanceBibliography {
		return "The claim cites only bibliography entries, which back who wrote what, where and when, nothing else."
	}
	if c.prov == provenanceOtherWork {
		return fmt.Sprintf("The claim presents another work, but its quotes come only from what %s says of other work (its related work, bibliography or front matter); they back only a sentence that gives it as that paper's account.", titles(quoted))
	}
	return fmt.Sprintf("The claim is about %s, but its quotes come only from %s.", titles(c.uncovered), titles(quoted))
}

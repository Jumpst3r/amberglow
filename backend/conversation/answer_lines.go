package conversation

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The post-generation check (attribution.go) judges an answer part by the
// sentences and list items it is made of, and removes or rewrites some of
// them. answerLines is a part's markdown cut into those
// units in a way that puts it back together unchanged: every line keeps its
// indentation and list or quote marker, and every sentence the whitespace
// after it.

// answerLine is one line of a part's markdown.
type answerLine struct {
	// prefix is the indentation and any list or blockquote marker, kept as
	// it is when the line's sentences change.
	prefix string
	// segs are the line's sentences; a table row is one segment.
	segs []answerSeg
	// raw is the whole line, without its terminator, for a line that is
	// never changed (fenced code, a heading, a blank line).
	raw   string
	fixed bool
	// table marks a table row: it may be removed whole, never rewritten.
	table bool
	// bullet marks a list item; indent is its marker's column.
	bullet bool
	indent int
	// heading is the level (1–6) of an ATX heading outside fenced code.
	heading int
	// nl is the line terminator ("\n", or "" for the last line).
	nl string
}

// answerSeg is one sentence of a line and the whitespace after it.
type answerSeg struct {
	text, trail string
	drop        bool
	// leadIn marks a bold phrase opening the line ("**Batching.**",
	// "**Write path:**"), cut off as a segment of its own.
	leadIn bool
}

var listMarkerRe = regexp.MustCompile(`^(\s*)([-*+]|\d{1,3}[.)])\s+`)
var quoteMarkerRe = regexp.MustCompile(`^\s*(>\s*)+`)

// splitAnswerLines cuts markdown into lines and sentences. Concatenating
// renderAnswerLines of the result reproduces the input when nothing was
// changed (up to trailing spaces on lines).
func splitAnswerLines(md string) []answerLine {
	var out []answerLine
	inFence := false
	rest := md
	for len(rest) > 0 || out == nil {
		line, nl := rest, ""
		if i := strings.IndexByte(rest, '\n'); i >= 0 {
			line, nl = rest[:i], "\n"
			rest = rest[i+1:]
		} else {
			rest = ""
		}
		out = append(out, parseAnswerLine(line, nl, &inFence))
		if rest == "" {
			break
		}
	}
	return out
}

func parseAnswerLine(line, nl string, inFence *bool) answerLine {
	trimmed := strings.TrimSpace(line)
	l := answerLine{raw: line, nl: nl}
	if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
		*inFence = !*inFence
		l.fixed = true
		return l
	}
	if *inFence || trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "$$") {
		l.fixed = true
		if !*inFence {
			l.heading = atxHeadingLevel(line)
		}
		return l
	}
	if strings.HasPrefix(trimmed, "|") {
		lead := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
		l.prefix, l.table = lead, true
		l.segs = []answerSeg{{text: strings.TrimLeft(line, " \t")}}
		return l
	}
	body := line
	if m := quoteMarkerRe.FindString(body); m != "" {
		l.prefix += m
		body = body[len(m):]
	}
	if m := listMarkerRe.FindStringSubmatch(body); m != nil {
		l.bullet = true
		l.indent = len(m[1])
		l.prefix += m[0]
		body = body[len(m[0]):]
	} else if lead := body[:len(body)-len(strings.TrimLeft(body, " \t"))]; lead != "" {
		l.prefix += lead
		body = body[len(lead):]
	}
	l.segs = splitLeadIn(splitSentences(body))
	if len(l.segs) == 0 {
		l.fixed = true
	}
	return l
}

// splitSentences cuts one line of prose into sentences. A sentence ends at
// ".", "!" or "?" followed by whitespace and something that does not
// continue it (a lower-case word, an abbreviation's next word). Citation
// markers written after the full stop ("… holds. {cite:0} Next …") stay with
// the sentence before them.
func splitSentences(s string) []answerSeg {
	var segs []answerSeg
	start := 0
	i := 0
	for i < len(s) {
		c := s[i]
		if c != '.' && c != '!' && c != '?' {
			i++
			continue
		}
		j := i + 1
		for j < len(s) && strings.IndexByte(`)]"'*_`, s[j]) >= 0 {
			j++
		}
		// Markers after the stop belong to this sentence.
		for {
			k := skipSpaces(s, j)
			if !strings.HasPrefix(s[k:], "{cite:") {
				break
			}
			e := strings.IndexByte(s[k:], '}')
			if e < 0 {
				break
			}
			j = k + e + 1
		}
		if j >= len(s) {
			break
		}
		next := skipSpaces(s, j)
		if next == j || next >= len(s) || c == '.' && abbreviationBefore(s, i) || startsLower(s[next:]) {
			i = j
			continue
		}
		segs = append(segs, answerSeg{text: s[start:j], trail: s[j:next]})
		start, i = next, next
	}
	if start < len(s) {
		text := strings.TrimRight(s[start:], " \t")
		if text != "" {
			segs = append(segs, answerSeg{text: text, trail: s[start+len(text):]})
		}
	}
	return segs
}

// splitLeadIn cuts a bold lead-in off the line's first sentence and marks
// it: "**Write path:** Entries are batched." becomes "**Write path:**" and
// "Entries are batched.". A bold phrase that is the sentence's subject
// ("**Raft** elects a leader") is no lead-in.
func splitLeadIn(segs []answerSeg) []answerSeg {
	if len(segs) == 0 {
		return segs
	}
	first := segs[0]
	n := leadInLength(first.text)
	if n == 0 {
		return segs
	}
	rest := strings.TrimLeft(first.text[n:], " \t")
	if rest == "" {
		segs[0].leadIn = true
		return segs
	}
	lead := answerSeg{text: first.text[:n], trail: first.text[n : len(first.text)-len(rest)], leadIn: true}
	first.text = rest
	return append([]answerSeg{lead, first}, segs[1:]...)
}

// leadInLength is the length of the bold lead-in s opens with, its colon or
// dash included, or 0 when it opens with none. A lead-in is a bold phrase
// that is the whole sentence, ends in a stop or colon, or is followed by a
// colon or dash; one that cites is a claim, not a lead-in.
func leadInLength(s string) int {
	if len(s) < 5 || (s[:2] != "**" && s[:2] != "__") {
		return 0
	}
	close := strings.Index(s[2:], s[:2])
	if close <= 0 {
		return 0
	}
	inner := strings.TrimSpace(s[2 : 2+close])
	if inner == "" || strings.Contains(inner, "{cite:") {
		return 0
	}
	end := 2 + close + 2
	rest := s[end:]
	after := strings.TrimLeft(rest, " \t")
	switch {
	case after == "":
		return len(s)
	case strings.HasPrefix(rest, ":"):
		return end + 1
	case strings.HasPrefix(after, "—"), strings.HasPrefix(after, "–"):
		return len(s) - len(after) + len("—")
	case strings.HasPrefix(after, "- ") && rest != after:
		return len(s) - len(after) + 1
	case strings.ContainsAny(inner[len(inner)-1:], ".:!?") && rest != after:
		return end
	}
	return 0
}

func skipSpaces(s string, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	return i
}

func startsLower(s string) bool {
	r, _ := utf8.DecodeRuneInString(s)
	return unicode.IsLower(r)
}

// abbreviations that end in a full stop without ending the sentence.
var sentenceAbbreviations = map[string]bool{
	"al": true, "e.g": true, "i.e": true, "vs": true, "cf": true, "fig": true,
	"figs": true, "eq": true, "eqs": true, "sec": true, "no": true, "ref": true,
	"refs": true, "approx": true, "resp": true, "etc": true, "dr": true, "prof": true,
}

// abbreviationBefore reports whether the full stop at s[dot] ends a known
// abbreviation or a single initial ("J. Smith").
func abbreviationBefore(s string, dot int) bool {
	start := dot
	for start > 0 {
		r, size := utf8.DecodeLastRuneInString(s[:start])
		if !unicode.IsLetter(r) && r != '.' {
			break
		}
		start -= size
	}
	word := strings.ToLower(s[start:dot])
	if sentenceAbbreviations[word] {
		return true
	}
	return utf8.RuneCountInString(word) == 1 && unicode.IsUpper([]rune(s[start:dot])[0])
}

// renderAnswerLines puts lines back together, leaving out dropped sentences
// and any line that lost all of its sentences.
func renderAnswerLines(lines []answerLine) string {
	var b strings.Builder
	for _, l := range lines {
		if l.fixed {
			b.WriteString(l.raw)
			b.WriteString(l.nl)
			continue
		}
		var body strings.Builder
		for _, s := range l.segs {
			if !s.drop {
				body.WriteString(s.text)
				body.WriteString(s.trail)
			}
		}
		text := strings.TrimRight(body.String(), " \t")
		if text == "" {
			continue
		}
		b.WriteString(l.prefix)
		b.WriteString(text)
		b.WriteString(l.nl)
	}
	return tidyMarkdown(b.String())
}

var extraBlankLinesRe = regexp.MustCompile(`\n{3,}`)

// tidyMarkdown collapses the runs of blank lines removed lines leave behind.
func tidyMarkdown(md string) string {
	return strings.TrimSpace(extraBlankLinesRe.ReplaceAllString(md, "\n\n"))
}

// citedIndices returns the part-local reference indices s cites, in order,
// keeping only those below refCount.
func citedIndices(s string, refCount int) []int {
	var out []int
	for _, m := range citeMarkerRe.FindAllStringSubmatch(s, -1) {
		if n, err := strconv.Atoi(m[1]); err == nil && n >= 0 && n < refCount {
			out = append(out, n)
		}
	}
	return out
}

// pruneUnusedReferences drops the references no marker in the part's
// markdown points at any more, and renumbers the markers.
func pruneUnusedReferences(part *AnswerPart) {
	used := make([]bool, len(part.References))
	for _, n := range citedIndices(part.Markdown, len(part.References)) {
		used[n] = true
	}
	indexMap := make([]int, len(part.References))
	kept := make([]AnswerReference, 0, len(part.References))
	for i, ref := range part.References {
		if !used[i] {
			indexMap[i] = -1
			continue
		}
		indexMap[i] = len(kept)
		kept = append(kept, ref)
	}
	if len(kept) == len(part.References) {
		return
	}
	part.Markdown = remapCiteMarkers(part.Markdown, indexMap)
	part.References = kept
}

// cloneAnswer is a deep copy, so a check can edit an answer and still fall
// back to the original.
func cloneAnswer(a *CitedAnswer) *CitedAnswer {
	if a == nil {
		return nil
	}
	out := &CitedAnswer{TLDR: a.TLDR, Parts: make([]AnswerPart, len(a.Parts)), NotStated: a.NotStated, uncitedDropped: a.uncitedDropped}
	for i, p := range a.Parts {
		out.Parts[i] = AnswerPart{Markdown: p.Markdown, References: append([]AnswerReference(nil), p.References...), Figures: append([]int(nil), p.Figures...)}
	}
	return out
}

// sourcePaperTitle is the title a check shows for the paper a source is from.
func sourcePaperTitle(s Source) string {
	if t := strings.TrimSpace(s.Description); t != "" {
		return t
	}
	return s.FileName
}

// answerBlock is a paragraph, a list item (its marker line and the lines
// continuing it) or a table row of a part, and what frames it: the headings
// above it and the bold lead-ins it falls under.
type answerBlock struct {
	start, end int // lines[start:end]
	bullet     bool
	table      bool
	// indent is the list marker's column, or a paragraph's indentation.
	indent int
	// leadIn is the plain text of the bold phrase opening the block ("" for
	// none); its segment is the first of lines[start].
	leadIn string
	// pseudo marks a paragraph that is only a lead-in ("**Batching.**" on a
	// line of its own): it frames the blocks after it, up to the next
	// heading or paragraph like it, as a heading would.
	pseudo bool
	// parent is the list item an indented block sits in, frame the pseudo
	// heading it falls under (-1 for none).
	parent, frame int
	// section numbers the heading the block sits under; headings is the
	// text of that heading and the ones above it, outermost first.
	section  int
	headings []string
}

// layoutBlocks groups a part's lines into blocks.
func layoutBlocks(lines []answerLine) []answerBlock {
	var blocks []answerBlock
	var stack []string // heading text by level-1
	section, frame := 0, -1
	open := -1
	closeBlock := func() {
		if open < 0 {
			return
		}
		b := &blocks[open]
		if b.leadIn != "" && !b.bullet && !b.table && b.end == b.start+1 && len(lines[b.start].segs) == 1 {
			b.pseudo = true
			b.frame = -1
			frame = open
		}
		open = -1
	}
	startBlock := func(i int, l answerLine) {
		b := answerBlock{start: i, end: i + 1, bullet: l.bullet, table: l.table, parent: -1, frame: frame, section: section}
		b.headings = append([]string(nil), stack...)
		if l.bullet {
			b.indent = l.indent
		} else {
			b.indent = len(l.prefix) - len(strings.TrimLeft(l.prefix, " \t"))
		}
		if !l.table && len(l.segs) > 0 && l.segs[0].leadIn {
			b.leadIn = plainLeadIn(l.segs[0].text)
		}
		if b.indent > 0 {
			for j := len(blocks) - 1; j >= 0 && blocks[j].section == section; j-- {
				if !blocks[j].bullet {
					if blocks[j].indent == 0 {
						break
					}
					continue
				}
				if blocks[j].indent < b.indent {
					b.parent = j
					break
				}
			}
		}
		blocks = append(blocks, b)
		open = len(blocks) - 1
	}
	for i, l := range lines {
		switch {
		case l.fixed:
			closeBlock()
			if l.heading > 0 {
				text := strings.TrimSpace(strings.TrimRight(strings.TrimLeft(strings.TrimSpace(l.raw), "#"), "#"))
				for len(stack) < l.heading-1 {
					stack = append(stack, "")
				}
				stack = append(stack[:l.heading-1], text)
				section++
				frame = -1
			}
		case l.table || l.bullet:
			closeBlock()
			startBlock(i, l)
			if l.table {
				closeBlock()
			}
		case open >= 0 && (!blocks[open].bullet || l.prefix != ""):
			blocks[open].end = i + 1
		default:
			closeBlock()
			startBlock(i, l)
		}
	}
	closeBlock()
	return blocks
}

// plainLeadIn is a lead-in segment without its bold markers and trailing
// colon or dash.
func plainLeadIn(s string) string {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "**", ""), "__", "")
	return strings.TrimSpace(strings.TrimRight(strings.TrimSpace(s), ":—–-"))
}

package rag

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// Chunk sizes, in runes. Adjacent paragraphs sharing heading and page merge
// until they reach chunkMinSize; chunkMaxSize bounds merging and is the split
// target in splitOversized. Chunks shorter than chunkDropFloor after merging
// are dropped as caption, footnote or header residue; the floor sits well
// below chunkMinSize so a short paragraph with no neighbour is kept.
const (
	chunkMinSize   = 800
	chunkMaxSize   = 2000
	chunkDropFloor = 80
)

// fragmentRescueSize is the size below which a chunk in progress (or the
// incoming item) may merge across a StreamBarrier. Such a chunk can only be
// highlighted paragraph by paragraph (citation quotes stay within one, so
// that still works), but a tiny isolated fragment, such as prose between
// display equations, costs more retrieval quality than that is worth.
const fragmentRescueSize = 300

// Chunk holds a piece of text produced by the chunker.
type Chunk struct {
	Text    string
	Page    int
	Heading string
}

// RecursiveChunk merges short consecutive DocItems that share both Heading and
// Page (separator: "\n\n") until the merged text reaches chunkMinSize, then
// emits one Chunk per merged group. DocItems that already exceed chunkMaxSize
// are split through splitOversized with sentence-level overlap.
//
// DocItems under a "References" or "Bibliography" heading are dropped:
// citation lists dilute the index with low-signal author/title strings.
func RecursiveChunk(items []DocItem) []Chunk {
	body := dropReferences(items)

	merged := mergeAdjacent(body)
	var chunks []Chunk
	for _, it := range merged {
		text := strings.TrimSpace(it.Text)
		text = stripLeadingFigureLabels(text)
		if text == "" {
			continue
		}
		if utf8.RuneCountInString(text) < chunkDropFloor {
			continue
		}
		if utf8.RuneCountInString(text) <= chunkMaxSize {
			if isCaptionLikeChunk(text) {
				continue
			}
			chunks = append(chunks, Chunk{
				Text:    text,
				Page:    it.Page,
				Heading: it.Heading,
			})
			continue
		}
		for _, piece := range splitOversized(text, chunkMaxSize) {
			piece = stripLeadingFigureLabels(piece)
			// Splitting can leave short trailing fragments, so the floor
			// and caption filter apply again.
			if utf8.RuneCountInString(piece) < chunkDropFloor {
				continue
			}
			if isCaptionLikeChunk(piece) {
				continue
			}
			chunks = append(chunks, Chunk{
				Text:    piece,
				Page:    it.Page,
				Heading: it.Heading,
			})
		}
	}

	return chunks
}

// figureLabelMaxChars is the length below which a leading paragraph without
// sentence punctuation counts as a figure label. It admits long flowchart
// steps (~75 runes) but not a body sentence cut by a hard split, which runs
// past 120.
const figureLabelMaxChars = 110

// minLeadingFigureLabels is how many label-shaped paragraphs must open a
// chunk before they are stripped; a single one is too often a real fragment
// such as a run-in heading.
const minLeadingFigureLabels = 2

// stripLeadingMinRemaining is the least prose the strip may leave; below it
// the chunk is kept unchanged, since keeping some noise is cheaper than
// truncating real content.
const stripLeadingMinRemaining = 200

// stripLeadingFigureLabels removes the leading run of figure-label
// paragraphs (shorter than figureLabelMaxChars, no sentence punctuation)
// from a chunk, when there are at least minLeadingFigureLabels of them and
// at least stripLeadingMinRemaining runes remain. pdftotext often puts a
// figure's axis or flowchart labels in the same block as the paragraph that
// cites it, pulling the chunk's embedding toward those nouns.
func stripLeadingFigureLabels(text string) string {
	parts := strings.Split(text, "\n\n")
	if len(parts) < minLeadingFigureLabels+1 {
		return text
	}
	stripped := 0
	for stripped < len(parts) {
		t := strings.TrimSpace(parts[stripped])
		if t == "" {
			stripped++
			continue
		}
		if utf8.RuneCountInString(t) >= figureLabelMaxChars {
			break
		}
		if endsInSentencePunct(t) {
			break
		}
		stripped++
	}
	if stripped < minLeadingFigureLabels {
		return text
	}
	remaining := strings.TrimSpace(strings.Join(parts[stripped:], "\n\n"))
	if utf8.RuneCountInString(remaining) < stripLeadingMinRemaining {
		return text
	}
	return remaining
}

// endsInSentencePunct reports whether s ends in ".", "!", or "?" after
// trimming trailing closing brackets, quotes, and whitespace.
func endsInSentencePunct(s string) bool {
	s = strings.TrimRight(s, " \t\n)\"'’”]")
	return strings.HasSuffix(s, ".") || strings.HasSuffix(s, "!") || strings.HasSuffix(s, "?")
}

// figureLabelChunk matches one parenthesised diagram label ("(A) Sender");
// a short chunk with three or more is a linearised process diagram.
var figureLabelChunk = regexp.MustCompile(`\([A-Za-z]\)\s+\w`)

// captionFragmentLead matches a chunk that opens with a caption sub-label
// ("(a) Latency distribution …") whose "Figure N." header was in another
// block.
var captionFragmentLead = regexp.MustCompile(`^\([a-z]\)\s+[A-Za-z]`)

// isCaptionLikeChunk reports whether a chunk is figure or caption residue
// to drop before embedding: a dense diagram label flow ("(A) X (B) Y (C) Z"),
// a leading caption sub-label, or a stack of very short paragraphs (a
// figure's label column or a small table; see isTabularFragment).
func isCaptionLikeChunk(text string) bool {
	if captionFragmentLead.MatchString(text) {
		return true
	}
	matches := figureLabelChunk.FindAllString(text, -1)
	if len(matches) >= 3 && utf8.RuneCountInString(text) < 400 {
		return true
	}
	if isTabularFragment(text) {
		return true
	}
	return false
}

// tabularFragmentMaxChars is the largest chunk that can be a tabular
// fragment; larger ones usually end in real prose.
const tabularFragmentMaxChars = 260

// tabularShortParagraphChars is the length below which a paragraph counts
// as short for tabular detection: just above a 3-4 word figure label.
const tabularShortParagraphChars = 40

// isTabularFragment reports whether the chunk is a stack of short
// paragraphs from a figure or table: at least four paragraphs, at least 75%
// of them short, and at most tabularFragmentMaxChars in total.
func isTabularFragment(text string) bool {
	if utf8.RuneCountInString(text) > tabularFragmentMaxChars {
		return false
	}
	parts := strings.Split(text, "\n\n")
	nonEmpty := 0
	short := 0
	for _, p := range parts {
		t := strings.TrimSpace(p)
		if t == "" {
			continue
		}
		nonEmpty++
		if utf8.RuneCountInString(t) < tabularShortParagraphChars {
			short++
		}
	}
	if nonEmpty < 4 {
		return false
	}
	return short*4 >= nonEmpty*3
}

// isReferenceHeading reports whether any segment of a breadcrumb heading
// names the references or bibliography section.
func isReferenceHeading(heading string) bool {
	if heading == "" {
		return false
	}
	for _, seg := range strings.Split(heading, ">") {
		s := strings.ToLower(strings.TrimSpace(seg))
		if s == "references" || s == "bibliography" {
			return true
		}
	}
	return false
}

// dropReferences filters out items in the references or bibliography
// section.
func dropReferences(items []DocItem) []DocItem {
	out := make([]DocItem, 0, len(items))
	for _, it := range items {
		if isReferenceHeading(it.Heading) {
			continue
		}
		out = append(out, it)
	}
	return out
}

// mergeAdjacent greedily concatenates consecutive DocItems that share both
// Heading and Page, separated by "\n\n", until the merged text reaches
// chunkMinSize runes (or growing further would exceed chunkMaxSize, or the
// next item differs in heading/page), so page citations stay precise. An
// item flagged NoMergePrev joins its predecessor only when one of them is
// below fragmentRescueSize.
func mergeAdjacent(items []DocItem) []DocItem {
	var out []DocItem
	var cur DocItem
	have := false
	for _, it := range items {
		text := strings.TrimSpace(it.Text)
		if text == "" {
			continue
		}
		candidate := DocItem{Text: text, Page: it.Page, Heading: it.Heading, NoMergePrev: it.NoMergePrev}

		if !have {
			cur = candidate
			have = true
			continue
		}

		curLen := utf8.RuneCountInString(cur.Text)
		crossBarrierOK := !candidate.NoMergePrev ||
			curLen < fragmentRescueSize ||
			utf8.RuneCountInString(candidate.Text) < fragmentRescueSize
		canMerge := cur.Heading == candidate.Heading &&
			cur.Page == candidate.Page &&
			crossBarrierOK &&
			curLen < chunkMinSize
		if canMerge {
			merged := cur.Text + "\n\n" + candidate.Text
			if utf8.RuneCountInString(merged) <= chunkMaxSize {
				cur.Text = merged
				continue
			}
		}

		out = append(out, cur)
		cur = candidate
	}
	if have {
		out = append(out, cur)
	}
	return out
}

// maxOverlapRunes caps the trailing context repeated at the start of the
// next chunk, so a single very long sentence is not echoed whole.
const maxOverlapRunes = 300

// splitOversized breaks a single large text block into pieces that fit within
// maxSize runes. Separator priority (most semantic first): paragraph break
// ("\n\n"), sentence boundaries (". ", "? ", "! ", ".\n"), line break,
// space, falling back to a hard rune-count split.
//
// Paragraph breaks come first because they are the topic boundaries that
// merging joined. A sentence-level split repeats the last sentence of each
// piece at the start of the next for overlap; paragraph splits do not.
//
// The overlap can push a piece past maxSize, so a final pass enforces the
// cap with hardSplit.
func splitOversized(text string, maxSize int) []string {
	if utf8.RuneCountInString(text) <= maxSize {
		return []string{text}
	}
	seps := []string{"\n\n", ". ", "? ", "! ", ".\n", "\n", " "}
	pieces := recursiveSplitText(text, seps, maxSize)
	out := make([]string, 0, len(pieces))
	for _, p := range pieces {
		if utf8.RuneCountInString(p) <= maxSize {
			out = append(out, p)
			continue
		}
		out = append(out, hardSplit(p, maxSize)...)
	}
	return out
}

// recursiveSplitText splits text using the first separator that produces
// usable pieces. When the active separator is a sentence boundary, the last
// part of each emitted chunk is duplicated as the first part of the following
// chunk to preserve sentence-level context across the split.
func recursiveSplitText(text string, seps []string, size int) []string {
	if utf8.RuneCountInString(text) <= size {
		if strings.TrimSpace(text) == "" {
			return nil
		}
		return []string{text}
	}
	if len(seps) == 0 {
		return hardSplit(text, size)
	}

	sep := seps[0]
	parts := strings.Split(text, sep)
	isSentenceSep := sep == ". " || sep == "? " || sep == "! " || sep == ".\n"

	// Group parts into chunks. groupIsLocal[i] is true when the group was
	// formed at this recursion level (so its last part is a real sentence,
	// safe to repeat for overlap); false when the group came from a deeper
	// recursive split of a single oversized part.
	var groups [][]string
	var groupIsLocal []bool

	var current []string
	currentLen := 0

	flush := func() {
		if len(current) == 0 {
			return
		}
		groups = append(groups, current)
		groupIsLocal = append(groupIsLocal, true)
		current = nil
		currentLen = 0
	}

	for _, part := range parts {
		partLen := utf8.RuneCountInString(part)

		if partLen > size {
			flush()
			for _, sub := range recursiveSplitText(part, seps[1:], size) {
				groups = append(groups, []string{sub})
				groupIsLocal = append(groupIsLocal, false)
			}
			continue
		}

		addLen := partLen
		if currentLen > 0 {
			addLen += utf8.RuneCountInString(sep)
		}
		if currentLen+addLen > size && currentLen > 0 {
			flush()
		}
		if currentLen > 0 {
			currentLen += utf8.RuneCountInString(sep)
		}
		current = append(current, part)
		currentLen += partLen
	}
	flush()

	result := make([]string, 0, len(groups))
	for i, g := range groups {
		if i > 0 && isSentenceSep && groupIsLocal[i] && groupIsLocal[i-1] {
			prev := groups[i-1]
			if len(prev) > 0 {
				last := prev[len(prev)-1]
				if utf8.RuneCountInString(last) > maxOverlapRunes {
					runes := []rune(last)
					last = string(runes[len(runes)-maxOverlapRunes:])
				}
				g = append([]string{last}, g...)
			}
		}
		result = append(result, strings.Join(g, sep))
	}
	return result
}

// hardSplit splits text into pieces of exactly `size` runes.
func hardSplit(text string, size int) []string {
	runes := []rune(text)
	var result []string
	for i := 0; i < len(runes); i += size {
		end := i + size
		if end > len(runes) {
			end = len(runes)
		}
		result = append(result, string(runes[i:end]))
	}
	return result
}

package rag

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// chunkMinSize is the merge target floor: small adjacent paragraphs sharing
// heading and page are concatenated until the merged chunk reaches at least
// this many runes. chunkMaxSize is the upper bound enforced both for merging
// and as the split target inside splitOversized.
//
// chunkSize is retained as a defensive ceiling but is no longer used by the
// active code path; see rag-improvements-todo.md item 2.
//
// chunkDropFloor is the post-merge minimum: any chunk shorter than this
// after the merge pass is dropped, on the assumption that it is a
// stranded caption fragment, footnote stub, or running-header residue
// rather than retrieval-worthy prose. The floor is held below
// chunkMinSize so that legitimate short paragraphs that simply had no
// adjacent peer to merge with are still kept.
const (
	chunkMinSize   = 800
	chunkMaxSize   = 2000
	chunkSize      = 3000
	chunkDropFloor = 80
)

// fragmentRescueSize is the size below which a chunk-in-progress (or the
// incoming item) is allowed to merge across a StreamBarrier. Barriers mark
// stream discontinuities: a chunk that spans one cannot be highlighted as a
// single region, only paragraph-by-paragraph (LLM citation quotes stay
// within a paragraph, so quote-level highlighting still works). For
// decent-sized runs we keep the barrier and get fully verbatim chunks; for
// tiny stranded fragments — prose wedged between display equations on a
// math-heavy page — isolation costs more retrieval quality than the
// single-region highlight is worth, so they merge into their neighbour.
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
// DocItems carrying a "References" / "Bibliography" heading are dropped:
// citation lists rarely answer the question being asked and dilute the index
// with low-signal author/title strings. Authors/titles of cited work are
// already reachable through the body text where each citation is introduced.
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
			// Re-apply the drop floor and caption filter after splitting:
			// sentence-level splits routinely produce short trailing
			// fragments (a final "[5] Bank Secrecy..." snippet, a
			// stranded ". B" tail) that the pre-split filter could not
			// catch because they only exist after the cut.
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

// figureLabelMaxChars is the per-paragraph length below which a
// leading paragraph is treated as a candidate figure label. Real
// prose paragraphs almost always end in sentence punctuation, so the
// punctuation check is the primary signal; the length cap exists only
// to spare unusually long figure-step labels from accidentally
// matching a wrap-truncated body sentence (chunkMaxSize hard splits
// can land mid-sentence). 110 covers the range we observe in the
// academic corpus — flowchart steps like "Write the execution results
// to the current instruction's output registers" (74c) and
// long-name labels like "Cryptographically Secure Pseudo-Random
// Number Generator (CSPRNG)" (61c) — without admitting full body
// sentences (which run 120c+ before wrapping in justified text).
const figureLabelMaxChars = 110

// minLeadingFigureLabels is the minimum number of consecutive label-
// shaped paragraphs at the chunk head before we trigger the strip. A
// single leading short paragraph is too easily a real fragment (a
// run-in heading like "Attack Flow." that survived stripping, a
// sentence fragment); two or more in sequence is the figure-label
// flow we want to remove.
const minLeadingFigureLabels = 2

// stripLeadingMinRemaining is the minimum chunk size remaining after
// the strip — if removing the leading labels would leave less prose
// than this, abort the strip and return the chunk unchanged. The
// preserved-noise cost of an undropped figure-label chunk is much
// smaller than the lost-content cost of accidentally truncating a
// chunk that happens to start with two short non-period paragraphs.
const stripLeadingMinRemaining = 200

// stripLeadingFigureLabels removes the leading run of figure-label
// paragraphs from a chunk. A paragraph is treated as a label when it
// is shorter than figureLabelMaxChars AND does not end in sentence
// punctuation (".", "!", "?") after closing brackets/quotes are
// trimmed. The strip runs until the first paragraph that ends in
// sentence punctuation or exceeds the length cap — that is the start
// of real prose. We require ≥ minLeadingFigureLabels and a remaining
// body ≥ stripLeadingMinRemaining before applying, so single short
// fragments and tiny chunks are untouched.
//
// This addresses the dominant remaining noise pattern: a long prose
// chunk whose first 100-200 characters are figure axis / flowchart
// labels that pdftotext linearised into the same block as the body
// paragraph that referenced the figure. Without stripping, the
// embedding's first tokens are noise nouns and the chunk's vector
// gets pulled toward those rather than the body topic.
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
// trimming trailing closing brackets, quotes, and whitespace. Used by
// stripLeadingFigureLabels to distinguish real prose paragraphs (which
// almost always carry terminal sentence punctuation) from figure-label
// noun phrases (which never do).
func endsInSentencePunct(s string) bool {
	s = strings.TrimRight(s, " \t\n)\"'’”])")
	return strings.HasSuffix(s, ".") || strings.HasSuffix(s, "!") || strings.HasSuffix(s, "?")
}

// figureLabelChunk matches chunks that are dominated by parenthesized
// figure-flow labels — "(A) Fraudster (B) Victim (C) Money mule …"
// patterns common in process-diagram captions where pdftotext
// linearises the labels as one block. We reject when the chunk
// contains three or more such labels and is short enough that the
// labels make up most of its content.
var figureLabelChunk = regexp.MustCompile(`\([A-Za-z]\)\s+\w`)

// captionFragmentLead matches a chunk that opens with a lowercase
// figure-caption sub-label "(a) Latency distribution …" — a fragment
// of a caption that the bbox filter missed because the caption header
// ("Figure 3.") sat in a separate block. Caption sub-labels never
// stand alone in body text.
var captionFragmentLead = regexp.MustCompile(`^\([a-z]\)\s+[A-Za-z]`)

// isCaptionLikeChunk reports whether a chunk is dominated by figure /
// caption residue and should be dropped before embedding. Three
// patterns are filtered:
//
//   - Dense process-diagram label flow: "(A) X (B) Y (C) Z …".
//   - Leading sub-label fragment: "(a) Latency distribution …".
//   - Tabular / figure-label paragraph stack: a chunk made of four or
//     more very short paragraphs ("DMA Engine\n\nInternal SRAM\n\n
//     Audio Controller\n\n…"), which is what pdftotext emits when it
//     linearises a figure's label column or a small reference table.
//
// All three produce low-signal embeddings that retrieve poorly and
// dilute the index.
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

// tabularFragmentMaxChars caps the chunk size at which we are willing
// to call a paragraph stack a "tabular fragment". Above this size the
// chunk almost always contains a real prose paragraph at the end (the
// short-paragraph head was a figure caption that pdftotext linearised
// onto the same block as the body that followed) — dropping it would
// throw away useful content.
const tabularFragmentMaxChars = 260

// tabularShortParagraphChars is the per-paragraph length below which a
// piece counts as "short" for tabular detection. Set just above the
// length of a typical 3-4 word figure label ("DMA Engine", "Internal
// SRAM", "Set 1, Way W-1") so genuine short body sentences ("This is
// not the case.") do not push the chunk into the tabular bucket.
const tabularShortParagraphChars = 40

// isTabularFragment reports whether the chunk is a stack of short
// paragraphs that came from a figure or table layout. The thresholds
// (≥4 paragraphs, ≥75% short, total ≤ tabularFragmentMaxChars) were
// tuned against the SGX academic corpus: sgx-explained.pdf alone
// contributes the bulk of the true positives, and no real prose chunk
// of <260 chars consists of four or more sub-40-char paragraphs.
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

// isReferenceHeading reports whether the heading (or any segment of a
// breadcrumb heading) names the references / bibliography section. The
// breadcrumb form means an item under "References > [12] Foo bar" still
// matches; in practice the references section sits at the top level.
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

// dropReferences filters out items whose heading names the references
// or bibliography section. Citation lists rarely contribute to RAG
// answers and add a lot of low-signal text to the index.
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
// next item differs in heading/page). Cross-page merges never occur, which
// keeps page citations precise. Items flagged NoMergePrev are never
// concatenated onto their predecessor: dropped content (caption, footnote,
// running header) sits between them on the rendered page, and a chunk
// spanning that gap cannot be verbatim-located by the frontend highlighter.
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

// maxOverlapRunes caps the size of the duplicated trailing context
// re-attached to the next chunk. Bounded so that when the previous
// group consists of a single very long part, we do not echo the whole
// part back into the next chunk (which would defeat the size cap and
// duplicate large amounts of text in the index).
const maxOverlapRunes = 300

// splitOversized breaks a single large text block into pieces that fit within
// maxSize runes. Separator priority (most semantic first): paragraph break
// ("\n\n"), sentence boundaries (". ", "? ", "! ", ".\n"), line break,
// space, falling back to a hard rune-count split.
//
// Paragraph break is tried first because in-block paragraph splits (added
// by renderBlock for IEEE-style run-in lead-ins like "Requirements.",
// "Offline Phase.", "Attack Flow.") preserve topic boundaries that
// merging then put back together. Cutting at "\n\n" keeps each paragraph
// whole and avoids straddling two unrelated sub-topics in one embedding.
//
// When pieces are produced from a sentence-level split, the last sentence
// of chunk N is repeated as the first sentence of chunk N+1 to give ~10%
// sentence-level overlap. Paragraph-level splits do not overlap because
// the paragraph boundary itself is the topic break we want to preserve.
//
// A defensive final pass re-splits any piece that still exceeds maxSize
// after the overlap step, then enforces the cap with hardSplit. Without
// this, a small previous group followed by a near-full second group can
// produce an oversized output (the overlap pushes the total past size).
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
		// Overlap pushed us past the cap. Drop the leading overlap and
		// re-split the body if needed.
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
				// Cap the overlap so we don't echo a giant single-part
				// previous group back into this chunk.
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

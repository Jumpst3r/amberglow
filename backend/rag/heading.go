package rag

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// numberedHeading matches academic-paper section headings of the form
// "1 Introduction", "2.3 Related Work", "3.1.4 Threat Model". The body
// must start with an uppercase letter and contain only letters, spaces,
// hyphens, ampersands, slashes, parentheses, and apostrophes — enough
// for real titles like "Design & Implementation" or "Background (PSI)"
// while ruling out lines with numbers, punctuation, or other obvious
// sentence material.
//
// Length and lexical filters in DetectHeading then rule out the
// remaining false positives (sentences starting "3 Some messengers
// like WhatsApp …" that happen to be all letters).
var numberedHeading = regexp.MustCompile(`^(\d+(?:\.\d+)*)\.?\s+([A-Z][A-Za-z][A-Za-z\s\-&/()'’]{1,78}(?::\s+[A-Z][A-Za-z\s\-&/()'’]{1,78})?)\??$`)

// romanHeading matches headings prefixed with a Roman numeral (NDSS,
// IEEE, and many older venues use "I. INTRODUCTION" / "II. RELATED
// WORK"). Body characters are tighter than numberedHeading because we
// only want to admit ALL-CAPS or Title-Case section names; otherwise
// inline references like "II. of the Code" risk false positives.
var romanHeading = regexp.MustCompile(`^([IVXLCDM]+)\.\s+([A-Z][A-Za-z][A-Za-z\s\-&/()'’]{1,78})\??$`)

// letteredHeading matches IEEE/ACM-style level-2 subsection headings
// of the form "A. AIM AND RESEARCH QUESTIONS", "B. Search Process".
// IEEE Trans / IEEE Access papers nest these under Roman level-1
// headings ("II. BACKGROUND" → "A. ...", "B. ..."). The body class is
// the same as romanHeading.
//
// The prefix character class excludes letters that double as Roman
// numerals (I, V, X, L, C, D, M) — those are matched by romanHeading
// instead, and the section_stack demotes them to lettered when the
// surrounding context warrants. This avoids ambiguous classifications
// like "C. Datasets" (could be either) at regex time.
var letteredHeading = regexp.MustCompile(`^([A-HJKN-UWYZ])\.\s+([A-Z][A-Za-z][A-Za-z\s\-&/()'’]{1,78})\??$`)

// dropCapPrefix matches "X YYYYY" where a single uppercase letter
// (the drop cap pdftotext separated from the rest of the word) is
// followed by an all-caps continuation. Used to repair headings like
// "I NTRODUCTION" → "INTRODUCTION", or multi-word drop-cap titles
// like "M OBILE P HONE N UMBER" → "MOBILE PHONE NUMBER". Anchored
// to a word boundary on both sides so single-letter words in normal
// titles ("A Framework") are not collapsed.
var dropCapPrefix = regexp.MustCompile(`\b([A-Z])\s+([A-Z]{2,})\b`)

// maxLeadingSection caps the integer value of the leading number in a
// numbered heading. Real papers rarely number sections beyond ~30; a
// "211.30" or "1447" almost always comes from a table cell or an
// inline reference, not a section title.
const maxLeadingSection = 30

// commonHeadings is the set of unnumbered section titles that appear
// verbatim on their own line in the vast majority of papers. Matched
// case-insensitively against the trimmed line.
//
// The list is intentionally restrictive. Single common nouns that
// double as paragraph-leading bold words ("Protocol.", "Setting up
// the experiment", "Discussion. We now turn to ...") or as table
// column headers ("Protocol", "Setting", "Construction") are
// excluded — they generated thousands of false-positive headings
// across the test corpus. Multi-word entries ("Related Work",
// "Threat Model") and unambiguous closing/opening section names
// ("Abstract", "References", "Conclusion") are kept because they
// are essentially never written on their own line outside a heading
// context.
var commonHeadings = map[string]string{
	"abstract":          "Abstract",
	"introduction":      "Introduction",
	"background":        "Background",
	"related work":      "Related Work",
	"motivation":        "Motivation",
	"methodology":       "Methodology",
	"future work":       "Future Work",
	"conclusion":        "Conclusion",
	"conclusions":       "Conclusions",
	"references":        "References",
	"bibliography":      "Bibliography",
	"acknowledgment":    "Acknowledgment",
	"acknowledgments":   "Acknowledgments",
	"acknowledgement":   "Acknowledgement",
	"acknowledgements":  "Acknowledgements",
	"appendix":          "Appendix",
	"threat model":      "Threat Model",
	"system model":      "System Model",
	"problem statement": "Problem Statement",
	"preliminaries":     "Preliminaries",
	"limitations":       "Limitations",
}

// allCapsCommonHeadings holds single-noun section names that are too
// noisy to admit in mixed case (they double as bold paragraph leaders
// and table column headers) but are unambiguous when the original line
// is rendered in ALL CAPS — a very strong typographic signal that the
// publisher is marking a section break. Matched only against lines
// whose letters are entirely uppercase.
var allCapsCommonHeadings = map[string]string{
	"results":                    "Results",
	"discussion":                 "Discussion",
	"experiments":                "Experiments",
	"evaluation":                 "Evaluation",
	"methods":                    "Methods",
	"materials and methods":      "Materials and Methods",
	"findings":                   "Findings",
	"recommendations":            "Recommendations",
	"results and discussion":     "Results and Discussion",
	"design":                     "Design",
	"implementation":             "Implementation",
	"overview":                   "Overview",
	"summary":                    "Summary",
	"analysis":                   "Analysis",
	"performance":                "Performance",
	"security analysis":          "Security Analysis",
	"performance evaluation":     "Performance Evaluation",
	"experimental results":       "Experimental Results",
	"experimental evaluation":    "Experimental Evaluation",
	"discussion and future work": "Discussion and Future Work",
}

// numberedHeadingAllowlist names the single words that may follow a
// numbered prefix as a heading body. Numbered headings whose body is
// just one word — e.g. "1 Online", "16 Communication", "28 AES-GC-PSI"
// — are otherwise overwhelmingly table cells, not section titles.
// Multi-word bodies are filtered by looksLikeTitle and need no allowlist.
//
// This list is broader than commonHeadings (which controls UNnumbered
// standalone matches) because the leading section number gives strong
// evidence that the line is a heading. Single common nouns like
// "Protocol" or "Discussion" are admitted here — "5 Protocol" is
// almost always a real section title — but rejected as a bare
// unnumbered standalone, where they collide with paragraph-leading
// bold words and table column headers.
var numberedHeadingAllowlist = map[string]bool{
	"abstract": true, "introduction": true, "background": true,
	"motivation": true, "methodology": true, "methods": true,
	"method": true, "approach": true, "design": true,
	"implementation": true, "evaluation": true, "experiments": true,
	"results": true, "discussion": true, "limitations": true,
	"conclusion": true, "conclusions": true, "references": true,
	"bibliography": true, "acknowledgment": true,
	"acknowledgments": true, "acknowledgement": true,
	"acknowledgements": true, "appendix": true,
	"preliminaries": true, "notation": true, "construction": true,
	"protocol": true, "protocols": true, "setup": true,
	"setting": true, "overview": true, "security": true,
	"performance": true, "analysis": true, "summary": true,
	"definitions": true, "model": true,
}

// headingBodyBlacklist rejects candidate heading bodies whose first
// (case-insensitive) word marks them as figure/table/algorithm captions.
// pdftotext often emits these on their own line directly after a numeric
// paragraph (the figure number on the previous line), which would
// otherwise fuse into "13 TABLE II" / "4 Fig. 3" headings.
var headingBodyBlacklist = map[string]bool{
	"table":     true,
	"tables":    true,
	"figure":    true,
	"figures":   true,
	"fig":       true,
	"fig.":      true,
	"algorithm": true,
	"algo":      true,
	"algo.":     true,
	"eq":        true,
	"eq.":       true,
	"equation":  true,
	"theorem":   true,
	"lemma":     true,
	"corollary": true,
	"claim":     true,
	"proof":     true,
}

// titleStopwords are short words that are allowed to appear in lowercase
// inside a heading without counting toward the "looks like a sentence"
// budget. Standard title-case keeps prepositions, articles, and short
// conjunctions lowercase ("Scaling Mobile Private Contact Discovery to
// Billions of Users").
var titleStopwords = map[string]bool{
	"a": true, "an": true, "and": true, "as": true, "at": true,
	"but": true, "by": true, "en": true, "for": true, "from": true,
	"if": true, "in": true, "into": true, "of": true, "on": true,
	"or": true, "per": true, "the": true, "to": true, "via": true,
	"vs": true, "with": true, "within": true,
	"against": true, "across": true, "through": true, "between": true,
	"among": true, "during": true, "without": true, "before": true,
	"after": true, "about": true, "over": true, "under": true,
}

// finiteVerbStopwords are verb forms that almost never appear inside a
// section title but are common in body sentences that happen to start
// with a digit. Detecting one inside a heading candidate is strong
// evidence the line is a wrapped sentence, not a heading.
var finiteVerbStopwords = map[string]bool{
	"is": true, "are": true, "was": true, "were": true,
	"be": true, "been": true, "being": true,
	"have": true, "has": true, "had": true,
	"do": true, "does": true, "did": true,
	"can": true, "could": true, "will": true, "would": true,
	"shall": true, "should": true, "may": true, "might": true, "must": true,
}

// sentenceSubjectStopwords are pronouns / determiners / quantifiers
// that headings almost never start with but body sentences routinely
// do. Catches both pronoun-led sentences ("We propose …") and
// quantifier-led sentences ("Some messengers like …", "Many banks
// have …").
var sentenceSubjectStopwords = map[string]bool{
	"we": true, "our": true, "us": true,
	"i": true, "my": true, "me": true,
	"you": true, "your": true,
	"he": true, "she": true, "they": true, "them": true, "their": true,
	"it": true, "its": true,
	"this": true, "that": true, "these": true, "those": true,
	"some": true, "many": true, "most": true, "all": true, "every": true,
	"each": true, "several": true, "few": true, "both": true,
	"either": true, "neither": true, "any": true, "another": true,
}

// maxHeadingWords caps the token count of a numbered heading body.
// Longer "headings" are almost always wrapped sentences that begin
// with a number that pdftotext put on its own line.
const maxHeadingWords = 14

// maxHeadingLowerContent caps the number of lowercase content words
// (non-stopwords) a strict-mode (Title-Case) heading may contain.
// Real titles keep stopwords lowercase but capitalize content words;
// sentences do the opposite.
const maxHeadingLowerContent = 1

// maxSentenceCaseLowerContent is the relaxed cap used when the body
// reads like a noun-phrase rather than a sentence — i.e. it has
// preposition-style stopwords ("of", "in", "the", "by", "against")
// holding the phrase together and contains no finite verbs or sentence
// subjects. Many journal papers (Emerald, IEEE Access) write headings
// in sentence case ("2.4 Role of money mules in the money laundering
// cycle"); the strong numeric prefix plus the structural noun-phrase
// shape lets us accept these without admitting wrapped sentences.
const maxSentenceCaseLowerContent = 6

// minSentenceCaseStopwords is the minimum number of preposition / article
// stopwords a body must contain before we trust the noun-phrase shape
// and apply the relaxed lowercase cap. Set to 1 because many real
// journal headings carry only a single connective ("X of Y", "X by Y",
// "X and Y") — relying on the verb / subject-pronoun filters above to
// reject the wrapped-sentence false positives.
const minSentenceCaseStopwords = 1

// DetectHeading classifies a single trimmed line as a section heading.
// Returns the canonical heading text and true when the line is a heading.
//
// Detection is intentionally conservative: false negatives (heading="")
// are harmless because the chunker simply omits the heading vector for
// the affected chunk, while false positives (a regular sentence flagged
// as a heading) would corrupt the heading sparse/dense vectors for
// every chunk that follows and corrupt the section breadcrumb for all
// downstream chunks.
//
// The function expects a single line (no embedded newlines) that has
// already been trimmed of leading/trailing whitespace.
func DetectHeading(line string) (string, bool) {
	if line == "" {
		return "", false
	}
	if len(line) > 120 {
		return "", false
	}
	if strings.HasSuffix(line, ".") || strings.HasSuffix(line, ",") || strings.HasSuffix(line, ";") || strings.HasSuffix(line, ":") {
		return "", false
	}

	// Repair pdftotext's detached drop caps ("I NTRODUCTION") before
	// matching, so the heading regexes see the canonical form. The
	// transform is bounded by word boundaries and only fires when the
	// continuation is two-or-more capitals, so prose is safe.
	repaired := repairDropCap(line)

	hadQuestion := strings.HasSuffix(repaired, "?")

	if m := numberedHeading.FindStringSubmatch(repaired); m != nil {
		if !looksLikeSectionNumber(m[1]) {
			return "", false
		}
		body := strings.TrimSpace(m[2])
		if !looksLikeTitleCtx(body, hadQuestion) {
			return "", false
		}
		out := m[1] + " " + body
		if hadQuestion {
			out += "?"
		}
		return out, true
	}

	if m := romanHeading.FindStringSubmatch(repaired); m != nil {
		body := strings.TrimSpace(m[2])
		if !looksLikeTitleCtx(body, hadQuestion) {
			return "", false
		}
		out := m[1] + ". " + body
		if hadQuestion {
			out += "?"
		}
		return out, true
	}

	if m := letteredHeading.FindStringSubmatch(repaired); m != nil {
		body := strings.TrimSpace(m[2])
		if !looksLikeTitleCtx(body, hadQuestion) {
			return "", false
		}
		// Lettered headings are nearly always level-2 subsections under
		// a Roman level-1. Single-word lettered bodies ("A. Datasets")
		// are accepted only when the body is on the section-name
		// allowlist, same as numbered headings — bare "A. Performance"
		// is overwhelmingly a table cell or column header.
		out := m[1] + ". " + body
		if hadQuestion {
			out += "?"
		}
		return out, true
	}

	lower := strings.ToLower(line)
	if canonical, ok := commonHeadings[lower]; ok {
		return canonical, true
	}
	if strings.HasSuffix(lower, ".") {
		if canonical, ok := commonHeadings[strings.TrimSuffix(lower, ".")]; ok {
			return canonical, true
		}
	}

	if isAllCaps(line) {
		if canonical, ok := allCapsCommonHeadings[lower]; ok {
			return canonical, true
		}
	}

	return "", false
}

// isAllCaps returns true when every letter in the line is uppercase
// (digits, spaces and punctuation are ignored). Lines like "RESULTS"
// or "MATERIALS AND METHODS" qualify; "Results", "1 Results", and
// "Materials and Methods" do not.
func isAllCaps(line string) bool {
	hasLetter := false
	for _, r := range line {
		if unicode.IsLetter(r) {
			hasLetter = true
			if !unicode.IsUpper(r) {
				return false
			}
		}
	}
	return hasLetter
}

// terminalHeadings names the closing-of-paper sections that almost
// never carry a section number in published academic papers. Used by
// fuseNumberedHeadings to suppress bogus fusions like "17 Acknowledgements".
var terminalHeadings = map[string]bool{
	"acknowledgment":   true,
	"acknowledgments":  true,
	"acknowledgement":  true,
	"acknowledgements": true,
	"references":       true,
	"bibliography":     true,
	"appendix":         true,
}

// isTerminalHeadingLine reports whether the given (already-trimmed)
// line is the bare name of a terminal section.
func isTerminalHeadingLine(line string) bool {
	return terminalHeadings[strings.ToLower(strings.TrimSpace(line))]
}

// looksLikeSectionNumber rejects numeric prefixes that are obviously
// not section identifiers: components with leading zeros (e.g.
// "13.05"), a leading integer of 0 (papers don't have a "section 0"),
// and a leading integer above maxLeadingSection.
func looksLikeSectionNumber(prefix string) bool {
	parts := strings.Split(prefix, ".")
	for i, p := range parts {
		if len(p) == 0 {
			return false
		}
		if len(p) > 1 && p[0] == '0' {
			// Zero-padded top-level numbers ("01 Introduction",
			// "03. Threat Model Overview") are a house style of vendor
			// whitepapers; a padded component anywhere else ("3.05") is
			// a measurement, not a section.
			if !(i == 0 && len(parts) == 1 && len(p) == 2 && p[1] != '0') {
				return false
			}
		}
		n, err := strconv.Atoi(p)
		if err != nil {
			return false
		}
		if i == 0 {
			if n == 0 {
				return false
			}
			if n > maxLeadingSection {
				return false
			}
		}
	}
	return true
}

// repairDropCap closes the gap when pdftotext renders drop caps as
// detached letters. The pattern recurs once per word in headings like
// "M OBILE P HONE N UMBER H ASH R EVERSAL"; we repeatedly merge any
// "X YYYY" prefix where Y... is two or more uppercase letters until
// the string stabilises. Single-letter words ("A Practical Framework")
// are preserved because the continuation must be all-caps.
func repairDropCap(s string) string {
	return dropCapPrefix.ReplaceAllString(s, `${1}${2}`)
}

// looksLikeTitle returns true when the candidate heading body reads
// like a section title rather than a wrapped sentence.
//
// Two acceptance modes:
//
//   - Strict (Title-Case): at most maxHeadingLowerContent (=1)
//     lowercase content word. Catches conventional headings like
//     "Related Work" and "Threat Model".
//   - Relaxed (sentence-case noun phrase): at most
//     maxSentenceCaseLowerContent (=6) lowercase content words IF the
//     body has at least minSentenceCaseStopwords preposition/article
//     stopwords AND contains no finite-verb stopwords ("is", "are",
//     "must", …) AND does not start with a sentence-subject pronoun
//     ("We", "Our", "This", …). Catches journal-style sentence-case
//     headings ("Role of money mules in the money laundering cycle")
//     while still rejecting wrapped sentences ("We propose a new
//     method", "Some messengers like WhatsApp and Signal allow").
//
// Both modes additionally enforce: total word count ≤ maxHeadingWords;
// no caption-keyword first token (Figure / Table / Algorithm / …);
// single-word bodies must hit the section-name allowlist; no body
// token may itself be numeric.
// looksLikeTitleCtx is the implementation; isQuestion relaxes the
// finite-verb and sentence-subject filters because question-form
// headings ("How are money mules recruited?", "Who is a money
// mule?") inherently contain auxiliary verbs and subject pronouns.
// The trailing "?" is itself a strong heading signal — wrapped body
// sentences almost never end on the line they happen to break on
// with a "?" boundary.
func looksLikeTitleCtx(body string, isQuestion bool) bool {
	tokens := strings.Fields(body)
	if len(tokens) == 0 || len(tokens) > maxHeadingWords {
		return false
	}
	// Reject bodies that begin with a figure/table/algorithm/proof
	// keyword — these are caption lines, not section titles.
	firstLower := strings.ToLower(strings.TrimRight(tokens[0], ".,;:?"))
	if headingBodyBlacklist[firstLower] {
		return false
	}
	// Reject bodies whose first token starts with a digit (e.g.
	// "0.918 Balanced accuracy" — confusion-matrix table cells).
	if len(firstLower) > 0 && firstLower[0] >= '0' && firstLower[0] <= '9' {
		return false
	}
	if len(tokens) == 1 {
		// Single-word numbered headings ("16 Communication", "1 Online")
		// are nearly always table cells. Accept only if the word names
		// a known section ("1 Introduction", "3 Background").
		if !numberedHeadingAllowlist[firstLower] {
			return false
		}
	}
	// Sentence-shape disqualifiers that fire outside question form.
	// Questions inherently contain auxiliary verbs ("are", "does")
	// and subject pronouns; the trailing "?" already established the
	// heading shape upstream.
	if !isQuestion {
		for i, tok := range tokens {
			bare := strings.ToLower(strings.TrimRight(tok, ".,;:?"))
			if i == 0 && sentenceSubjectStopwords[bare] {
				return false
			}
			if finiteVerbStopwords[bare] {
				return false
			}
		}
	}

	lowerContent := 0
	stopwordHits := 0
	for _, tok := range tokens {
		bare := strings.ToLower(strings.TrimRight(tok, ".,;:?"))
		if titleStopwords[bare] {
			stopwordHits++
			continue
		}
		runes := []rune(tok)
		if len(runes) == 0 {
			continue
		}
		if !unicode.IsLower(runes[0]) {
			continue
		}
		lowerContent++
	}
	if lowerContent <= maxHeadingLowerContent {
		return true
	}
	if isQuestion && lowerContent <= maxSentenceCaseLowerContent {
		// Question-form headings rarely carry multiple stopwords
		// ("How are money mules recruited?"); the trailing "?" is the
		// structural signal here, not the noun-phrase shape.
		return true
	}
	if stopwordHits >= minSentenceCaseStopwords && lowerContent <= maxSentenceCaseLowerContent {
		return true
	}
	return false
}

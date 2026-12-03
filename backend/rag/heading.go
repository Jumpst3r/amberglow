package rag

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// numberedHeading matches section headings like "1 Introduction" or
// "3.1.4 Threat Model". The body starts uppercase and holds only letters,
// spaces, hyphens, ampersands, slashes, parentheses and apostrophes;
// looksLikeTitleCtx then rejects sentences that happen to fit.
var numberedHeading = regexp.MustCompile(`^(\d+(?:\.\d+)*)\.?\s+([A-Z][A-Za-z][A-Za-z\s\-&/()'’]{1,78}(?::\s+[A-Z][A-Za-z\s\-&/()'’]{1,78})?)\??$`)

// romanHeading matches headings with a Roman numeral prefix
// ("I. INTRODUCTION", "II. RELATED WORK"). The body must start uppercase
// so inline references like "II. of the Code" do not match.
var romanHeading = regexp.MustCompile(`^([IVXLCDM]+)\.\s+([A-Z][A-Za-z][A-Za-z\s\-&/()'’]{1,78})\??$`)

// letteredHeading matches level-2 subsection headings like "B. Search
// Process", nested under Roman level-1 headings. Letters that double as
// Roman numerals (I, V, X, L, C, D, M) are left to romanHeading; the
// section stack demotes them to lettered when the context says so.
var letteredHeading = regexp.MustCompile(`^([A-HJKN-UWYZ])\.\s+([A-Z][A-Za-z][A-Za-z\s\-&/()'’]{1,78})\??$`)

// dropCapPrefix matches a drop cap pdftotext detached from its word
// ("I NTRODUCTION"). The continuation must be all caps, so a single-letter
// word in a normal title ("A Framework") is not collapsed.
var dropCapPrefix = regexp.MustCompile(`\b([A-Z])\s+([A-Z]{2,})\b`)

// maxLeadingSection caps the leading number of a numbered heading; larger
// values come from table cells or inline references.
const maxLeadingSection = 30

// commonHeadings are unnumbered section titles, matched
// case-insensitively against the whole line. The list is deliberately
// restrictive: single nouns that double as bold paragraph leaders or table
// column headers ("Protocol", "Setting", "Discussion") produce many false
// positives and are left out.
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

// allCapsCommonHeadings are section names too noisy to admit in mixed case
// but unambiguous when the line is in ALL CAPS.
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

// numberedHeadingAllowlist names the single words that may form a
// numbered or lettered heading's body; other one-word bodies ("16
// Communication") are table cells. It is broader than commonHeadings
// because the section number is strong evidence: "5 Protocol" is a heading.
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

// headingBodyBlacklist rejects heading bodies whose first word marks a
// caption or theorem; after a page number they would fuse into headings
// like "13 TABLE II".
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

// titleStopwords may appear in lowercase in a heading without counting
// toward the lowercase-content budget, as title case keeps them lowercase.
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

// finiteVerbStopwords are verb forms that mark a heading candidate as a
// wrapped sentence.
var finiteVerbStopwords = map[string]bool{
	"is": true, "are": true, "was": true, "were": true,
	"be": true, "been": true, "being": true,
	"have": true, "has": true, "had": true,
	"do": true, "does": true, "did": true,
	"can": true, "could": true, "will": true, "would": true,
	"shall": true, "should": true, "may": true, "might": true, "must": true,
}

// sentenceSubjectStopwords are pronouns, determiners and quantifiers that
// open sentences ("We propose …", "Many banks have …") but not headings.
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

// maxHeadingWords caps the token count of a heading body; longer ones are
// wrapped sentences.
const maxHeadingWords = 14

// maxHeadingLowerContent caps the number of lowercase content words
// (non-stopwords) a strict-mode (Title-Case) heading may contain.
// Real titles keep stopwords lowercase but capitalize content words;
// sentences do the opposite.
const maxHeadingLowerContent = 1

// maxSentenceCaseLowerContent is the relaxed cap for a body that reads as a
// noun phrase (held together by stopwords, no finite verbs or sentence
// subjects): many journals write headings in sentence case ("2.4 Role of
// intermediaries in the payment cycle").
const maxSentenceCaseLowerContent = 6

// minSentenceCaseStopwords is how many stopwords a body needs for the
// relaxed cap. One suffices ("X of Y"); the verb and subject filters reject
// wrapped sentences.
const minSentenceCaseStopwords = 1

// DetectHeading classifies a single trimmed line as a section heading.
// Returns the canonical heading text and true when the line is a heading.
//
// Detection is deliberately conservative: a missed heading only leaves a
// chunk without one, while a sentence taken for a heading corrupts the
// section breadcrumb of every chunk that follows.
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

// terminalHeadings names the closing sections that rarely carry a number;
// fuseNumberedHeadings uses it to avoid fusions like "17 Acknowledgements".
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

// looksLikeSectionNumber rejects numeric prefixes that are not section
// numbers: zero-padded components (except a two-digit top-level "01"), a
// leading 0, and a leading integer above maxLeadingSection.
func looksLikeSectionNumber(prefix string) bool {
	parts := strings.Split(prefix, ".")
	for i, p := range parts {
		if len(p) == 0 {
			return false
		}
		if len(p) > 1 && p[0] == '0' {
			// "01 Introduction" is a whitepaper house style; "3.05" is a
			// measurement.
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

// repairDropCap joins drop caps pdftotext detached from their words, once
// per word ("M OBILE P HONE" → "MOBILE PHONE").
func repairDropCap(s string) string {
	return dropCapPrefix.ReplaceAllString(s, `${1}${2}`)
}

// looksLikeTitleCtx reports whether a heading body reads like a section
// title rather than a wrapped sentence. It needs at most maxHeadingWords
// words, no caption keyword or digit first, and a single word on
// numberedHeadingAllowlist. Then either:
//
//   - Title case: at most maxHeadingLowerContent lowercase content word.
//   - Sentence-case noun phrase: at most maxSentenceCaseLowerContent, with
//     at least minSentenceCaseStopwords stopwords, no finite verb, and no
//     sentence subject first.
//
// isQuestion (a trailing "?") skips the verb and subject filters, since
// question headings ("How are payments routed?") contain both, and admits
// the relaxed cap without stopwords.
func looksLikeTitleCtx(body string, isQuestion bool) bool {
	tokens := strings.Fields(body)
	if len(tokens) == 0 || len(tokens) > maxHeadingWords {
		return false
	}
	firstLower := strings.ToLower(strings.TrimRight(tokens[0], ".,;:?"))
	if headingBodyBlacklist[firstLower] {
		return false
	}
	// A digit first ("0.918 Balanced accuracy") is a table cell.
	if len(firstLower) > 0 && firstLower[0] >= '0' && firstLower[0] <= '9' {
		return false
	}
	if len(tokens) == 1 {
		if !numberedHeadingAllowlist[firstLower] {
			return false
		}
	}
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
		return true
	}
	if stopwordHits >= minSentenceCaseStopwords && lowerContent <= maxSentenceCaseLowerContent {
		return true
	}
	return false
}

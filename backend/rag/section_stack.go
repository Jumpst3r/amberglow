package rag

import (
	"strings"
)

// sectionStack tracks the active section breadcrumb across paragraph
// emission. Each entry holds the canonical heading text returned by
// DetectHeading; the breadcrumb joins them with " > ".
//
// Heading levels are inferred from the numeric prefix:
//   - "1 Introduction"            → level 1
//   - "2.1 Attacker Model"        → level 2
//   - "3.1.4 Threat Model"        → level 3
//   - Roman ("I. INTRODUCTION")   → level 1
//   - unnumbered ("Abstract", "References") → level 1
//
// Pushing a heading at level N truncates the stack to N-1 entries
// before appending. When the new heading's parent prefix doesn't match
// the existing entry at level N-1 — for example pushing "3.2 Foo"
// while the level-1 slot still holds "Related Work" because the real
// "3 Background" heading was missed — we synthesize a placeholder
// ("3") at the parent levels so downstream chunks aren't tagged with a
// stale grandparent section.
type sectionStack struct {
	levels []string
	// history retains every heading ever pushed in document order.
	// Used to recover a parent title ("4 SEV-Step Design") when the
	// current stack has been clobbered by a misdetected unnumbered
	// heading and we are about to push a child like "4.3 Single
	// Stepping" with only a synthetic "4" placeholder.
	history []string
}

func newSectionStack() *sectionStack {
	return &sectionStack{}
}

func (s *sectionStack) push(heading string) {
	// Lettered subsection headings ("A. Foo", "B. Bar") nest under the
	// most-recent level-1 (typically a Roman level-1 like "II. BACKGROUND")
	// without a numeric-prefix relationship. Handle them up front so the
	// numbered reconciliation path below isn't entered with an empty prefix.
	//
	// A single-letter Roman heading ("C. Foo") arriving while the
	// current level-1 is a multi-letter Roman ("II. Background") is
	// almost always a level-2 subsection (lettered), not a new level-1
	// — papers don't go I, II, III, then back to C. as a top-level
	// counter. Demote to level-2 in that case.
	demoteAsLettered := hasLetteredPrefix(heading)
	if !demoteAsLettered && ambiguousSingleLetterRoman(heading) && len(s.levels) >= 1 &&
		(isMultiLetterRoman(s.levels[0]) ||
			// "C. Foo" under "I. INTRODUCTION": a letter earlier in the
			// alphabet than a single-letter level-1 is its subsection.
			(isSingleLetterHeading(s.levels[0]) && s.levels[0][0] > heading[0])) {
		demoteAsLettered = true
	}
	// A lettered heading that follows an earlier single letter ("D. Foo"
	// then "H. Bar") is its sibling, not its child — unless the earlier
	// letter comes later in the alphabet, which is the shape of a Roman
	// level-1 with lettered subsections ("V. EVALUATION" then "A. Setup").
	// Without this a document whose top level is lettered nests every
	// section under the first one: "D. … > H. …".
	if isSingleLetterHeading(heading) && len(s.levels) >= 1 && isSingleLetterHeading(s.levels[0]) &&
		heading[0] > s.levels[0][0] && (demoteAsLettered || len(s.levels) == 1) {
		s.levels = append(s.levels[:0], heading)
		s.history = append(s.history, heading)
		return
	}
	if demoteAsLettered {
		if len(s.levels) > 1 {
			s.levels = s.levels[:1]
		}
		s.levels = append(s.levels, heading)
		s.history = append(s.history, heading)
		return
	}

	level := headingLevel(heading)
	if level <= 0 {
		level = 1
	}
	prefix := numericPrefix(heading) // "" for unnumbered, "3.2" for "3.2 Foo"

	// Reconcile parent levels: each ancestor's numeric prefix must be a
	// prefix of the new heading's numeric prefix. Mismatches are rewritten
	// with the most-recent matching heading from history so the
	// breadcrumb retains the parent's title; if no match exists we fall
	// back to a synthetic placeholder ("3", "3.1", …).
	if prefix != "" {
		parts := strings.Split(prefix, ".")
		for i := 0; i < level-1; i++ {
			expected := strings.Join(parts[:i+1], ".")
			if i >= len(s.levels) || numericPrefix(s.levels[i]) != expected {
				replacement := s.recoverFromHistory(expected)
				if replacement == "" {
					replacement = expected
				}
				if i >= len(s.levels) {
					s.levels = append(s.levels, replacement)
				} else {
					s.levels[i] = replacement
				}
			}
		}
	} else {
		// Unnumbered heading: clear any numeric ancestors — an
		// "Acknowledgments" appearing after "4 Evaluation > 4.2 Foo"
		// should not inherit the stale "4 Evaluation" parent.
		s.levels = s.levels[:0]
	}

	if level-1 < len(s.levels) {
		s.levels = s.levels[:level-1]
	}
	s.levels = append(s.levels, heading)
	s.history = append(s.history, heading)
}

// recoverFromHistory returns the most-recent heading whose numeric
// prefix exactly equals want. Returns "" if no such heading exists.
func (s *sectionStack) recoverFromHistory(want string) string {
	for i := len(s.history) - 1; i >= 0; i-- {
		if numericPrefix(s.history[i]) == want {
			return s.history[i]
		}
	}
	return ""
}

func (s *sectionStack) breadcrumb() string {
	if len(s.levels) == 0 {
		return ""
	}
	parts := make([]string, 0, len(s.levels))
	for _, l := range s.levels {
		if l == "" {
			continue
		}
		parts = append(parts, l)
	}
	return strings.Join(parts, " > ")
}

// headingLevel returns the depth of a numbered heading by counting
// dot-separated components in the leading number ("3.1.4 Foo" → 3).
// Roman-numeral and unnumbered headings return 1.
func headingLevel(heading string) int {
	prefix := numericPrefix(heading)
	if prefix == "" {
		return 1
	}
	if isRomanPrefix(prefix) {
		return 1
	}
	return strings.Count(prefix, ".") + 1
}

// numericPrefix returns the leading section number ("3.1.4" or "I.")
// from a heading, or "" if the heading is unnumbered.
func numericPrefix(heading string) string {
	heading = strings.TrimSpace(heading)
	if heading == "" {
		return ""
	}
	sp := strings.IndexByte(heading, ' ')
	if sp <= 0 {
		return ""
	}
	prefix := heading[:sp]
	if !sectionNumber.MatchString(prefix) {
		return ""
	}
	return prefix
}

// hasLetteredPrefix reports whether a heading starts with a single
// capital-letter prefix followed by ". " — IEEE/ACM-style level-2
// subsection markers like "A. Aim", "B. Search Process".
func hasLetteredPrefix(heading string) bool {
	h := strings.TrimSpace(heading)
	if len(h) < 3 {
		return false
	}
	if h[0] < 'A' || h[0] > 'Z' {
		return false
	}
	if h[1] != '.' || h[2] != ' ' {
		return false
	}
	// Reject Roman numerals — they are level-1 and handled by the
	// numericPrefix path. Multi-letter prefixes like "II." don't fit
	// here anyway, but a bare "I." is a single capital + dot + space.
	if h[0] == 'I' || h[0] == 'V' || h[0] == 'X' || h[0] == 'L' ||
		h[0] == 'C' || h[0] == 'D' || h[0] == 'M' {
		// These letters double as Roman numerals; defer to the Roman
		// path so we don't misclassify "I. INTRODUCTION" as level-2.
		// Roman headings contain at most one such letter before ".";
		// lettered subsection prefixes never use them.
		return false
	}
	return true
}

// ambiguousSingleLetterRoman reports whether a single-letter Roman is
// realistically also usable as a lettered subsection prefix. V, X, L,
// M have Roman values too high to plausibly appear as a lettered
// subsection (a paper would have to traverse A-U / A-W / etc. first),
// so they stay Roman level-1 even when arriving after a multi-letter
// Roman parent. Only I, C, D are demoted: I starts the lettered
// alphabet, C and D are common in the middle of it.
func ambiguousSingleLetterRoman(heading string) bool {
	prefix := numericPrefix(heading)
	if !isRomanPrefix(prefix) || len(prefix) != 2 {
		return false
	}
	switch prefix[0] {
	case 'I', 'C', 'D':
		return true
	default:
		return false
	}
}

// isMultiLetterRoman reports whether the heading's prefix is a Roman
// numeral with two or more letters ("II.", "III.", "VIII."). Used to
// disambiguate single-letter follow-ups as lettered subsections.
func isMultiLetterRoman(heading string) bool {
	prefix := numericPrefix(heading)
	return isRomanPrefix(prefix) && len(prefix) > 2
}

// isRomanPrefix reports whether the prefix is a Roman-numeral
// section identifier ("I.", "VIII.").
func isRomanPrefix(prefix string) bool {
	if !strings.HasSuffix(prefix, ".") {
		return false
	}
	body := strings.TrimSuffix(prefix, ".")
	if body == "" {
		return false
	}
	for _, r := range body {
		switch r {
		case 'I', 'V', 'X', 'L', 'C', 'D', 'M':
		default:
			return false
		}
	}
	return true
}

// isSingleLetterHeading reports whether a heading is prefixed by one capital
// letter and a dot — lettered ("H. Foo") or single-letter Roman ("D. Foo").
func isSingleLetterHeading(heading string) bool {
	h := strings.TrimSpace(heading)
	return len(h) >= 3 && h[0] >= 'A' && h[0] <= 'Z' && h[1] == '.' && h[2] == ' '
}

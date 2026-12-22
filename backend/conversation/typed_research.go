package conversation

import (
	"strings"
	"unicode"
)

// typedResearchRequest reports whether the question opens by asking, in the
// imperative, for research: "research …", "research: …", "do research on …",
// "can you research …", "please research …". Such a question is treated as
// if the reader had pressed Research deeper.
//
// Only the opening counts. "What research exists on …", "what does research
// say about …", "researchers have …", or the word anywhere else in the
// question are questions about research, not requests for it, and a
// sentence that opens with the noun ("research shows …", "research gaps in
// …") is read as one too.
func typedResearchRequest(query string) bool {
	q := strings.ToLower(strings.TrimSpace(query))
	q = trimPoliteOpening(q)
	if rest, ok := cutWord(q, "do"); ok {
		for _, filler := range []string{"some", "more", "deep", "deeper", "a", "bit", "of", "thorough", "proper"} {
			if r, ok := cutWord(rest, filler); ok {
				rest = r
			}
		}
		rest, ok = cutWord(rest, "research")
		return ok && hasTopic(rest)
	}
	rest, ok := cutWord(q, "research")
	if !ok {
		return false
	}
	if strings.HasPrefix(rest, ":") {
		return hasTopic(rest[1:])
	}
	if !hasTopic(rest) {
		return false
	}
	next := strings.FieldsFunc(rest, func(r rune) bool { return !unicode.IsLetter(r) && r != '\'' })
	if len(next) > 0 && researchNounFollowers[next[0]] {
		return false
	}
	return true
}

// researchNounFollowers are words that, right after an opening "research",
// make it the noun of a sentence rather than a verb addressed to us.
var researchNounFollowers = map[string]bool{
	"is": true, "was": true, "are": true, "were": true, "has": true, "have": true, "had": true,
	"shows": true, "showed": true, "show": true, "suggests": true, "suggest": true,
	"says": true, "said": true, "say": true, "indicates": true, "finds": true, "found": true,
	"exists": true, "exist": true, "can": true, "could": true, "does": true, "did": true,
	"seems": true, "proves": true, "claims": true,
	"paper": true, "papers": true, "question": true, "questions": true, "gap": true, "gaps": true,
	"direction": true, "directions": true, "trend": true, "trends": true, "area": true, "areas": true,
	"topic": true, "topics": true, "field": true, "fields": true, "agenda": true,
	"group": true, "groups": true, "community": true, "methodology": true, "methods": true,
	"problem": true, "problems": true, "challenges": true, "opportunities": true, "landscape": true,
	"ethics": true, "design": true, "prototype": true, "prototypes": true, "artifact": true, "artifacts": true,
}

// trimPoliteOpening drops the courtesy a request may open with: "please",
// "can you", "could you please", "please can you", and the like.
func trimPoliteOpening(q string) string {
	for {
		trimmed := false
		if r, ok := cutWord(q, "please"); ok {
			q, trimmed = strings.TrimLeft(r, " ,"), true
		}
		for _, modal := range []string{"can", "could", "would", "will"} {
			if r, ok := cutWord(q, modal); ok {
				if r2, ok := cutWord(r, "you"); ok {
					q, trimmed = r2, true
				}
			}
		}
		if !trimmed {
			return q
		}
	}
}

// cutWord removes word from the start of s when it is a whole word there,
// returning the rest with its leading spaces trimmed.
func cutWord(s, word string) (string, bool) {
	if !strings.HasPrefix(s, word) {
		return s, false
	}
	rest := s[len(word):]
	if rest != "" {
		r := []rune(rest)[0]
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '\'' {
			return s, false
		}
	}
	return strings.TrimLeft(rest, " \t\n"), true
}

// hasTopic reports whether something is left to research.
func hasTopic(rest string) bool {
	return strings.IndexFunc(rest, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) >= 0
}

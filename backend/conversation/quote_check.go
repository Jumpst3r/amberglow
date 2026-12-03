package conversation

import "strings"

// QuoteFoundIn reports whether quote can be traced to text under the same
// tolerance the web answer pipeline verifies citations with: exact containment
// after whitespace and typography normalisation, then an alphanumeric-skeleton
// fallback that survives dropped reference markers and reflowed hyphenation.
//
// Exported for callers that receive an answer written elsewhere — the MCP
// present_answer tool — and must hold it to the same standard before saving it.
func QuoteFoundIn(quote, text string) bool {
	return quoteMatches(quote, normalizeForMatch(text), foldForMatch(text))
}

// FoldForMatch is the alphanumeric skeleton quote verification compares on.
func FoldForMatch(s string) string { return foldForMatch(s) }

// HasEllipsis reports whether a quote abridges its source with "..." or "…",
// which the citation rules forbid even though verification tolerates it.
func HasEllipsis(quote string) bool {
	return strings.Contains(quote, "...") || strings.Contains(quote, "…")
}

// MinEvidenceLen is the shortest folded fragment that counts as evidence of
// provenance; anything shorter is too generic to prove where it came from.
const MinEvidenceLen = minFoldedSegmentLen

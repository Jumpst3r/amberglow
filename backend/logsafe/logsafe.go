// Package logsafe renders values that must not reach a log line verbatim.
//
// Production ships stdout to a shared log workspace, so anything written there
// is readable by more people than the record it came from. Imported source
// URLs are the sharp case: the browser extension deliberately captures
// paywalled, VPN-scoped and session-bearing pages, so a raw URL can carry a
// signed token, an institutional path, a document identifier or a private
// search string.
package logsafe

import (
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"strings"
)

// refLen is how much of the digest a correlation reference keeps. Twelve hex
// characters is enough to match two log lines about the same URL by eye while
// staying far too short to brute-force a signed link out of.
const refLen = 12

// Ref is a stable, non-reversible correlation id for any sensitive string.
// Two log lines about the same value share a Ref, which is what an operator
// actually needs when following one import through the pipeline.
func Ref(s string) string {
	if s == "" {
		return "-"
	}
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:refLen]
}

// URL reduces a URL to the part that is safe to keep: scheme, host, and a
// correlation reference for the whole thing. Userinfo, path, query and
// fragment never survive — each of them routinely carries credentials,
// tokens or the title of whatever the reader was looking at.
//
// The result looks like "https://arxiv.org#3b1f0c9d2a77". A URL that does not
// parse, or that carries no host, keeps only its reference.
func URL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "-"
	}
	ref := Ref(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return "(unparsed)#" + ref
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme == "" {
		scheme = "-"
	}
	return scheme + "://" + strings.ToLower(u.Hostname()) + "#" + ref
}

// Host is URL without the correlation reference, for the places that already
// log a document or job id and only want to know where a file came from.
func Host(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" {
		return "(unparsed)"
	}
	return strings.ToLower(u.Hostname())
}

// User is the correlation reference for an account key. Account keys are
// opaque ids for new accounts but GitHub logins or email addresses for older
// ones, so they never reach a log line verbatim. An operator who needs to find
// one account's lines computes User(key) for it and filters on user_ref.
//
// The key is case-folded first so that one address logged in two spellings
// still correlates.
func User(key string) string {
	key = strings.ToLower(strings.TrimSpace(key))
	if key == "" {
		return "-"
	}
	return "u#" + Ref(key)
}

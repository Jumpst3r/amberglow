package middleware

import "testing"

func TestOAuthGrantOfToken(t *testing.T) {
	if id, ok := OAuthGrantOfToken(OAuthGrantTokenID("g1")); !ok || id != "g1" {
		t.Errorf("grant token: %q %v", id, ok)
	}
	// A hand-minted MCP token names no grant.
	if _, ok := OAuthGrantOfToken(""); ok {
		t.Error("an empty token ID named a grant")
	}
	// The prefix alone names the empty grant, which no lookup finds, rather
	// than passing as a token of no grant.
	if id, ok := OAuthGrantOfToken(OAuthGrantTokenID("")); !ok || id != "" {
		t.Errorf("bare prefix: %q %v", id, ok)
	}
}

package mcpauth

import (
	"crypto/sha1" //nolint:gosec // Firefox derives the redirect host from the add-on ID with SHA-1; not a security use.
	"encoding/hex"
	"os"
	"strings"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// The browser extension signs in through this authorization server like an
// agent does (authorization code with PKCE, then refresh tokens), with two
// differences. The server defines the client itself: its client_id is fixed,
// so the extension needs no registration, and its redirect URIs are the ones
// the browsers give the extension's published builds, so no other extension
// or site can receive its codes. And it is granted ExtensionScope, never the
// MCP tools.

// ExtensionClientID is the browser extension's client_id.
const ExtensionClientID = "amberglow-browser-extension"

// extensionClientName is what the consent page and the connected-browser list
// show. The server chose it, so the consent page does not flag it as the
// client's own claim.
const extensionClientName = "Amberglow browser extension"

// OfficialExtensionIDs are the published builds of extension/: the Chrome
// Web Store listing (Chrome, Edge, Brave) and the Firefox add-on ID in
// extension/manifest.json. Every server accepts them, so the published
// extension can sign in to any self-hosted install.
var OfficialExtensionIDs = []string{
	"nbjbifokonhnlkhomcgfolpkepiaefjo",
	"importer@amberglow.app",
}

// extensionIDsEnv adds extension IDs to OfficialExtensionIDs: a build loaded
// unpacked (Chrome derives its ID from the folder unless the manifest has a
// key) or a fork published under another ID. Comma- or space-separated; a
// Chromium ID is 32 letters a to p, a Firefox ID is the gecko id.
const extensionIDsEnv = "BROWSER_EXTENSION_IDS"

// ExtensionRedirectURIs are the redirect URIs the extension's client accepts:
// what browser.identity.getRedirectURL() returns for each known build.
func ExtensionRedirectURIs() []string {
	ids := append([]string(nil), OfficialExtensionIDs...)
	ids = append(ids, strings.FieldsFunc(os.Getenv(extensionIDsEnv), func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n'
	})...)
	seen := map[string]bool{}
	var out []string
	for _, id := range ids {
		uri, ok := extensionRedirectURI(strings.TrimSpace(id))
		if ok && !seen[uri] {
			seen[uri] = true
			out = append(out, uri)
		}
	}
	return out
}

// extensionRedirectURI is the address a browser's identity API redirects to
// for an extension: https://<id>.chromiumapp.org/ in Chromium browsers, and
// in Firefox https://<sha1 of the add-on ID, hex>.extensions.allizom.org/.
func extensionRedirectURI(id string) (string, bool) {
	switch {
	case isChromiumExtensionID(id):
		return "https://" + id + ".chromiumapp.org/", true
	case isGeckoID(id):
		sum := sha1.Sum([]byte(id)) //nolint:gosec // see the import
		return "https://" + hex.EncodeToString(sum[:]) + ".extensions.allizom.org/", true
	}
	return "", false
}

// isChromiumExtensionID accepts a Chromium extension ID: 32 letters a to p.
func isChromiumExtensionID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for _, r := range id {
		if r < 'a' || r > 'p' {
			return false
		}
	}
	return true
}

// isGeckoID accepts a Firefox add-on ID: an email-like name or a {GUID}, in
// the characters Firefox allows.
func isGeckoID(id string) bool {
	if id == "" || len(id) > 80 {
		return false
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case strings.ContainsRune("@.-_{}", r):
		default:
			return false
		}
	}
	return strings.Contains(id, "@") || (strings.HasPrefix(id, "{") && strings.HasSuffix(id, "}"))
}

// IsFirstParty reports whether the server defines this client itself.
func IsFirstParty(clientID string) bool { return clientID == ExtensionClientID }

// scopeOf is what a client is granted: the extension scope for the
// extension, the MCP tools for every client that registered itself.
func scopeOf(clientID string) string {
	if clientID == ExtensionClientID {
		return ExtensionScope
	}
	return Scope
}

// ensureFirstParty brings the stored row of a client the server defines in
// line with the configuration, before a request names it.
func ensureFirstParty(clientID string) error {
	if clientID != ExtensionClientID {
		return nil
	}
	return db.EnsureMCPOAuthClient(db.MCPOAuthClient{
		ClientID:     ExtensionClientID,
		ClientName:   extensionClientName,
		RedirectURIs: ExtensionRedirectURIs(),
	})
}

package email

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"html/template"
	"net/http"
	"os"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
)

// ── One-click unsubscribe ───────────────────────────────────────────────────
//
// Every digest carries a link that turns the digest off without signing in,
// and the List-Unsubscribe / List-Unsubscribe-Post headers mail clients use
// for their own "unsubscribe" button (RFC 8058). The link's token is the
// account ID with an HMAC over it, keyed from the server's JWT secret under a
// label of its own, so it cannot be forged for another account and needs no
// table. It does not expire: an unsubscribe link in an old email must still
// work. Rotating the secret invalidates old links, which is the one way to
// revoke them.
//
// A GET only shows a confirmation button, because mail scanners fetch every
// link in a message; the POST (the button, or the client's one-click request)
// does the unsubscribing. Both are idempotent.

// unsubscribeScope separates digest tokens from any later kind of email.
const unsubscribeScope = "discovery_digest"

// unsubscribeKey derives the token key, nil when no secret is configured
// (then emails carry no unsubscribe link and the footer points to settings).
var unsubscribeKey = func() []byte {
	secret := os.Getenv("JWT_SECRET")
	if secret == "" {
		return nil
	}
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte("email-unsubscribe-v1"))
	return m.Sum(nil)
}

func unsubscribeMAC(key []byte, userID string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(unsubscribeScope))
	m.Write([]byte{0})
	m.Write([]byte(userID))
	return m.Sum(nil)[:16]
}

// UnsubscribeToken returns the digest unsubscribe token for an account, ""
// when tokens cannot be made.
func UnsubscribeToken(userID string) string {
	key := unsubscribeKey()
	if key == nil || userID == "" {
		return ""
	}
	enc := base64.RawURLEncoding
	return enc.EncodeToString([]byte(userID)) + "." + enc.EncodeToString(unsubscribeMAC(key, userID))
}

var errBadToken = errors.New("email: invalid unsubscribe token")

// parseUnsubscribeToken returns the account a token was made for.
func parseUnsubscribeToken(token string) (string, error) {
	key := unsubscribeKey()
	if key == nil {
		return "", errBadToken
	}
	idPart, macPart, ok := strings.Cut(strings.TrimSpace(token), ".")
	if !ok {
		return "", errBadToken
	}
	enc := base64.RawURLEncoding
	id, err := enc.DecodeString(idPart)
	if err != nil || len(id) == 0 {
		return "", errBadToken
	}
	mac, err := enc.DecodeString(macPart)
	if err != nil || !hmac.Equal(mac, unsubscribeMAC(key, string(id))) {
		return "", errBadToken
	}
	return string(id), nil
}

// UnsubscribeURL is the public unsubscribe link for an account, "" when no
// link can be made.
func UnsubscribeURL(appURL, userID string) string {
	tok := UnsubscribeToken(userID)
	if appURL == "" || tok == "" {
		return ""
	}
	return appURL + "/api/email/unsubscribe?t=" + tok
}

// disableDigest is the write behind an unsubscribe. Tests replace it.
var disableDigest = db.DisableDigest

// RegisterPublicRoutes adds the unsubscribe endpoints, which need no session:
// the token is the credential.
func RegisterPublicRoutes(r *gin.RouterGroup) {
	r.GET("/email/unsubscribe", unsubscribePageHandler)
	r.POST("/email/unsubscribe", unsubscribeHandler)
}

var unsubscribePage = template.Must(template.New("unsub").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="robots" content="noindex"><title>{{.Title}} · {{.App}}</title>
<style>
:root{color-scheme:light dark;--bg:#fafaf9;--text:#1c1917;--text2:#5f5853;--text3:#6b6560;--line:#e7e5e4;--accent:#f59e0b;--accent-hover:#e8930a;--accent-text:#9a4a07}
@media (prefers-color-scheme:dark){:root{--bg:#1a1715;--text:#ece9e4;--text2:#bdb4ab;--text3:#a89f96;--line:#383230;--accent:#f59e0b;--accent-hover:#fbbf24;--accent-text:#fbbf24}}
*{box-sizing:border-box}
body{margin:0;background:var(--bg);color:var(--text2);font:16px/1.65 "DM Sans",-apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,Helvetica,Arial,sans-serif}
.wrap{max-width:600px;margin:0 auto;padding:0 32px 64px}
.bar{display:flex;align-items:center;gap:7px;height:60px;border-bottom:1px solid var(--line);font-size:17px;font-weight:600;letter-spacing:-.04em;color:var(--text)}
.glyph{width:28px;height:28px;flex-shrink:0}
h1{margin:44px 0 16px;font-size:30px;line-height:1.15;font-weight:600;letter-spacing:-.018em;color:var(--text);text-wrap:balance}
p{margin:0 0 12px}
button{font:inherit;font-size:15px;font-weight:600;height:44px;padding:0 18px;margin-top:16px;border:0;border-radius:8px;background:var(--accent);color:#000;cursor:pointer}
button:hover{background:var(--accent-hover)}
button:focus-visible,a:focus-visible{outline:2px solid var(--accent);outline-offset:2px}
.note{margin-top:48px;padding-top:20px;border-top:1px solid var(--line);font-size:14px;color:var(--text3)}
a{color:var(--accent-text);text-decoration:none}
a:hover{text-decoration:underline;text-underline-offset:3px}
@media (max-width:480px){.wrap{padding:0 20px 48px}h1{font-size:25px}}
</style></head><body><div class="wrap">
<div class="bar"><svg class="glyph" viewBox="24 24 208 208" aria-hidden="true"><path d="M88 32H168A24 24 0 0 1 192 56V214A8 8 0 0 1 179.3 220.5L132.7 186.4A8 8 0 0 0 123.3 186.4L76.7 220.5A8 8 0 0 1 64 214V56A24 24 0 0 1 88 32ZM86 104A42 42 0 1 0 170 104A42 42 0 1 0 86 104Z" fill="currentColor" fill-rule="evenodd"/><path d="M102 104A26 26 0 1 0 154 104A26 26 0 1 0 102 104Z" fill="#f59e0b"/></svg>amberglow</div>
<main>
<h1>{{.Title}}</h1><p>{{.Body}}</p>
{{if .Token}}<form method="post" action="unsubscribe"><input type="hidden" name="t" value="{{.Token}}"><button type="submit">Unsubscribe from the weekly digest</button></form>{{end}}
{{if .SettingsURL}}<p class="note">You can turn it back on, or change its day, in <a href="{{.SettingsURL}}">settings</a>.</p>{{end}}
</main></div></body></html>
`))

type unsubscribeView struct {
	App, Title, Body, Token, SettingsURL string
}

func renderUnsubscribe(c *gin.Context, status int, v unsubscribeView) {
	v.App = appName
	if u := appURLFromEnv(); u != "" {
		v.SettingsURL = u + "/settings"
	}
	c.Header("Cache-Control", "no-store")
	c.Header("Referrer-Policy", "no-referrer")
	c.Status(status)
	c.Header("Content-Type", "text/html; charset=utf-8")
	if err := unsubscribePage.Execute(c.Writer, v); err != nil {
		logging.Errorf("email: rendering the unsubscribe page: %v", err)
	}
}

// unsubscribePageHandler confirms before unsubscribing: a GET never changes
// anything.
func unsubscribePageHandler(c *gin.Context) {
	tok := c.Query("t")
	if _, err := parseUnsubscribeToken(tok); err != nil {
		renderUnsubscribe(c, http.StatusBadRequest, unsubscribeView{
			Title: "This link doesn't work",
			Body:  "The unsubscribe link is incomplete or no longer valid. You can turn the weekly digest off in settings.",
		})
		return
	}
	renderUnsubscribe(c, http.StatusOK, unsubscribeView{
		Title: "Stop the weekly discovery digest?",
		Body:  "You'll stop getting the weekly email of new papers for your collections. Everything else stays as it is.",
		Token: tok,
	})
}

// unsubscribeHandler turns the digest off. It answers the confirmation form
// and mail clients' one-click POST alike.
func unsubscribeHandler(c *gin.Context) {
	tok := c.Query("t")
	if tok == "" {
		tok = c.PostForm("t")
	}
	userID, err := parseUnsubscribeToken(tok)
	if err != nil {
		renderUnsubscribe(c, http.StatusBadRequest, unsubscribeView{
			Title: "This link doesn't work",
			Body:  "The unsubscribe link is incomplete or no longer valid. You can turn the weekly digest off in settings.",
		})
		return
	}
	changed, err := disableDigest(userID)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("email: unsubscribing %s: %v", logsafe.User(userID), err)
		renderUnsubscribe(c, http.StatusInternalServerError, unsubscribeView{
			Title: "Something went wrong",
			Body:  "We couldn't update your settings just now. Please try the link again in a minute.",
		})
		return
	}
	if changed {
		logging.Ctx(c.Request.Context()).Infof("email: %s unsubscribed from the discovery digest", logsafe.User(userID))
	}
	renderUnsubscribe(c, http.StatusOK, unsubscribeView{
		Title: "You're unsubscribed",
		Body:  "You won't get the weekly discovery digest any more.",
	})
}

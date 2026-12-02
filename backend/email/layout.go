package email

import (
	"html/template"
	"strings"
)

// ── The email layout ────────────────────────────────────────────────────────
//
// An email, not a web page: a white page, a small brand mark, a headline at
// reading size, body text in the main text colour, and a footer with why it
// was sent and the legal links. Facts and papers are compact rows between
// hairlines, as in the library list. Amber, the app's accent, is the button
// and links only.
//
// Mail clients are not browsers. The layout is tables and inline styles, so
// Outlook and Gmail draw it; the <style> block only adds what degrades
// gracefully: the app's dark theme for clients that honour it and narrower
// gutters on phones. Fonts are the app's DM Sans where installed, else the
// system face: no web font is fetched, so opening an email tells no font host.

// Light theme, from the app's tokens (frontend/src/index.css).
const (
	colPage      = "#ffffff"
	colText      = "#1c1917" // --text
	colSecondary = "#5f5853" // --text-secondary
	colTertiary  = "#6b6560" // --text-tertiary
	colBorder    = "#e7e5e4" // --border
	colAccent    = "#f59e0b" // --accent: the button, the brand amber
	colAccentOn  = "#000000" // --accent-on
	colLink      = "#9a4a07" // --accent-text
)

const fontStack = `'DM Sans',-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif`

// footLink is one link in the footer.
type footLink struct {
	Label, URL string
}

// frame is what every email shares: the head, the brand mark and the footer.
type frame struct {
	Subject   string
	Preheader string
	// Context names the kind of email in the plain-text part's first line.
	Context string
	Footer  string
	Links   []footLink
	Legal   []footLink
	// Mark is the brand mark's image URL, served by the app; "" when there is
	// no app URL, and the header is then the wordmark alone.
	Mark string
}

// fact is one row in a facts list.
type fact struct {
	Label, Value string
}

// step is one row in a numbered list.
type step struct {
	Title, Body string
}

// footerLinks is the footer's link row: the app, its settings and any extra
// links, each only when there is an app URL to point at.
func footerLinks(appURL string, extra ...footLink) []footLink {
	return present(append([]footLink{{"Open " + appName, link(appURL, "/library")}, {"Settings", link(appURL, "/settings")}}, extra...))
}

// markURL is the brand mark as a PNG (frontend/public/icons/email-mark.png):
// mail clients do not reliably show SVG.
func markURL(appURL string) string {
	return link(appURL, "/icons/email-mark.png")
}

// LegalPage is a document linked under every email.
type LegalPage struct {
	Label string
	// Path is the page's path in the app ("/terms").
	Path string
}

// LegalPages are the deployment's legal documents (its Terms of Use and
// Privacy Policy), linked under every email. A deployment sets them from an
// init function; the core has none.
var LegalPages []LegalPage

// legalLinks are LegalPages as footer links.
func legalLinks(appURL string) []footLink {
	var ls []footLink
	for _, p := range LegalPages {
		ls = append(ls, footLink{p.Label, link(appURL, p.Path)})
	}
	return present(ls)
}

func present(ls []footLink) []footLink {
	var out []footLink
	for _, l := range ls {
		if l.URL != "" {
			out = append(out, l)
		}
	}
	return out
}

// textFooter is the plain-text part's footer.
func textFooter(f frame) string {
	var b strings.Builder
	b.WriteString("\n--\n" + f.Footer + "\n")
	for _, l := range f.Links {
		b.WriteString(l.Label + ": " + l.URL + "\n")
	}
	if len(f.Legal) > 0 {
		b.WriteString("\n")
		for _, l := range f.Legal {
			b.WriteString(l.Label + ": " + l.URL + "\n")
		}
	}
	return b.String()
}

// layoutFuncs are the helpers the templates use.
var layoutFuncs = template.FuncMap{
	"inc": func(i int) int { return i + 1 },
}

// parseLayout parses the shared templates with an email's own.
func parseLayout(own string) *template.Template {
	return template.Must(template.New("layout").Funcs(layoutFuncs).Parse(layoutTemplates + own))
}

// hairline closes a list of rows with its bottom rule.
const hairline = `<tr><td colspan="2" class="hl" style="border-top:1px solid ` + colBorder + `;font-size:0;line-height:0;">&nbsp;</td></tr>`

const layoutTemplates = `
{{define "top"}}<!doctype html>
<html lang="en" xmlns="http://www.w3.org/1999/xhtml">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="x-apple-disable-message-reformatting">
<meta name="color-scheme" content="light dark">
<meta name="supported-color-schemes" content="light dark">
<title>{{.Subject}}</title>
<style>
body,table,td{-webkit-text-size-adjust:100%;-ms-text-size-adjust:100%}
a{text-decoration:none}
@media (max-width:620px){
.gut{padding-left:16px!important;padding-right:16px!important}
}
@media (prefers-color-scheme:dark){
.bg{background:#1a1715!important}
.t1{color:#ece9e4!important}
.t2{color:#bdb4ab!important}
.t3{color:#a89f96!important}
.hl{border-color:#383230!important}
.lnk{color:#fbbf24!important}
.btn{background:#f59e0b!important}
}
</style>
</head>
<body class="bg" style="margin:0;padding:0;background:` + colPage + `;">
{{if .Preheader}}<div style="display:none;max-height:0;overflow:hidden;mso-hide:all;font-size:1px;line-height:1px;color:` + colPage + `;opacity:0;">{{.Preheader}}&#8199;&#847;&#8199;&#847;&#8199;&#847;&#8199;&#847;&#8199;&#847;&#8199;&#847;&#8199;&#847;&#8199;&#847;&#8199;&#847;&#8199;&#847;</div>
{{end}}<table role="presentation" class="bg" width="100%" cellpadding="0" cellspacing="0" border="0" style="background:` + colPage + `;">
<tr><td align="center">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0" style="max-width:600px;font-family:` + fontStack + `;">
<tr><td class="gut" style="padding:28px 24px 20px;">
<table role="presentation" cellpadding="0" cellspacing="0" border="0"><tr>
{{if .Mark}}<td width="24" height="24" valign="middle" style="width:24px;height:24px;"><img src="{{.Mark}}" width="24" height="24" alt="" style="display:block;width:24px;height:24px;border:0;"></td>
{{end}}<td class="t1" valign="middle" style="{{if .Mark}}padding-left:8px;{{end}}font-size:17px;font-weight:600;letter-spacing:-.04em;color:` + colText + `;">amberglow</td>
</tr></table>
</td></tr>
{{end}}

{{define "heading"}}<tr><td class="gut" style="padding:0 24px;">
<h1 class="t1" style="margin:0;font-size:20px;line-height:1.35;font-weight:600;letter-spacing:-.01em;color:` + colText + `;">{{.Headline}}</h1>
</td></tr>
{{end}}

{{define "prose"}}<tr><td class="gut t1" style="padding:12px 24px 0;font-size:15px;line-height:1.6;color:` + colText + `;">
{{range .}}<p style="margin:0 0 12px;">{{.}}</p>
{{end}}</td></tr>
{{end}}

{{define "button"}}<table role="presentation" cellpadding="0" cellspacing="0" border="0"><tr>
<td class="btn" style="border-radius:6px;background:` + colAccent + `;"><a href="{{.ActionURL}}" style="display:inline-block;padding:10px 16px;border-radius:6px;font-size:14px;font-weight:600;line-height:18px;color:` + colAccentOn + `;text-decoration:none;">{{.ActionLabel}}</a></td>
</tr></table>
{{end}}

{{define "bottom"}}<tr><td class="gut" style="padding:32px 24px 40px;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0"><tr><td class="hl t3" style="border-top:1px solid ` + colBorder + `;padding-top:16px;font-size:12px;line-height:1.55;color:` + colTertiary + `;">
<p style="margin:0 0 6px;">{{.Footer}}</p>
{{if .Links}}<p style="margin:0 0 6px;">{{range $i, $l := .Links}}{{if $i}} &nbsp;·&nbsp; {{end}}<a href="{{$l.URL}}" class="t2" style="color:` + colSecondary + `;text-decoration:underline;">{{$l.Label}}</a>{{end}}</p>
{{end}}<p style="margin:0;">` + appName + `{{range .Legal}} &nbsp;·&nbsp; <a href="{{.URL}}" class="t3" style="color:` + colTertiary + `;text-decoration:underline;">{{.Label}}</a>{{end}}</p>
</td></tr></table>
</td></tr>
</table>
</td></tr></table>
</body></html>
{{end}}
`

// noticeLayout is every email but the digest: a headline, a few paragraphs
// and, as each needs, a facts list, numbered steps and a button.
var noticeLayout = parseLayout(`
{{define "notice"}}{{template "top" .}}{{template "heading" .}}{{template "prose" .Paragraphs}}
{{if .Facts}}<tr><td class="gut" style="padding:4px 24px 0;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0">
{{range .Facts}}<tr>
<td class="t3 hl" width="34%" valign="top" style="padding:8px 12px 8px 0;border-top:1px solid ` + colBorder + `;font-size:14px;line-height:1.45;color:` + colTertiary + `;">{{.Label}}</td>
<td class="t1 hl" valign="top" style="padding:8px 0;border-top:1px solid ` + colBorder + `;font-size:14px;line-height:1.45;color:` + colText + `;word-break:break-word;">{{.Value}}</td>
</tr>
{{end}}` + hairline + `
</table>
</td></tr>
{{end}}{{if .Steps}}<tr><td class="gut" style="padding:0 24px;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0">
{{range $i, $s := .Steps}}<tr>
<td class="t3" width="20" valign="top" style="padding:0 0 10px;font-size:15px;line-height:1.6;color:` + colTertiary + `;">{{inc $i}}.</td>
<td class="t1" valign="top" style="padding:0 0 10px;font-size:15px;line-height:1.6;color:` + colText + `;"><strong>{{$s.Title}}.</strong> {{$s.Body}}</td>
</tr>
{{end}}</table>
</td></tr>
{{end}}{{if .ActionURL}}<tr><td class="gut" style="padding:16px 24px 0;">{{template "button" .}}</td></tr>
{{end}}{{template "bottom" .}}{{end}}
`)

package email

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// ── The weekly discovery digest email ───────────────────────────────────────
//
// The digest is built (and its papers fixed) when it is queued; rendering only
// lays it out. It still checks at send time that the reader wants it: a digest
// can wait in the outbox, and one sent after an unsubscribe is the one email
// that must never go out.

// digestEnabled is the send-time check. Tests replace it.
var digestEnabled = db.DigestEnabled

func collectionName(c string) string {
	if strings.TrimSpace(c) == "" {
		return "Unfiled papers"
	}
	if i := strings.LastIndex(c, "/"); i >= 0 {
		return c[i+1:]
	}
	return c
}

type digestPaperView struct {
	Title       string
	Authors     string
	Venue       string
	Year        string
	DiscoverURL string
	DOIURL      string
}

type digestSectionView struct {
	Heading string
	// Where is the parent path of a nested collection, "" otherwise.
	Where  string
	Papers []digestPaperView
}

type digestView struct {
	frame
	Headline    string
	Intro       string
	Sections    []digestSectionView
	ActionLabel string
	ActionURL   string
	Unsubscribe string
}

// noun is one or many by count.
func noun(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// plural is "1 paper", "2 papers".
func plural(n int, one, many string) string {
	return fmt.Sprintf("%d %s", n, noun(n, one, many))
}

// collectionContext is where a nested collection sits: "Thesis" for
// "Thesis/3D Vision", nothing for a top-level one.
func collectionContext(c string) string {
	i := strings.LastIndex(c, "/")
	if i <= 0 {
		return ""
	}
	return strings.ReplaceAll(c[:i], "/", " / ")
}

// joinAnd lists parts as prose: "a", "a and b", "a, b and c".
func joinAnd(parts []string) string {
	switch len(parts) {
	case 0:
		return ""
	case 1:
		return parts[0]
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
}

func discoverURL(appURL, collection string) string {
	if appURL == "" {
		return ""
	}
	return appURL + "/library/citations?collection=" + strings.ReplaceAll(url.QueryEscape(collection), "+", "%20")
}

// authorList names up to three authors in full, then "et al.".
func authorList(raw string) string {
	var names []string
	for _, n := range strings.Split(raw, ";") {
		if n = strings.TrimSpace(n); n != "" {
			names = append(names, n)
		}
	}
	if len(names) > 3 {
		return strings.Join(names[:3], ", ") + " et al."
	}
	return strings.Join(names, ", ")
}

func paperView(appURL string, p db.DigestPaper) digestPaperView {
	v := digestPaperView{
		Title:       strings.TrimSpace(p.Title),
		Authors:     authorList(p.Authors),
		Venue:       strings.TrimSpace(p.Venue),
		Year:        strings.TrimSpace(p.Year),
		DiscoverURL: discoverURL(appURL, p.Collection),
	}
	if p.Unscoped {
		v.DiscoverURL = link(appURL, "/library/citations")
	}
	if d := strings.TrimSpace(p.DOI); d != "" {
		v.DOIURL = "https://doi.org/" + d
	}
	if v.Title == "" {
		v.Title = "Untitled paper"
	}
	return v
}

// renderDigest lays out a queued digest.
func renderDigest(e db.OutboxEmail, appURL string, recipient *db.UserRecord) (Message, error) {
	on, err := digestEnabled(e.UserID)
	if err != nil {
		return Message{}, err
	}
	if !on {
		return Message{}, errSkip
	}
	var d db.DigestDetail
	if err := json.Unmarshal(e.Detail, &d); err != nil {
		return Message{}, fmt.Errorf("decode digest: %w", err)
	}
	papers := d.Papers()
	if len(papers) == 0 {
		return Message{}, errSkip
	}

	n := len(papers)
	unsub := UnsubscribeURL(appURL, e.UserID)
	var extra []footLink
	if unsub != "" {
		extra = append(extra, footLink{"Unsubscribe", unsub})
	}
	subject := plural(n, "new paper", "new papers") + " for your collections"
	if len(d.Sections) == 1 && len(d.Authors) == 0 && len(d.Watches) == 0 {
		subject = plural(n, "new paper", "new papers") + " for " + collectionName(d.Sections[0].Collection)
	}
	view := digestView{
		frame: frame{
			Subject: subject,
			Context: "Weekly discovery",
			Footer:  "You get this email every week because you turned on the discovery digest in " + appName + " settings.",
			Links:   footerLinks(appURL, extra...),
		},
		Headline:    plural(n, "new paper", "new papers") + " this week",
		Unsubscribe: unsub,
		ActionLabel: "See everything in Discover",
		ActionURL:   link(appURL, "/library/citations"),
	}
	var from []string
	if len(d.Sections) == 1 {
		from = append(from, collectionName(d.Sections[0].Collection))
	} else if len(d.Sections) > 1 {
		from = append(from, "the collections you work in most")
	}
	for _, s := range d.Sections {
		sv := digestSectionView{Heading: collectionName(s.Collection), Where: collectionContext(s.Collection)}
		for _, p := range s.Papers {
			sv.Papers = append(sv.Papers, paperView(appURL, p))
		}
		view.Sections = append(view.Sections, sv)
	}
	if len(d.Authors) > 0 {
		from = append(from, "the authors you follow")
		sv := digestSectionView{Heading: "Authors you follow"}
		for _, p := range d.Authors {
			sv.Papers = append(sv.Papers, paperView(appURL, p))
		}
		view.Sections = append(view.Sections, sv)
	}
	if len(d.Watches) > 0 {
		from = append(from, "your topic watches")
		sv := digestSectionView{Heading: "Your topic watches"}
		for _, p := range d.Watches {
			sv.Papers = append(sv.Papers, paperView(appURL, p))
		}
		view.Sections = append(view.Sections, sv)
	}
	view.Intro = "Hi " + nameOf(recipient) + ", here are this week's new papers for " + joinAnd(from) + "."
	view.Preheader = plural(n, "new paper", "new papers") + " for " + joinAnd(from) + "."
	view.Legal = legalLinks(appURL)
	view.Mark = markURL(appURL)

	var html bytes.Buffer
	if err := digestLayout.ExecuteTemplate(&html, "digest", view); err != nil {
		return Message{}, err
	}
	msg := Message{To: e.To, Subject: view.Subject, Text: digestText(view), HTML: html.String()}
	if view.Unsubscribe != "" {
		msg.Headers = map[string]string{
			"List-Unsubscribe":      "<" + view.Unsubscribe + ">",
			"List-Unsubscribe-Post": "List-Unsubscribe=One-Click",
		}
	}
	return msg, nil
}

func digestText(v digestView) string {
	var b strings.Builder
	b.WriteString(v.Headline + "\n\n" + v.Intro + "\n")
	for _, s := range v.Sections {
		h := s.Heading
		if s.Where != "" {
			h += " (" + s.Where + ")"
		}
		b.WriteString("\n\n" + strings.ToUpper(h) + "\n")
		for _, p := range s.Papers {
			b.WriteString("\n" + p.Title + "\n")
			if p.Authors != "" {
				b.WriteString(p.Authors + "\n")
			}
			if meta := strings.Join(nonEmpty(p.Venue, p.Year), ", "); meta != "" {
				b.WriteString(meta + "\n")
			}
			if p.DiscoverURL != "" {
				b.WriteString(p.DiscoverURL + "\n")
			} else if p.DOIURL != "" {
				b.WriteString(p.DOIURL + "\n")
			}
		}
	}
	if v.ActionURL != "" {
		b.WriteString("\n\n" + v.ActionLabel + ": " + v.ActionURL + "\n")
	}
	b.WriteString(textFooter(v.frame))
	return b.String()
}

func nonEmpty(parts ...string) []string {
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

var digestLayout = parseLayout(`
{{define "digest"}}{{template "top" .}}{{template "heading" .}}
<tr><td class="gut t1" style="padding:8px 24px 0;font-size:15px;line-height:1.6;color:` + colText + `;">{{.Intro}}</td></tr>
{{range .Sections}}<tr><td class="gut" style="padding:22px 24px 0;">
<p class="t1 hl" style="margin:0;padding-bottom:6px;border-bottom:1px solid ` + colBorder + `;font-size:14px;line-height:1.4;font-weight:700;color:` + colText + `;">{{.Heading}}{{if .Where}}<span class="t3" style="font-weight:400;color:` + colTertiary + `;"> &nbsp;in {{.Where}}</span>{{end}}</p>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0">
{{range .Papers}}<tr><td class="hl" style="padding:10px 0;border-bottom:1px solid ` + colBorder + `;">
<p style="margin:0;font-size:15px;line-height:1.4;font-weight:600;">{{if .DiscoverURL}}<a href="{{.DiscoverURL}}" class="lnk" style="color:` + colLink + `;text-decoration:none;">{{.Title}}</a>{{else}}<span class="t1" style="color:` + colText + `;">{{.Title}}</span>{{end}}</p>
{{if .Authors}}<p class="t1" style="margin:2px 0 0;font-size:13px;line-height:1.45;color:` + colText + `;">{{.Authors}}</p>{{end}}
{{if or .Venue .Year .DOIURL}}<p class="t3" style="margin:1px 0 0;font-size:13px;line-height:1.45;color:` + colTertiary + `;">{{if .Venue}}<i>{{.Venue}}</i>{{end}}{{if and .Venue .Year}}, {{end}}{{.Year}}{{if .DOIURL}}{{if or .Venue .Year}} &nbsp;·&nbsp; {{end}}<a href="{{.DOIURL}}" class="t3" style="color:` + colTertiary + `;text-decoration:underline;">DOI</a>{{end}}</p>{{end}}
</td></tr>
{{end}}</table>
</td></tr>
{{end}}{{if .ActionURL}}<tr><td class="gut" style="padding:20px 24px 0;">{{template "button" .}}</td></tr>
{{end}}{{template "bottom" .}}{{end}}
`)

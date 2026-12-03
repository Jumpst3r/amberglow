// Package notehtml turns note HTML from an outside source (a Zotero export)
// into the small subset the notes editor renders: paragraphs, headings,
// lists, emphasis, quotes, code and links. Everything else is unwrapped to
// its text, scripts and styles are dropped with their content, and no
// attribute survives except an http(s) link target.
package notehtml

import (
	"bytes"
	"net/url"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// allowed maps a source tag to the tag written out.
var allowed = map[atom.Atom]string{
	atom.P: "p", atom.Br: "br", atom.Hr: "hr",
	atom.Strong: "strong", atom.B: "strong", atom.Em: "em", atom.I: "em",
	atom.U: "u", atom.S: "s", atom.Del: "s", atom.Strike: "s",
	atom.Ul: "ul", atom.Ol: "ol", atom.Li: "li",
	atom.H1: "h1", atom.H2: "h2", atom.H3: "h3", atom.H4: "h3", atom.H5: "h3", atom.H6: "h3",
	atom.Blockquote: "blockquote", atom.Code: "code", atom.Pre: "pre",
	atom.A: "a",
}

// dropped elements go with everything inside them.
var dropped = map[atom.Atom]bool{
	atom.Script: true, atom.Style: true, atom.Head: true, atom.Title: true,
	atom.Iframe: true, atom.Object: true, atom.Embed: true, atom.Template: true,
	atom.Noscript: true, atom.Svg: true, atom.Math: true, atom.Img: true,
}

var voidTags = map[string]bool{"br": true, "hr": true}

// Sanitize returns the allowed subset of src. The result is empty when src
// carries no text.
func Sanitize(src string) string {
	nodes, err := html.ParseFragment(strings.NewReader(src), &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body})
	if err != nil {
		return ""
	}
	var b bytes.Buffer
	for _, n := range nodes {
		write(&b, n)
	}
	out := strings.TrimSpace(b.String())
	if strings.TrimSpace(Text(out)) == "" {
		return ""
	}
	return out
}

func write(b *bytes.Buffer, n *html.Node) {
	switch n.Type {
	case html.TextNode:
		b.WriteString(html.EscapeString(n.Data))
		return
	case html.ElementNode:
	case html.DocumentNode:
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			write(b, c)
		}
		return
	default:
		return
	}
	if dropped[n.DataAtom] {
		return
	}
	tag, ok := allowed[n.DataAtom]
	if ok {
		b.WriteString("<" + tag)
		if tag == "a" {
			if href := safeHref(n); href != "" {
				b.WriteString(` href="` + html.EscapeString(href) + `"`)
			}
		}
		b.WriteString(">")
		if voidTags[tag] {
			return
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		write(b, c)
	}
	if ok {
		b.WriteString("</" + tag + ">")
	}
}

func safeHref(n *html.Node) string {
	for _, a := range n.Attr {
		if a.Key != "href" {
			continue
		}
		u, err := url.Parse(strings.TrimSpace(a.Val))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
			return ""
		}
		return u.String()
	}
	return ""
}

// Text is the plain text of note HTML, for search and for telling an empty
// note from a real one.
func Text(src string) string {
	z := html.NewTokenizer(strings.NewReader(src))
	var b strings.Builder
	for {
		switch z.Next() {
		case html.ErrorToken:
			return strings.Join(strings.Fields(b.String()), " ")
		case html.TextToken:
			b.Write(z.Text())
			b.WriteByte(' ')
		}
	}
}

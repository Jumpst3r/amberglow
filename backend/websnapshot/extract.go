package websnapshot

import (
	"bytes"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"golang.org/x/text/unicode/norm"
)

// style is the inline formatting of a run of text.
type style uint8

const (
	styleBold style = 1 << iota
	styleItalic
	styleMono
)

type run struct {
	text string
	st   style
}

type blockKind int

const (
	blockPara blockKind = iota
	blockHeading
	blockListItem
	blockCode
	blockCaption
	blockImage
	blockRule
)

// block is one paragraph-level piece of the page, in reading order.
type block struct {
	kind   blockKind
	level  int    // heading level, 1–6
	indent int    // list and quote nesting
	quote  bool   // inside a blockquote
	marker string // list item marker: "•", "3."
	runs   []run
	image  *picture
}

// document is what the page says, ready to typeset.
type document struct {
	title     string
	blocks    []block
	images    int
	truncated bool
}

var (
	// ErrUnsupportedScript is returned for a page mostly written in a script
	// the embedded font does not cover.
	ErrUnsupportedScript = errors.New("the page is in a script that is not supported yet")
	// ErrNoContent is returned for a page with no readable text or images.
	ErrNoContent    = errors.New("the page has no readable content")
	errTooManyNodes = errors.New("the page is too large to convert")
)

// skipped elements are dropped with everything inside them: active content,
// embedded documents, form controls, and chrome that is not the page's text.
var skipped = map[atom.Atom]bool{
	atom.Head: true, atom.Title: true, atom.Meta: true, atom.Link: true, atom.Base: true,
	atom.Script: true, atom.Style: true, atom.Noscript: true, atom.Template: true,
	atom.Iframe: true, atom.Frame: true, atom.Frameset: true, atom.Object: true,
	atom.Embed: true, atom.Applet: true, atom.Param: true,
	atom.Form: true, atom.Button: true, atom.Input: true, atom.Select: true,
	atom.Option: true, atom.Optgroup: true, atom.Textarea: true, atom.Datalist: true,
	atom.Output: true, atom.Svg: true, atom.Math: true, atom.Canvas: true,
	atom.Video: true, atom.Audio: true, atom.Source: true, atom.Track: true,
	atom.Map: true, atom.Area: true, atom.Dialog: true, atom.Menu: true,
	atom.Nav: true, atom.Aside: true, atom.Footer: true, atom.Picture: true,
}

// chromeRoles are ARIA landmarks for site furniture rather than content.
var chromeRoles = map[string]bool{
	"navigation": true, "banner": true, "contentinfo": true, "complementary": true,
	"search": true, "dialog": true, "alertdialog": true, "menu": true, "menubar": true,
}

// extract reads the page's text, structure and local images. baseDir is the
// snapshot's own directory, the only place an image file may come from.
func extract(src []byte, baseDir string, lim Limits) (*document, error) {
	root, err := html.Parse(bytes.NewReader(src))
	if err != nil {
		return nil, fmt.Errorf("parse html: %w", err)
	}
	if countNodes(root, lim.MaxNodes) > lim.MaxNodes {
		return nil, errTooManyNodes
	}

	doc := &document{title: pageTitle(root)}
	content, isBody := pickContent(root)
	if content == nil {
		return nil, ErrNoContent
	}
	b := &builder{doc: doc, lim: lim, images: newImageLoader(baseDir, lim), bodyRoot: isBody}
	b.walk(content)
	b.flush()
	doc.images = b.images.count

	if len(doc.blocks) == 0 {
		return nil, ErrNoContent
	}
	if !scriptSupported(doc) {
		return nil, ErrUnsupportedScript
	}
	return doc, nil
}

// countNodes counts the tree without recursion, stopping once over max.
func countNodes(root *html.Node, max int) int {
	n := 0
	stack := []*html.Node{root}
	for len(stack) > 0 && n <= max {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		n++
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			stack = append(stack, c)
		}
	}
	return n
}

// pageTitle is the <title>, or the og:title a page sets for sharing.
func pageTitle(root *html.Node) string {
	var title, og string
	stack := []*html.Node{root}
	for len(stack) > 0 && (title == "" || og == "") {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if n.Type == html.ElementNode {
			switch n.DataAtom {
			case atom.Title:
				if title == "" && n.FirstChild != nil && n.FirstChild.Type == html.TextNode {
					title = collapseSpace(n.FirstChild.Data)
				}
			case atom.Meta:
				if og == "" && strings.EqualFold(attr(n, "property"), "og:title") {
					og = collapseSpace(attr(n, "content"))
				}
			case atom.Body:
				continue // titles live in the head
			}
		}
		for c := n.LastChild; c != nil; c = c.PrevSibling {
			stack = append(stack, c)
		}
	}
	return strings.TrimSpace(firstNonEmpty(title, og))
}

// pickContent chooses the element holding the page's main text: the largest
// <article> or <main> when it carries a fair share of the page's text, the
// body otherwise. isBody reports the fallback, under which page headers are
// also dropped as site chrome.
func pickContent(root *html.Node) (content *html.Node, isBody bool) {
	var body *html.Node
	var candidates []*html.Node
	stack := []*html.Node{root}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if n.Type == html.ElementNode {
			if n.DataAtom == atom.Body && body == nil {
				body = n
			}
			if n.DataAtom == atom.Article || n.DataAtom == atom.Main || strings.EqualFold(attr(n, "role"), "main") {
				candidates = append(candidates, n)
				continue // a nested article is part of this one
			}
			if skipped[n.DataAtom] {
				continue
			}
		}
		for c := n.LastChild; c != nil; c = c.PrevSibling {
			stack = append(stack, c)
		}
	}
	if body == nil {
		body = root
	}
	bodyLen := textLen(body)
	var best *html.Node
	bestLen := 0
	for _, c := range candidates {
		if l := textLen(c); l > bestLen {
			best, bestLen = c, l
		}
	}
	if best != nil && bestLen >= 300 && bestLen*4 >= bodyLen {
		return best, false
	}
	return body, true
}

// textLen is how much visible text an element holds.
func textLen(root *html.Node) int {
	n := 0
	stack := []*html.Node{root}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		switch cur.Type {
		case html.TextNode:
			n += len(strings.TrimSpace(cur.Data))
			continue
		case html.ElementNode:
			if skipped[cur.DataAtom] || hidden(cur) {
				continue
			}
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			stack = append(stack, c)
		}
	}
	return n
}

// hidden reports an element the page does not show.
func hidden(n *html.Node) bool {
	for _, a := range n.Attr {
		switch strings.ToLower(a.Key) {
		case "hidden":
			return true
		case "aria-hidden":
			if strings.EqualFold(strings.TrimSpace(a.Val), "true") {
				return true
			}
		case "style":
			s := strings.ToLower(strings.Join(strings.Fields(a.Val), ""))
			if strings.Contains(s, "display:none") || strings.Contains(s, "visibility:hidden") {
				return true
			}
		}
	}
	return false
}

// isNoise is a cookie or consent banner, which snapshots taken in the EU
// almost always start with.
func isNoise(n *html.Node) bool {
	idc := strings.ToLower(attr(n, "id") + " " + attr(n, "class"))
	return strings.Contains(idc, "cookie") || strings.Contains(idc, "consent") || strings.Contains(idc, "gdpr")
}

type listState struct {
	ordered bool
	next    int
}

// builder walks the content element and accumulates blocks.
type builder struct {
	doc      *document
	lim      Limits
	images   *imageLoader
	bodyRoot bool

	cur       *block
	textBytes int
	stopped   bool
	// tail holds text that continues the current block's last run, joined
	// onto it by settle: appending each text node to the run's string would
	// copy the whole run every time, quadratic in a page of many nodes.
	tail []string
	// endsNL is whether the current block's text so far ends in a newline.
	endsNL bool

	bold, italic, mono int
	pre                int
	quote              int
	lists              []listState
	cellsInRow         int
}

type frame struct {
	n    *html.Node
	exit bool
}

// walk visits the tree in document order with an explicit stack, so a page
// nested a hundred thousand levels deep costs memory, not the goroutine stack.
func (b *builder) walk(root *html.Node) {
	stack := []frame{{n: root}}
	for len(stack) > 0 && !b.stopped {
		f := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		n := f.n
		if f.exit {
			b.close(n)
			continue
		}
		switch n.Type {
		case html.TextNode:
			b.text(n.Data)
			continue
		case html.ElementNode:
			if n != root && b.skip(n) {
				continue
			}
			if !b.open(n) {
				continue
			}
			stack = append(stack, frame{n: n, exit: true})
		case html.DocumentNode:
		default:
			continue // comments, doctypes
		}
		for c := n.LastChild; c != nil; c = c.PrevSibling {
			stack = append(stack, frame{n: c})
		}
	}
}

func (b *builder) skip(n *html.Node) bool {
	if skipped[n.DataAtom] || hidden(n) || isNoise(n) {
		return true
	}
	if chromeRoles[strings.ToLower(strings.TrimSpace(attr(n, "role")))] {
		return true
	}
	// A page header outside the chosen article is the site's masthead.
	return b.bodyRoot && n.DataAtom == atom.Header
}

// open handles an element's start; false skips its children (an image).
func (b *builder) open(n *html.Node) bool {
	switch n.DataAtom {
	case atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6:
		b.start(block{kind: blockHeading, level: int(n.Data[1] - '0')})
	case atom.P, atom.Div, atom.Section, atom.Article, atom.Main, atom.Header,
		atom.Figure, atom.Address, atom.Center, atom.Details, atom.Summary,
		atom.Dl, atom.Dt, atom.Dd, atom.Table, atom.Caption, atom.Fieldset, atom.Legend:
		b.flush()
	case atom.Br:
		b.appendText("\n")
	case atom.Hr:
		b.flush()
		b.emit(block{kind: blockRule})
	case atom.Ul, atom.Ol:
		b.flush()
		st := listState{ordered: n.DataAtom == atom.Ol, next: 1}
		if s, err := strconv.Atoi(strings.TrimSpace(attr(n, "start"))); err == nil && s > -1_000_000 && s < 1_000_000 {
			st.next = s
		}
		b.lists = append(b.lists, st)
	case atom.Li:
		marker := "•"
		depth := len(b.lists)
		if depth > 0 {
			l := &b.lists[depth-1]
			if l.ordered {
				marker = strconv.Itoa(l.next) + "."
				l.next++
			}
		}
		b.start(block{kind: blockListItem, indent: max(depth, 1), marker: marker})
	case atom.Blockquote:
		b.flush()
		b.quote++
	case atom.Pre:
		b.flush()
		b.pre++
		b.start(block{kind: blockCode})
	case atom.Code, atom.Kbd, atom.Samp, atom.Tt:
		b.mono++
	case atom.B, atom.Strong:
		b.bold++
	case atom.I, atom.Em, atom.Cite, atom.Var, atom.Dfn:
		b.italic++
	case atom.Tr:
		b.flush()
		b.cellsInRow = 0
	case atom.Td, atom.Th:
		if b.cellsInRow > 0 {
			b.appendText(" | ")
		}
		b.cellsInRow++
		if n.DataAtom == atom.Th {
			b.bold++
		}
	case atom.Figcaption:
		b.start(block{kind: blockCaption})
	case atom.Img:
		b.image(n)
		return false
	}
	return true
}

func (b *builder) close(n *html.Node) {
	switch n.DataAtom {
	case atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6, atom.P, atom.Div,
		atom.Section, atom.Article, atom.Main, atom.Header, atom.Figure, atom.Address,
		atom.Center, atom.Details, atom.Summary, atom.Dl, atom.Dt, atom.Dd, atom.Table,
		atom.Caption, atom.Fieldset, atom.Legend, atom.Li, atom.Tr, atom.Figcaption:
		b.flush()
	case atom.Ul, atom.Ol:
		b.flush()
		if len(b.lists) > 0 {
			b.lists = b.lists[:len(b.lists)-1]
		}
	case atom.Blockquote:
		b.flush()
		b.quote--
	case atom.Pre:
		b.flush()
		b.pre--
	case atom.Code, atom.Kbd, atom.Samp, atom.Tt:
		b.mono--
	case atom.B, atom.Strong:
		b.bold--
	case atom.I, atom.Em, atom.Cite, atom.Var, atom.Dfn:
		b.italic--
	case atom.Th:
		b.bold--
	}
}

// start begins a new block of the given kind, ending the current one.
func (b *builder) start(k block) {
	b.flush()
	k.quote = b.quote > 0
	if k.kind != blockListItem {
		k.indent = len(b.lists)
	}
	k.indent += b.quote
	b.cur = &k
}

func (b *builder) style() style {
	var s style
	if b.bold > 0 {
		s |= styleBold
	}
	if b.italic > 0 {
		s |= styleItalic
	}
	if b.mono > 0 || b.pre > 0 {
		s |= styleMono
	}
	return s
}

func (b *builder) text(raw string) {
	if b.pre > 0 {
		b.appendText(strings.ReplaceAll(raw, "\r\n", "\n"))
		return
	}
	b.appendText(collapseSpaceKeepEdges(raw))
}

func (b *builder) appendText(s string) {
	s = cleanText(s)
	if s == "" {
		return
	}
	if b.cur == nil {
		b.start(block{kind: blockPara})
	}
	// No leading space at the start of a block or after a line break.
	if len(b.cur.runs) == 0 || b.endsNL {
		if b.pre == 0 {
			s = strings.TrimLeft(s, " ")
		}
		if s == "" {
			return
		}
	}
	if b.textBytes+len(s) > b.lim.MaxTextBytes {
		b.doc.truncated = true
		b.stopped = true
		return
	}
	b.textBytes += len(s)
	b.endsNL = strings.HasSuffix(s, "\n")
	st := b.style()
	if last := len(b.cur.runs) - 1; last >= 0 && b.cur.runs[last].st == st {
		b.tail = append(b.tail, s)
		return
	}
	b.settle()
	b.cur.runs = append(b.cur.runs, run{text: s, st: st})
}

// settle joins tail onto the current block's last run.
func (b *builder) settle() {
	if len(b.tail) == 0 {
		return
	}
	last := &b.cur.runs[len(b.cur.runs)-1]
	last.text += strings.Join(b.tail, "")
	b.tail = b.tail[:0]
}

// flush ends the current block, keeping it only when it says something.
func (b *builder) flush() {
	if b.cur == nil {
		return
	}
	b.settle()
	b.endsNL = false
	cur := b.cur
	b.cur = nil
	if cur.kind != blockCode {
		for i := len(cur.runs) - 1; i >= 0; i-- {
			cur.runs[i].text = strings.TrimRight(cur.runs[i].text, " \n")
			if cur.runs[i].text != "" {
				break
			}
			cur.runs = cur.runs[:i]
		}
	}
	for _, r := range cur.runs {
		if strings.TrimSpace(r.text) != "" {
			b.emit(*cur)
			return
		}
	}
}

func (b *builder) emit(k block) {
	b.doc.blocks = append(b.doc.blocks, k)
}

func (b *builder) image(n *html.Node) {
	pic := b.images.load(attr(n, "src"))
	if pic == nil {
		// The text a missing picture stood for still belongs to the page.
		if alt := collapseSpace(attr(n, "alt")); alt != "" && len(alt) < 300 {
			b.appendText(" " + alt + " ")
		}
		return
	}
	b.flush()
	b.emit(block{kind: blockImage, image: pic, indent: len(b.lists) + b.quote})
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Namespace == "" && strings.EqualFold(a.Key, key) {
			return a.Val
		}
	}
	return ""
}

func collapseSpace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// collapseSpaceKeepEdges collapses whitespace the way HTML lays it out,
// keeping one space at either end where the source had any, so words in
// neighbouring elements do not run together.
func collapseSpaceKeepEdges(s string) string {
	if s == "" {
		return ""
	}
	inner := collapseSpace(s)
	if inner == "" {
		return " "
	}
	if unicode.IsSpace(rune(s[0])) {
		inner = " " + inner
	}
	if unicode.IsSpace(rune(s[len(s)-1])) {
		inner += " "
	}
	return inner
}

// cleanText normalises text for the font: NFC, no control or invisible
// formatting characters, non-breaking spaces as spaces.
func cleanText(s string) string {
	s = norm.NFC.String(s)
	var out strings.Builder
	out.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\n':
			out.WriteRune(r)
		case r == '\t':
			out.WriteString("    ")
		case r == '\u00a0' || r == '\u202f' || r == '\u2007':
			out.WriteByte(' ')
		case r == '\u00ad' || r == '\ufeff' || r == '\ufffd':
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r):
		default:
			out.WriteRune(r)
		}
	}
	return out.String()
}

// scriptSupported is false for a page whose letters are mostly in scripts
// the embedded font lacks. A few foreign words in a Latin page are fine (they
// become "?"); a whole page of them is not worth storing as question marks.
func scriptSupported(doc *document) bool {
	letters, foreign := 0, 0
	count := func(s string) {
		for _, r := range s {
			if !unicode.IsLetter(r) {
				continue
			}
			letters++
			if !unicode.In(r, unicode.Latin, unicode.Greek, unicode.Cyrillic) {
				foreign++
			}
		}
	}
	count(doc.title)
	for _, bl := range doc.blocks {
		for _, r := range bl.runs {
			count(r.text)
		}
	}
	return letters < 50 || foreign*10 < letters*3
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

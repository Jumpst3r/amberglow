// Package zotero parses Zotero RDF/XML exports into a flat list of
// bibliographic items, each with zero or more PDF attachment paths.
//
// Zotero's RDF dialect mixes several namespaces (bib, dc, dcterms, foaf,
// link, prism, z). The parser matches elements by local name only, ignoring
// the namespace, because real-world exports vary in the namespace prefixes
// they bind. An element from an unrelated vocabulary can then match by
// accident, which is acceptable since we only read well-known Zotero element
// names.
package zotero

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/url"
	"sort"
	"strings"

	"github.com/Jumpst3r/amberglow/backend/bibgen"
	"github.com/Jumpst3r/amberglow/backend/oafetch"
)

// Item is a single bibliographic record extracted from a Zotero RDF
// export. AttachmentPaths are URL-decoded paths relative to the RDF
// file's directory (e.g. "files/2/Doe - 2023 - Title.pdf").
type Item struct {
	ID       string
	ItemType string
	Title    string
	// Authors is "Given Family" per author joined by ", ", the way
	// documents.authors holds them. Creators carries the same names split.
	Authors  string
	Creators []Person
	Year     string
	// Date is the publication date as precisely as the export gives it, as
	// ISO ("2015-04-08", "2015-04", "2015"); "" when it has no year.
	Date string
	// AccessDate is when a web page was read ("2021-12-07"): Zotero's
	// accessDate, which its RDF writes as dcterms:dateSubmitted.
	AccessDate string
	Abstract   string
	Venue      string
	Volume     string
	Number     string
	Pages      string
	Publisher  string
	DOI        string
	ArxivID    string
	URL        string
	// Tags are the item's manual tags. Zotero's automatic tags (publisher
	// keywords, often dozens per paper) are left out: imported as library
	// tags they would bury the reader's own.
	Tags []string
	// Collections are the Zotero collection paths ("Thesis/Related work")
	// that hold the item, segments joined by "/".
	Collections     []string
	AttachmentPaths []string
	// CitationKey is the item's pinned citation key: Zotero 7's own field,
	// or the "Citation Key: …" line Better BibTeX writes into Extra.
	CitationKey string
	// Notes are the item's child notes, as the HTML Zotero stores them.
	Notes []string
	// Edition, ISBN, Place and Genre are what a book or report is cited
	// by besides (prism:edition, dc:identifier "ISBN …", the publisher's
	// vcard:locality, z:type).
	Edition string
	ISBN    string
	Place   string
	Genre   string
	// Standalone marks a file added to Zotero with no parent item. Its title
	// is only the file name, so the title and authors are read off the PDF.
	Standalone bool
	// Snapshots are the item's saved copies of web pages (HTML files in the
	// export), for a web page that comes with no PDF.
	Snapshots []Snapshot
	// MissingFiles are the item's stored attachments (PDFs, snapshots) that
	// the export did not include a file for, so the import can say what to
	// re-export. Links to web pages are not files and are never listed.
	MissingFiles []MissingFile
}

// Snapshot is a web page Zotero saved as an HTML file.
type Snapshot struct {
	// Path is relative to the RDF file's directory, like AttachmentPaths.
	Path string
	// Saved is when Zotero took the snapshot ("2021-12-07 09:20:07").
	Saved string
}

// MissingFile is an attachment the export names without carrying its file.
type MissingFile struct {
	Title string
	// Snapshot marks a saved web page rather than a PDF.
	Snapshot bool
}

// Person is one author as Zotero records it.
type Person struct {
	Given  string
	Family string
}

// node is a generic XML element used to walk the RDF document without
// committing to a fixed schema.
type node struct {
	XMLName  xml.Name
	Attrs    []xml.Attr `xml:",any,attr"`
	Children []node     `xml:",any"`
	Text     string     `xml:",chardata"`
}

// The RDF is read whole into a tree of nodes, so its size and the tree's
// memory are bounded: an export made of many tiny elements costs far more as
// a tree than as text, and the worker that parses it runs everyone's imports.
const (
	// maxRDFBytes bounds the export itself. A Zotero RDF of tens of
	// thousands of items is a few tens of megabytes.
	maxRDFBytes = 256 << 20
	// maxTreeBytes bounds the estimated memory of the tree built from it.
	maxTreeBytes = 768 << 20
)

// ErrRDFTooLarge is returned for an export past maxRDFBytes or whose tree
// would pass maxTreeBytes.
var ErrRDFTooLarge = errors.New("the Zotero export is too large to import in one go")

// maxTreeDepth bounds how deeply elements may nest. A Zotero export nests a
// dozen levels; the walkers over the tree recurse, and a deep enough tree
// would overflow the stack and take the worker process down with it.
const maxTreeDepth = 256

// ErrRDFTooDeep is returned for an export whose elements nest past
// maxTreeDepth, which no Zotero export does.
var ErrRDFTooDeep = errors.New("the Zotero export nests too deeply to be a Zotero RDF export")

// Per-node and per-attribute overheads used to estimate a tree's memory: the
// structs themselves, slice headers and growth, and allocator rounding.
const (
	nodeOverhead = 160
	attrOverhead = 64
)

// decodeTree reads one XML document into a node tree, as xml.Decoder.Decode
// into node would, but refuses input past maxInput bytes and a tree whose
// estimated size passes maxTree.
func decodeTree(r io.Reader, maxInput, maxTree int64) (node, error) {
	lr := &limitedReader{r: r, n: maxInput}
	dec := xml.NewDecoder(lr)
	dec.Strict = false
	dec.Entity = xml.HTMLEntity
	var used int64
	charge := func(n int64) error {
		used += n
		if used > maxTree {
			return ErrRDFTooLarge
		}
		return nil
	}
	var stack []*node
	var root node
	haveRoot := false
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			if lr.over {
				return node{}, ErrRDFTooLarge
			}
			return node{}, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			cost := int64(nodeOverhead + len(t.Name.Space) + len(t.Name.Local))
			for _, a := range t.Attr {
				cost += int64(attrOverhead + len(a.Name.Space) + len(a.Name.Local) + len(a.Value))
			}
			if err := charge(cost); err != nil {
				return node{}, err
			}
			n := node{XMLName: t.Name}
			if len(t.Attr) > 0 {
				n.Attrs = t.Attr
			}
			if len(stack) == 0 {
				if haveRoot {
					// Decode stops after the first element; so does this.
					return root, nil
				}
				root, haveRoot = n, true
				stack = append(stack, &root)
				continue
			}
			if len(stack) >= maxTreeDepth {
				return node{}, ErrRDFTooDeep
			}
			parent := stack[len(stack)-1]
			parent.Children = append(parent.Children, n)
			stack = append(stack, &parent.Children[len(parent.Children)-1])
		case xml.EndElement:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			if len(stack) == 0 && haveRoot {
				return root, nil
			}
		case xml.CharData:
			if len(stack) > 0 {
				if err := charge(int64(len(t))); err != nil {
					return node{}, err
				}
				top := stack[len(stack)-1]
				top.Text += string(t)
			}
		}
	}
	if !haveRoot {
		return node{}, io.ErrUnexpectedEOF
	}
	if len(stack) > 0 {
		return node{}, io.ErrUnexpectedEOF
	}
	return root, nil
}

// limitedReader reads at most n bytes and records whether r had more.
type limitedReader struct {
	r    io.Reader
	n    int64
	over bool
}

func (l *limitedReader) Read(p []byte) (int, error) {
	if l.n <= 0 {
		var one [1]byte
		if k, _ := l.r.Read(one[:]); k > 0 {
			l.over = true
			return 0, ErrRDFTooLarge
		}
		return 0, io.EOF
	}
	if int64(len(p)) > l.n {
		p = p[:l.n]
	}
	k, err := l.r.Read(p)
	l.n -= int64(k)
	return k, err
}

func (n node) attr(local string) string {
	for _, a := range n.Attrs {
		if a.Name.Local == local {
			return a.Value
		}
	}
	return ""
}

// findChildren returns the direct children of n whose local name matches
// any of the given names (case-sensitive).
func (n node) findChildren(names ...string) []node {
	out := []node{}
	for _, c := range n.Children {
		for _, name := range names {
			if c.XMLName.Local == name {
				out = append(out, c)
				break
			}
		}
	}
	return out
}

func (n node) firstChild(names ...string) *node {
	for i, c := range n.Children {
		for _, name := range names {
			if c.XMLName.Local == name {
				return &n.Children[i]
			}
		}
	}
	return nil
}

// itemTypes lists the local element names Zotero uses for bibliographic
// records. Anything else at the RDF root (Attachment, Collection, …) is
// handled separately. Memo (a note), Journal, Series and Periodical (the
// containers an item's dcterms:isPartOf points at) are deliberately absent:
// each would otherwise be imported as a paper of its own.
var itemTypes = map[string]bool{
	"Article":         true,
	"Book":            true,
	"BookSection":     true,
	"Document":        true,
	"Letter":          true,
	"Manuscript":      true,
	"Image":           true,
	"Recording":       true,
	"Patent":          true,
	"Report":          true,
	"Thesis":          true,
	"ConferencePaper": true,
	"Data":            true,
}

// Parse reads a Zotero RDF/XML stream and returns every bibliographic
// item it contains. PDF attachments are resolved by following each
// item's link:link references to top-level z:Attachment nodes.
func Parse(r io.Reader) ([]Item, error) {
	root, err := decodeTree(r, maxRDFBytes, maxTreeBytes)
	if err != nil {
		return nil, fmt.Errorf("decode rdf: %w", err)
	}
	if root.XMLName.Local != "RDF" {
		return nil, fmt.Errorf("not an RDF document (root=%q)", root.XMLName.Local)
	}

	// Index attachments (for link:link) and every other about-addressed root
	// node (for the journal an isPartOf rdf:resource points at).
	attachments := map[string]node{}
	byAbout := map[string]node{}
	for _, c := range root.Children {
		about := c.attr("about")
		if about == "" {
			continue
		}
		if c.XMLName.Local == "Attachment" {
			attachments[about] = c
		} else {
			byAbout[about] = c
		}
	}

	var items []Item
	linked := map[string]bool{}
	for _, c := range root.Children {
		if !isBibliographicItem(c) {
			continue
		}
		for _, l := range c.findChildren("link") {
			if ref := l.attr("resource"); ref != "" {
				linked[ref] = true
			}
		}
		it := buildItem(c, attachments, byAbout)
		if it.Title == "" && len(it.AttachmentPaths) == 0 {
			continue
		}
		items = append(items, it)
	}

	// A PDF added to Zotero on its own, with no parent item, is exported as a
	// root-level attachment nothing links to. It is still a paper in the
	// reader's library, so it is imported under its attachment title.
	for _, c := range root.Children {
		if c.XMLName.Local != "Attachment" || linked[c.attr("about")] {
			continue
		}
		path := attachmentPath(c)
		if path == "" {
			continue
		}
		var it Item
		switch {
		case isPDFAttachment(c, path):
			it = Item{ID: c.attr("about"), ItemType: "document", AttachmentPaths: []string{path}, Standalone: true}
		case isSnapshotAttachment(c, path):
			// A web page saved on its own: a web page item in all but name.
			it = Item{ID: c.attr("about"), ItemType: "webpage", Standalone: true, URL: attachmentURL(c),
				AccessDate: bibgen.NormalizeAccessDate(attachmentSaved(c)),
				Snapshots:  []Snapshot{{Path: path, Saved: attachmentSaved(c)}}}
		default:
			continue
		}
		if t := c.firstChild("title"); t != nil {
			title := strings.TrimSpace(t.Text)
			for _, ext := range []string{".pdf", ".html", ".htm"} {
				if strings.HasSuffix(strings.ToLower(title), ext) {
					title = title[:len(title)-len(ext)]
				}
			}
			it.Title = title
		}
		items = append(items, it)
	}

	assignCollections(root, items)
	return items, nil
}

// assignCollections fills each item's Collections from the export's
// z:Collection nodes, which name their members (items and sub-collections)
// with dcterms:hasPart rdf:resource references.
func assignCollections(root node, items []Item) {
	type coll struct {
		title string
		parts []string
	}
	colls := map[string]*coll{}
	isSub := map[string]bool{}
	for _, c := range root.Children {
		if c.XMLName.Local != "Collection" {
			continue
		}
		about := c.attr("about")
		if about == "" {
			continue
		}
		col := &coll{}
		if t := c.firstChild("title"); t != nil {
			// "/" separates levels of a collection path here, so a Zotero
			// name containing one would otherwise split into a tree.
			col.title = strings.ReplaceAll(strings.TrimSpace(t.Text), "/", "-")
		}
		for _, p := range c.findChildren("hasPart") {
			if r := p.attr("resource"); r != "" {
				col.parts = append(col.parts, r)
			}
		}
		colls[about] = col
	}
	for _, col := range colls {
		for _, p := range col.parts {
			if _, ok := colls[p]; ok {
				isSub[p] = true
			}
		}
	}
	index := map[string]int{}
	for i, it := range items {
		if it.ID != "" {
			index[it.ID] = i
		}
	}
	var walk func(about, prefix string, depth int)
	walk = func(about, prefix string, depth int) {
		col := colls[about]
		if col == nil || col.title == "" || depth > maxCollectionDepth {
			return
		}
		path := col.title
		if prefix != "" {
			path = prefix + "/" + col.title
		}
		for _, p := range col.parts {
			if _, ok := colls[p]; ok {
				walk(p, path, depth+1)
				continue
			}
			if i, ok := index[p]; ok {
				items[i].Collections = appendUnique(items[i].Collections, path)
			}
		}
	}
	for about := range colls {
		if !isSub[about] {
			walk(about, "", 1)
		}
	}
	for i := range items {
		sort.Strings(items[i].Collections)
	}
}

// maxCollectionDepth bounds a Zotero tree (and a cyclic export) to the depth
// the library itself supports.
const maxCollectionDepth = 8

func appendUnique(list []string, v string) []string {
	for _, x := range list {
		if x == v {
			return list
		}
	}
	return append(list, v)
}

// isBibliographicItem decides whether a root-level RDF child represents a
// citable record. Modern Zotero exports serialise types that don't have a
// dedicated bib: element (preprint, webpage, blogPost…) as plain
// rdf:Description nodes carrying a z:itemType child; older exports use
// the bib:* / z:* tags listed in itemTypes.
func isBibliographicItem(c node) bool {
	if itemTypes[c.XMLName.Local] {
		return true
	}
	if c.XMLName.Local == "Description" {
		if t := c.firstChild("itemType"); t != nil {
			tt := strings.TrimSpace(t.Text)
			return tt != "" && tt != "attachment" && tt != "collection" && tt != "note"
		}
	}
	return false
}

func buildItem(n node, attachments, byAbout map[string]node) Item {
	it := Item{
		ID:       n.attr("about"),
		ItemType: n.XMLName.Local,
	}
	if t := n.firstChild("itemType"); t != nil {
		it.ItemType = strings.TrimSpace(t.Text)
	}
	if t := n.firstChild("title"); t != nil {
		it.Title = strings.TrimSpace(t.Text)
	}
	if t := n.firstChild("abstract"); t != nil {
		it.Abstract = strings.TrimSpace(t.Text)
	}
	if t := n.firstChild("date"); t != nil {
		it.Year = extractYear(strings.TrimSpace(t.Text))
		it.Date = bibgen.NormalizeDate(t.Text)
	}
	if t := n.firstChild("dateSubmitted"); t != nil {
		it.AccessDate = bibgen.NormalizeAccessDate(t.Text)
	}

	// Authors: <bib:authors><rdf:Seq><rdf:li><foaf:Person>…</…>
	if a := n.firstChild("authors"); a != nil {
		var names []string
		walkPersons(*a, func(given, surname string) {
			given, surname = strings.TrimSpace(given), strings.TrimSpace(surname)
			full := strings.TrimSpace(given + " " + surname)
			if full != "" {
				names = append(names, full)
				it.Creators = append(it.Creators, Person{Given: given, Family: surname})
			}
		})
		it.Authors = strings.Join(names, ", ")
	}

	// Venue: dcterms:isPartOf -> bib:Journal/Series/Periodical -> dc:title,
	// either inline or (for a journal with an ISSN) as an rdf:resource
	// pointer to a root-level bib:Journal. Volume and issue live on that
	// container.
	for _, part := range n.findChildren("isPartOf") {
		container := part
		if ref := part.attr("resource"); ref != "" {
			if target, ok := byAbout[ref]; ok {
				container = node{Children: []node{target}}
			}
		}
		if it.Venue == "" {
			it.Venue = extractVenueTitle(container)
		}
		for _, c := range container.Children {
			if v := c.firstChild("volume"); v != nil && it.Volume == "" {
				it.Volume = strings.TrimSpace(v.Text)
			}
			if v := c.firstChild("number"); v != nil && it.Number == "" {
				it.Number = strings.TrimSpace(v.Text)
			}
		}
	}
	if it.Venue == "" {
		// A conference paper names its conference under bib:presentedAt.
		if p := n.firstChild("presentedAt"); p != nil {
			it.Venue = extractVenueTitle(*p)
		}
	}
	if v := n.firstChild("volume"); v != nil && it.Volume == "" {
		it.Volume = strings.TrimSpace(v.Text)
	}
	if v := n.firstChild("number"); v != nil && it.Number == "" {
		it.Number = strings.TrimSpace(v.Text)
	}
	if v := n.firstChild("pages"); v != nil {
		it.Pages = strings.TrimSpace(v.Text)
	}
	if v := n.firstChild("edition"); v != nil {
		it.Edition = strings.TrimSpace(v.Text)
	}
	// z:type only: rdf:type and dc:type say other things.
	for _, v := range n.findChildren("type") {
		if v.XMLName.Space == "http://www.zotero.org/namespaces/export#" {
			it.Genre = strings.TrimSpace(v.Text)
			break
		}
	}
	for _, ident := range n.findChildren("identifier") {
		v := strings.TrimSpace(ident.Text)
		if isbn, ok := strings.CutPrefix(v, "ISBN "); ok && it.ISBN == "" {
			it.ISBN = strings.TrimSpace(isbn)
		}
	}
	if p := n.firstChild("publisher"); p != nil {
		walkNamed(*p, "locality", func(s string) {
			if it.Place == "" {
				it.Place = s
			}
		})
		var name string
		walkNamed(*p, "name", func(s string) {
			if name == "" {
				name = s
			}
		})
		if name == "" {
			name = strings.TrimSpace(p.Text)
		}
		it.Publisher = name
	}

	// DOI: prism:doi, or dc:identifier as "DOI 10.…" — plain text in most
	// exports, wrapped in rdf:value in some — or a "DOI: 10.…" line in the
	// Extra field (dc:description), where Zotero keeps it for item types
	// with no DOI field of their own.
	if d := n.firstChild("doi"); d != nil {
		it.DOI = strings.TrimSpace(d.Text)
	}
	for _, ident := range n.findChildren("identifier") {
		if it.DOI != "" {
			break
		}
		v := strings.TrimSpace(ident.Text)
		if v == "" {
			v = findValueText(ident)
		}
		if doi, ok := cutDOIPrefix(v); ok {
			it.DOI = doi
		}
	}
	extra := ""
	if d := n.firstChild("description"); d != nil {
		extra = d.Text
	}
	if it.DOI == "" && extra != "" {
		for _, line := range strings.Split(extra, "\n") {
			if doi, ok := cutDOIPrefix(strings.TrimSpace(line)); ok {
				it.DOI = doi
				break
			}
		}
	}
	it.DOI = normalizeDOI(it.DOI)

	// URL via dc:identifier > dcterms:URI > rdf:value
	for _, ident := range n.findChildren("identifier") {
		if uri := ident.firstChild("URI"); uri != nil {
			if v := uri.firstChild("value"); v != nil && it.URL == "" {
				it.URL = strings.TrimSpace(v.Text)
			}
		}
	}

	// Tags: dc:subject as text is a manual tag; dc:subject > z:AutomaticTag
	// is an automatic one, which is skipped (see Item.Tags).
	for _, s := range n.findChildren("subject") {
		if s.firstChild("AutomaticTag") != nil {
			continue
		}
		text := strings.TrimSpace(s.Text)
		if text == "" {
			text = findValueText(s)
		}
		if text != "" {
			it.Tags = appendUnique(it.Tags, text)
		}
	}

	// Citation key: Zotero 7's citationKey field, else Better BibTeX's
	// "Citation Key: …" line in Extra.
	if k := n.firstChild("citationKey"); k != nil {
		it.CitationKey = strings.TrimSpace(k.Text)
	}
	if it.CitationKey == "" && extra != "" {
		for _, line := range strings.Split(extra, "\n") {
			line = strings.TrimSpace(line)
			if v, ok := cutFieldPrefix(line, "citation key:"); ok {
				it.CitationKey = v
				break
			}
		}
	}

	// Child notes: dcterms:isReferencedBy points at a root-level bib:Memo
	// whose rdf:value holds the note's HTML.
	for _, ref := range n.findChildren("isReferencedBy") {
		memo, ok := byAbout[ref.attr("resource")]
		if !ok || memo.XMLName.Local != "Memo" {
			continue
		}
		if v := memo.firstChild("value"); v != nil {
			if html := strings.TrimSpace(v.Text); html != "" {
				it.Notes = append(it.Notes, html)
			}
		}
	}

	// arXiv id: the URL of a preprint, an archive id, or the Extra field.
	for _, src := range []string{it.URL, it.ID, extra, it.DOI} {
		if id := oafetch.ArxivID(src); id != "" {
			it.ArxivID = id
			break
		}
	}
	if it.ArxivID == "" {
		if a := n.firstChild("archiveID"); a != nil {
			it.ArxivID = oafetch.ArxivID(a.Text)
		}
	}

	// Attachments: each <link:link rdf:resource="#item_42"/> dereferences
	// to a top-level <z:Attachment rdf:about="#item_42">. We pick those
	// whose link:type is application/pdf (or whose path ends in .pdf).
	for _, l := range n.findChildren("link") {
		ref := l.attr("resource")
		if ref == "" {
			continue
		}
		att, ok := attachments[ref]
		if !ok {
			continue
		}
		path := attachmentPath(att)
		if path == "" {
			if isStoredFile(att) {
				it.MissingFiles = append(it.MissingFiles, MissingFile{Title: attachmentTitle(att), Snapshot: isSnapshotType(att)})
			}
			continue
		}
		switch {
		case isPDFAttachment(att, path):
			it.AttachmentPaths = append(it.AttachmentPaths, path)
		case isSnapshotAttachment(att, path):
			it.Snapshots = append(it.Snapshots, Snapshot{Path: path, Saved: attachmentSaved(att)})
		}
	}

	return it
}

func walkPersons(n node, emit func(given, surname string)) {
	if n.XMLName.Local == "Person" {
		var given, surname string
		if g := n.firstChild("givenName"); g != nil {
			given = g.Text
		}
		if s := n.firstChild("surname"); s != nil {
			surname = s.Text
		}
		emit(given, surname)
		return
	}
	for _, c := range n.Children {
		walkPersons(c, emit)
	}
}

func extractVenueTitle(part node) string {
	// Either inline (<dcterms:isPartOf><bib:Journal>…<dc:title/>) or by
	// rdf:resource pointer (rare). We only handle the inline case since
	// it is what Zotero exports.
	for _, c := range part.Children {
		if t := c.firstChild("title"); t != nil {
			if s := strings.TrimSpace(t.Text); s != "" {
				return s
			}
		}
	}
	if t := part.firstChild("title"); t != nil {
		return strings.TrimSpace(t.Text)
	}
	return ""
}

func findValueText(n node) string {
	if v := n.firstChild("value"); v != nil {
		return strings.TrimSpace(v.Text)
	}
	for _, c := range n.Children {
		if v := findValueText(c); v != "" {
			return v
		}
	}
	return ""
}

// attachmentPath returns the URL-decoded path stored on a z:Attachment
// node. Recent Zotero versions emit <z:path rdf:resource="files/…"/>;
// older exports use a bare <rdf:resource …/> child or carry the path on
// the Attachment element itself.
func attachmentPath(att node) string {
	if p := att.firstChild("path"); p != nil {
		if r := p.attr("resource"); r != "" {
			return decodePath(r)
		}
		if s := strings.TrimSpace(p.Text); s != "" {
			return decodePath(s)
		}
	}
	for _, c := range att.Children {
		if c.XMLName.Local == "resource" {
			if r := c.attr("resource"); r != "" {
				return decodePath(r)
			}
		}
	}
	if r := att.attr("resource"); r != "" {
		return decodePath(r)
	}
	return ""
}

func decodePath(p string) string {
	if dec, err := url.PathUnescape(p); err == nil {
		return dec
	}
	return p
}

func isPDFAttachment(att node, path string) bool {
	if t := att.firstChild("type"); t != nil {
		if strings.Contains(strings.ToLower(t.Text), "pdf") {
			return true
		}
	}
	return strings.HasSuffix(strings.ToLower(path), ".pdf")
}

// extractYear pulls a 4-digit year from a free-form Zotero date string
// ("2023", "2023-04-15", "April 2023", …). Returns "" if none found.
func extractYear(s string) string {
	for i := 0; i+4 <= len(s); i++ {
		w := s[i : i+4]
		if isFourDigitYear(w) {
			return w
		}
	}
	return ""
}

func isFourDigitYear(s string) bool {
	if len(s) != 4 {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s[0] == '1' || s[0] == '2'
}

// walkNamed calls emit with the trimmed text of every descendant of n named
// local.
func walkNamed(n node, local string, emit func(string)) {
	for _, c := range n.Children {
		if c.XMLName.Local == local {
			if t := strings.TrimSpace(c.Text); t != "" {
				emit(t)
			}
		}
		walkNamed(c, local, emit)
	}
}

// cutDOIPrefix reads "DOI 10.…", "DOI: 10.…" or a doi.org URL.
func cutDOIPrefix(v string) (string, bool) {
	v = strings.TrimSpace(v)
	lower := strings.ToLower(v)
	for _, p := range []string{"doi:", "doi ", "https://doi.org/", "http://doi.org/", "https://dx.doi.org/", "http://dx.doi.org/"} {
		if strings.HasPrefix(lower, p) {
			d := strings.TrimSpace(v[len(p):])
			d = strings.TrimSpace(strings.TrimPrefix(d, ":"))
			if strings.HasPrefix(d, "10.") {
				return d, true
			}
		}
	}
	return "", false
}

// normalizeDOI strips a resolver prefix and lower-cases, the form the DOI
// column and the duplicate check compare on.
func normalizeDOI(d string) string {
	d = strings.TrimSpace(d)
	if d == "" {
		return ""
	}
	if c, ok := cutDOIPrefix(d); ok {
		d = c
	}
	return strings.ToLower(d)
}

// cutFieldPrefix reads "Field: value" lines, matching the field name without
// regard to case.
func cutFieldPrefix(line, prefix string) (string, bool) {
	if len(line) < len(prefix) || !strings.EqualFold(line[:len(prefix)], prefix) {
		return "", false
	}
	v := strings.TrimSpace(line[len(prefix):])
	return v, v != ""
}

// Zotero's attachment link modes: a file stored in the library (imported
// from disk or downloaded from a URL), a file linked where it lies on disk,
// and a plain link to a web page.
const (
	linkModeImportedFile = "0"
	linkModeImportedURL  = "1"
	linkModeLinkedFile   = "2"
	linkModeLinkedURL    = "3"
)

// isStoredFile reports whether an attachment with no path in the export
// stands for a file (a PDF or snapshot the export should have carried)
// rather than a link to a web page. Older exports omit z:linkMode, so a
// file is then recognised by its content type or by a file-like title.
func isStoredFile(att node) bool {
	mode := ""
	if m := att.firstChild("linkMode"); m != nil {
		mode = strings.TrimSpace(m.Text)
	}
	switch mode {
	case linkModeImportedFile, linkModeImportedURL, linkModeLinkedFile:
		return true
	case linkModeLinkedURL:
		return false
	}
	if t := att.firstChild("type"); t != nil {
		mime := strings.ToLower(strings.TrimSpace(t.Text))
		if strings.Contains(mime, "pdf") || strings.Contains(mime, "html") {
			return true
		}
	}
	title := strings.ToLower(attachmentTitle(att))
	return strings.HasSuffix(title, ".pdf") || strings.HasSuffix(title, ".html") ||
		strings.Contains(title, "full text pdf") || title == "snapshot"
}

func attachmentTitle(att node) string {
	if t := att.firstChild("title"); t != nil {
		if s := strings.TrimSpace(t.Text); s != "" {
			return s
		}
	}
	return "Untitled attachment"
}

// isSnapshotAttachment reports a saved web page: an HTML file.
func isSnapshotAttachment(att node, path string) bool {
	if isSnapshotType(att) {
		return true
	}
	p := strings.ToLower(path)
	return strings.HasSuffix(p, ".html") || strings.HasSuffix(p, ".htm")
}

func isSnapshotType(att node) bool {
	if t := att.firstChild("type"); t != nil {
		return strings.Contains(strings.ToLower(t.Text), "html")
	}
	return strings.EqualFold(attachmentTitle(att), "snapshot")
}

// attachmentURL is the page an attachment was saved from.
func attachmentURL(att node) string {
	for _, ident := range att.findChildren("identifier") {
		if uri := ident.firstChild("URI"); uri != nil {
			if v := uri.firstChild("value"); v != nil {
				return strings.TrimSpace(v.Text)
			}
		}
	}
	return ""
}

// attachmentSaved is when Zotero stored the attachment.
func attachmentSaved(att node) string {
	if d := att.firstChild("dateSubmitted"); d != nil {
		return strings.TrimSpace(d.Text)
	}
	return ""
}

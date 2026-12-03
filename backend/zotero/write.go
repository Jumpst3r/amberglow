package zotero

import (
	"bufio"
	"encoding/xml"
	"fmt"
	"io"
	"net/url"
	"sort"
	"strings"
)

// The writer half of this package: a library rendered as the Zotero RDF
// dialect Zotero itself exports ("Zotero RDF" with "Export Files"), so the
// account export can be opened by Zotero and imported back into this app by
// the parser above. Every element written here is one Parse reads; the round
// trip is pinned by write_test.go.

// SidecarFile is the account export's full-fidelity JSON, written next to
// the RDF. The import reads the highlights back from it.
const SidecarFile = "amberglow.json"

// HighlightsNoteMarker marks the note the account export writes from a
// paper's highlights, so a Zotero user sees them. When the import restores
// the highlights themselves from SidecarFile it leaves that note out, so they
// do not come back twice.
const HighlightsNoteMarker = `data-amberglow="highlights"`

// ExportItem is one paper as the account export writes it.
type ExportItem struct {
	// Key identifies the item inside the file (rdf:about "#item_<Key>").
	// The account export uses the document id, which is what lets the
	// sidecar JSON's highlights find their paper again on re-import.
	Key string
	// ItemType is a Zotero item type: journalArticle, conferencePaper,
	// preprint, document, …
	ItemType  string
	Title     string
	Creators  []Person
	Abstract  string
	Date      string
	Venue     string
	Volume    string
	Number    string
	Pages     string
	Publisher string
	DOI       string
	URL       string
	// AccessDate is when a web page was read ("2021-12-07"): Zotero's
	// accessDate, written as dcterms:dateSubmitted as Zotero does.
	AccessDate  string
	CitationKey string
	// What a work that is not a paper is cited by besides: a book's
	// edition, ISBN and place, a report's or thesis's type, the meeting a
	// talk was given at.
	Edition string
	ISBN    string
	Place   string
	Genre   string
	Event   string
	Tags    []string
	// Notes are child notes, as HTML.
	Notes []string
	// Attachment is the paper's PDF inside the archive, nil when it has none.
	Attachment *ExportAttachment
	// CollectionKeys are the ExportCollection keys holding the item.
	CollectionKeys []string
}

// ExportAttachment is a file stored next to the RDF.
type ExportAttachment struct {
	// Path is relative to the RDF file, slash-separated and unescaped
	// ("files/<id>/Paper.pdf").
	Path     string
	Title    string
	MimeType string
}

// ExportCollection is one node of the collection tree.
type ExportCollection struct {
	Key       string
	Name      string
	ParentKey string
}

const rdfHeader = `<rdf:RDF
 xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"
 xmlns:z="http://www.zotero.org/namespaces/export#"
 xmlns:dcterms="http://purl.org/dc/terms/"
 xmlns:bib="http://purl.org/net/biblio#"
 xmlns:foaf="http://xmlns.com/foaf/0.1/"
 xmlns:link="http://purl.org/rss/1.0/modules/link/"
 xmlns:dc="http://purl.org/dc/elements/1.1/"
 xmlns:prism="http://prismstandard.org/namespaces/1.2/basic/"
 xmlns:vcard="http://nwalsh.com/rdf/vCard#">
`

// WriteRDF renders items and collections as a Zotero RDF document.
func WriteRDF(w io.Writer, items []ExportItem, collections []ExportCollection) error {
	bw := bufio.NewWriter(w)
	x := &rdfWriter{w: bw}
	x.raw(xml.Header)
	x.raw(rdfHeader)

	for _, it := range items {
		x.item(it)
	}
	x.collections(items, collections)

	x.raw("</rdf:RDF>\n")
	if x.err != nil {
		return x.err
	}
	return bw.Flush()
}

type rdfWriter struct {
	w   *bufio.Writer
	err error
}

func (x *rdfWriter) raw(s string) {
	if x.err == nil {
		_, x.err = x.w.WriteString(s)
	}
}

func (x *rdfWriter) escaped(s string) {
	if x.err == nil {
		x.err = xml.EscapeText(x.w, []byte(s))
	}
}

// text writes <tag>value</tag> at indent, skipping an empty value.
func (x *rdfWriter) text(indent, tag, value string) {
	if strings.TrimSpace(value) == "" {
		return
	}
	x.raw(indent + "<" + tag + ">")
	x.escaped(value)
	x.raw("</" + tag + ">\n")
}

// ref writes <tag rdf:resource="target"/>.
func (x *rdfWriter) ref(indent, tag, target string) {
	x.raw(indent + "<" + tag + ` rdf:resource="`)
	x.escaped(target)
	x.raw("\"/>\n")
}

func itemAbout(key string) string       { return "#item_" + key }
func attachmentAbout(key string) string { return "#item_" + key + "_pdf" }
func noteAbout(key string, i int) string {
	return fmt.Sprintf("#item_%s_note_%d", key, i+1)
}
func collectionAbout(key string) string { return "#collection_" + key }

// elementFor picks the RDF element Zotero uses for an item type. Types
// without a bib: element of their own are written the way Zotero writes
// them: an rdf:Description carrying a z:itemType.
func elementFor(itemType string) string {
	switch itemType {
	case "journalArticle", "conferencePaper", "magazineArticle", "newspaperArticle":
		return "bib:Article"
	case "book":
		return "bib:Book"
	case "bookSection":
		return "bib:BookSection"
	case "thesis":
		return "bib:Thesis"
	case "report":
		return "bib:Report"
	case "document", "webpage", "blogPost", "forumPost":
		return "bib:Document"
	default:
		return "rdf:Description"
	}
}

// periodical marks the item types whose number is an issue of the
// journal, magazine or proceedings they are in.
var periodical = map[string]bool{
	"journalArticle": true, "conferencePaper": true, "magazineArticle": true, "newspaperArticle": true,
}

// presentedVenue is the meeting a conference paper or a talk names in
// bib:presentedAt.
func presentedVenue(itemType, venue string) string {
	if itemType == "conferencePaper" || itemType == "presentation" {
		return venue
	}
	return ""
}

// webContainer is the element Zotero files a web item's site under.
var webContainer = map[string]string{
	"webpage":   "z:Website",
	"blogPost":  "z:Blog",
	"forumPost": "z:Forum",
}

func (x *rdfWriter) item(it ExportItem) {
	itemType := it.ItemType
	if itemType == "" {
		itemType = "document"
	}
	el := elementFor(itemType)
	x.raw("    <" + el + ` rdf:about="`)
	x.escaped(itemAbout(it.Key))
	x.raw("\">\n")
	x.text("        ", "z:itemType", itemType)

	if site := webContainer[itemType]; site != "" && it.Venue != "" {
		// A web page names its site, a blog post its blog and a forum post
		// its forum, each in Zotero's own container element.
		x.raw("        <dcterms:isPartOf>\n")
		x.raw("            <" + site + ">\n")
		x.text("                ", "dc:title", it.Venue)
		x.raw("            </" + site + ">\n")
		x.raw("        </dcterms:isPartOf>\n")
	} else if (it.Venue != "" && itemType != "presentation") || it.Volume != "" || (it.Number != "" && periodical[itemType]) {
		container := "bib:Journal"
		if itemType == "conferencePaper" {
			container = "bib:Proceedings"
		}
		x.raw("        <dcterms:isPartOf>\n")
		x.raw("            <" + container + ">\n")
		x.text("                ", "prism:volume", it.Volume)
		if periodical[itemType] {
			x.text("                ", "prism:number", it.Number)
		}
		x.text("                ", "dc:title", it.Venue)
		x.raw("            </" + container + ">\n")
		x.raw("        </dcterms:isPartOf>\n")
	}
	if meeting := firstNonEmpty(it.Event, presentedVenue(itemType, it.Venue)); meeting != "" {
		x.raw("        <bib:presentedAt>\n            <bib:Conference>\n")
		x.text("                ", "dc:title", meeting)
		x.raw("            </bib:Conference>\n        </bib:presentedAt>\n")
	}
	if it.Publisher != "" || it.Place != "" {
		// Zotero keeps the place with the publisher, as its address.
		x.raw("        <dc:publisher>\n            <foaf:Organization>\n")
		if it.Place != "" {
			x.raw("                <vcard:adr>\n                    <vcard:Address>\n")
			x.text("                       ", "vcard:locality", it.Place)
			x.raw("                    </vcard:Address>\n                </vcard:adr>\n")
		}
		x.text("                ", "foaf:name", it.Publisher)
		x.raw("            </foaf:Organization>\n        </dc:publisher>\n")
	}
	// A report's, standard's or patent's number is its own, not an issue of
	// a container.
	if !periodical[itemType] {
		x.text("        ", "prism:number", it.Number)
	}
	x.text("        ", "prism:edition", it.Edition)
	x.text("        ", "z:type", it.Genre)
	if it.ISBN != "" {
		x.text("        ", "dc:identifier", "ISBN "+it.ISBN)
	}
	if len(it.Creators) > 0 {
		x.raw("        <bib:authors>\n            <rdf:Seq>\n")
		for _, p := range it.Creators {
			if strings.TrimSpace(p.Given+p.Family) == "" {
				continue
			}
			x.raw("                <rdf:li>\n                    <foaf:Person>\n")
			x.text("                        ", "foaf:surname", p.Family)
			x.text("                        ", "foaf:givenName", p.Given)
			x.raw("                    </foaf:Person>\n                </rdf:li>\n")
		}
		x.raw("            </rdf:Seq>\n        </bib:authors>\n")
	}
	if it.Attachment != nil {
		x.ref("        ", "link:link", attachmentAbout(it.Key))
	}
	for i := range it.Notes {
		x.ref("        ", "dcterms:isReferencedBy", noteAbout(it.Key, i))
	}
	for _, t := range it.Tags {
		x.text("        ", "dc:subject", t)
	}
	x.text("        ", "dc:title", it.Title)
	x.text("        ", "dcterms:abstract", it.Abstract)
	x.text("        ", "dc:date", it.Date)
	x.text("        ", "bib:pages", it.Pages)
	if it.DOI != "" {
		x.text("        ", "dc:identifier", "DOI "+it.DOI)
	}
	if it.URL != "" {
		x.raw("        <dc:identifier>\n            <dcterms:URI>\n")
		x.text("                ", "rdf:value", it.URL)
		x.raw("            </dcterms:URI>\n        </dc:identifier>\n")
	}
	x.text("        ", "dcterms:dateSubmitted", it.AccessDate)
	if it.CitationKey != "" {
		// Zotero 7's own field, and the Better BibTeX line in Extra that
		// older Zotero versions keep when they do not know the field.
		x.text("        ", "z:citationKey", it.CitationKey)
		x.text("        ", "dc:description", "Citation Key: "+it.CitationKey)
	}
	x.raw("    </" + el + ">\n")

	if a := it.Attachment; a != nil {
		x.raw(`    <z:Attachment rdf:about="`)
		x.escaped(attachmentAbout(it.Key))
		x.raw("\">\n")
		x.text("        ", "z:itemType", "attachment")
		x.ref("        ", "rdf:resource", escapePath(a.Path))
		x.text("        ", "dc:title", firstNonEmpty(a.Title, "Full Text PDF"))
		x.text("        ", "z:linkMode", "1")
		x.text("        ", "link:type", firstNonEmpty(a.MimeType, "application/pdf"))
		x.raw("    </z:Attachment>\n")
	}
	for i, n := range it.Notes {
		x.raw(`    <bib:Memo rdf:about="`)
		x.escaped(noteAbout(it.Key, i))
		x.raw("\">\n")
		x.text("        ", "rdf:value", n)
		x.raw("    </bib:Memo>\n")
	}
}

// collections writes the tree. A collection names its items and its
// sub-collections with dcterms:hasPart, which is how Parse rebuilds paths.
func (x *rdfWriter) collections(items []ExportItem, cols []ExportCollection) {
	known := map[string]bool{}
	for _, c := range cols {
		known[c.Key] = true
	}
	members := map[string][]string{}
	for _, it := range items {
		for _, k := range it.CollectionKeys {
			if known[k] {
				members[k] = append(members[k], itemAbout(it.Key))
			}
		}
	}
	children := map[string][]string{}
	for _, c := range cols {
		if c.ParentKey != "" && known[c.ParentKey] {
			children[c.ParentKey] = append(children[c.ParentKey], collectionAbout(c.Key))
		}
	}
	sorted := append([]ExportCollection(nil), cols...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Key < sorted[j].Key })
	for _, c := range sorted {
		x.raw(`    <z:Collection rdf:about="`)
		x.escaped(collectionAbout(c.Key))
		x.raw("\">\n")
		x.text("        ", "dc:title", c.Name)
		for _, ref := range children[c.Key] {
			x.ref("        ", "dcterms:hasPart", ref)
		}
		for _, ref := range members[c.Key] {
			x.ref("        ", "dcterms:hasPart", ref)
		}
		x.raw("    </z:Collection>\n")
	}
}

// escapePath percent-encodes each segment of a relative path the way Zotero
// writes attachment paths; Parse decodes it with url.PathUnescape.
func escapePath(p string) string {
	segs := strings.Split(p, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return strings.Join(segs, "/")
}

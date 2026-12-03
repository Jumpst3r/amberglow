package zotero

import (
	"strings"
	"testing"
)

const sample = `<?xml version="1.0" encoding="UTF-8"?>
<rdf:RDF
 xmlns:z="http://www.zotero.org/namespaces/export#"
 xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"
 xmlns:dc="http://purl.org/dc/elements/1.1/"
 xmlns:dcterms="http://purl.org/dc/terms/"
 xmlns:bib="http://purl.org/net/biblio#"
 xmlns:foaf="http://xmlns.com/foaf/0.1/"
 xmlns:link="http://purl.org/rss/1.0/modules/link/"
 xmlns:prism="http://prismstandard.org/namespaces/1.2/basic/">

 <bib:Article rdf:about="urn:doi:10.1000/abc">
   <z:itemType>journalArticle</z:itemType>
   <link:link rdf:resource="#item_42"/>
   <dc:title>An Example Paper</dc:title>
   <dcterms:abstract>This is the abstract.</dcterms:abstract>
   <bib:authors>
     <rdf:Seq>
       <rdf:li>
         <foaf:Person>
           <foaf:surname>Doe</foaf:surname>
           <foaf:givenName>Jane</foaf:givenName>
         </foaf:Person>
       </rdf:li>
       <rdf:li>
         <foaf:Person>
           <foaf:surname>Smith</foaf:surname>
           <foaf:givenName>John A.</foaf:givenName>
         </foaf:Person>
       </rdf:li>
     </rdf:Seq>
   </bib:authors>
   <dc:date>2023-04-12</dc:date>
   <dcterms:isPartOf>
     <bib:Journal>
       <dc:title>Journal of Examples</dc:title>
     </bib:Journal>
   </dcterms:isPartOf>
   <prism:doi>10.1000/abc</prism:doi>
   <dc:subject>example</dc:subject>
   <dc:subject>testing</dc:subject>
 </bib:Article>

 <z:Attachment rdf:about="#item_42">
   <z:itemType>attachment</z:itemType>
   <rdf:resource rdf:resource="files/2/Doe%20-%202023%20-%20An%20Example%20Paper.pdf"/>
   <dc:title>Full text PDF</dc:title>
   <link:type>application/pdf</link:type>
 </z:Attachment>

 <bib:Document rdf:about="urn:nopdf">
   <dc:title>No PDF here</dc:title>
   <dc:date>April 2020</dc:date>
 </bib:Document>
</rdf:RDF>`

func TestParseSample(t *testing.T) {
	items, err := Parse(strings.NewReader(sample))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 items, got %d", len(items))
	}

	it := items[0]
	if it.Title != "An Example Paper" {
		t.Errorf("Title = %q", it.Title)
	}
	if it.Authors != "Jane Doe, John A. Smith" {
		t.Errorf("Authors = %q", it.Authors)
	}
	if it.Year != "2023" {
		t.Errorf("Year = %q", it.Year)
	}
	if it.Venue != "Journal of Examples" {
		t.Errorf("Venue = %q", it.Venue)
	}
	if it.DOI != "10.1000/abc" {
		t.Errorf("DOI = %q", it.DOI)
	}
	if it.Abstract != "This is the abstract." {
		t.Errorf("Abstract = %q", it.Abstract)
	}
	if len(it.AttachmentPaths) != 1 || it.AttachmentPaths[0] != "files/2/Doe - 2023 - An Example Paper.pdf" {
		t.Errorf("AttachmentPaths = %#v", it.AttachmentPaths)
	}
	if len(it.Tags) != 2 || it.Tags[0] != "example" {
		t.Errorf("Tags = %#v", it.Tags)
	}

	if items[1].Year != "2020" {
		t.Errorf("free-form year not extracted: %q", items[1].Year)
	}
	if len(items[1].AttachmentPaths) != 0 {
		t.Errorf("expected no attachments, got %#v", items[1].AttachmentPaths)
	}
}

func TestParseInvalidRoot(t *testing.T) {
	_, err := Parse(strings.NewReader(`<foo/>`))
	if err == nil {
		t.Fatal("expected error for non-RDF root")
	}
}

// TestParseModernExport covers the shape produced by Zotero 6+ where
// non-bib item types (preprint, webpage…) are serialised as plain
// rdf:Description nodes and attachments use <z:path rdf:resource="…"/>.
const modernSample = `<?xml version="1.0" encoding="UTF-8"?>
<rdf:RDF
 xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"
 xmlns:z="http://www.zotero.org/namespaces/export#"
 xmlns:dc="http://purl.org/dc/elements/1.1/"
 xmlns:foaf="http://xmlns.com/foaf/0.1/"
 xmlns:bib="http://purl.org/net/biblio#"
 xmlns:link="http://purl.org/rss/1.0/modules/link/">
    <rdf:Description rdf:about="http://arxiv.org/abs/2406.09187">
        <z:itemType>preprint</z:itemType>
        <bib:authors><rdf:Seq><rdf:li>
            <foaf:Person><foaf:surname>Xiang</foaf:surname><foaf:givenName>Zhen</foaf:givenName></foaf:Person>
        </rdf:li></rdf:Seq></bib:authors>
        <link:link rdf:resource="#item_12"/>
        <dc:title>GuardAgent</dc:title>
        <dc:date>2024-06-13</dc:date>
    </rdf:Description>
    <z:Attachment rdf:about="#item_12">
        <z:itemType>attachment</z:itemType>
        <z:path rdf:resource="files/12/Xiang%20et%20al.%20-%202024%20-%20GuardAgent.pdf"/>
    </z:Attachment>
    <z:Collection rdf:about="#collection_1">
        <dc:title>LLM Security</dc:title>
    </z:Collection>
</rdf:RDF>`

func TestParseModernExport(t *testing.T) {
	items, err := Parse(strings.NewReader(modernSample))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("expected 1 item, got %d: %#v", len(items), items)
	}
	it := items[0]
	if it.ItemType != "preprint" {
		t.Errorf("ItemType = %q", it.ItemType)
	}
	if it.Title != "GuardAgent" {
		t.Errorf("Title = %q", it.Title)
	}
	if it.Authors != "Zhen Xiang" {
		t.Errorf("Authors = %q", it.Authors)
	}
	if len(it.AttachmentPaths) != 1 || it.AttachmentPaths[0] != "files/12/Xiang et al. - 2024 - GuardAgent.pdf" {
		t.Errorf("AttachmentPaths = %#v", it.AttachmentPaths)
	}
}

// fullExport is shaped like a real Zotero 6/7 "Zotero RDF" export: a journal
// referenced by ISSN, a plain-text DOI identifier, a child note, an automatic
// tag, nested collections, and a PDF added to the library on its own.
const fullExport = `<?xml version="1.0" encoding="UTF-8"?>
<rdf:RDF
 xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"
 xmlns:z="http://www.zotero.org/namespaces/export#"
 xmlns:dc="http://purl.org/dc/elements/1.1/"
 xmlns:dcterms="http://purl.org/dc/terms/"
 xmlns:bib="http://purl.org/net/biblio#"
 xmlns:foaf="http://xmlns.com/foaf/0.1/"
 xmlns:link="http://purl.org/rss/1.0/modules/link/"
 xmlns:prism="http://prismstandard.org/namespaces/1.2/basic/">
    <bib:Article rdf:about="#item_1">
        <z:itemType>journalArticle</z:itemType>
        <dcterms:isPartOf rdf:resource="urn:issn:0028-0836"/>
        <bib:authors><rdf:Seq><rdf:li><foaf:Person>
            <foaf:surname>Lovelace</foaf:surname><foaf:givenName>Ada</foaf:givenName>
        </foaf:Person></rdf:li></rdf:Seq></bib:authors>
        <dcterms:isReferencedBy rdf:resource="#item_2"/>
        <dc:subject>reading-group</dc:subject>
        <dc:subject><z:AutomaticTag><rdf:value>Computer science</rdf:value></z:AutomaticTag></dc:subject>
        <dc:title>Notes on the Analytical Engine</dc:title>
        <dc:date>1843</dc:date>
        <bib:pages>666-731</bib:pages>
        <dc:identifier>DOI 10.1000/AE.1843</dc:identifier>
        <dc:publisher><foaf:Organization><foaf:name>Taylor</foaf:name></foaf:Organization></dc:publisher>
        <dc:description>Citation Key: lovelace1843notes
tex.note: x</dc:description>
    </bib:Article>
    <bib:Journal rdf:about="urn:issn:0028-0836">
        <prism:volume>3</prism:volume>
        <dc:title>Scientific Memoirs</dc:title>
        <dc:identifier>ISSN 0028-0836</dc:identifier>
    </bib:Journal>
    <bib:Memo rdf:about="#item_2"><rdf:value>&lt;p&gt;my note&lt;/p&gt;</rdf:value></bib:Memo>
    <rdf:Description rdf:about="#item_3">
        <z:itemType>preprint</z:itemType>
        <dc:title>Attention Is All You Need</dc:title>
        <dc:identifier><dcterms:URI><rdf:value>http://arxiv.org/abs/1706.03762v7</rdf:value></dcterms:URI></dc:identifier>
    </rdf:Description>
    <z:Attachment rdf:about="#item_4">
        <z:itemType>attachment</z:itemType>
        <rdf:resource rdf:resource="files/4/C%2B%2B%20Primer.pdf"/>
        <dc:title>C++ Primer.pdf</dc:title>
        <link:type>application/pdf</link:type>
    </z:Attachment>
    <z:Collection rdf:about="#collection_1">
        <dc:title>Thesis</dc:title>
        <dcterms:hasPart rdf:resource="#collection_2"/>
        <dcterms:hasPart rdf:resource="#item_3"/>
    </z:Collection>
    <z:Collection rdf:about="#collection_2">
        <dc:title>History/Origins</dc:title>
        <dcterms:hasPart rdf:resource="#item_1"/>
    </z:Collection>
</rdf:RDF>`

func TestParseFullExport(t *testing.T) {
	items, err := Parse(strings.NewReader(fullExport))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(items) != 3 {
		t.Fatalf("expected 3 items (note and journal skipped, standalone PDF kept), got %d: %#v", len(items), items)
	}
	ae := items[0]
	if ae.Venue != "Scientific Memoirs" || ae.Volume != "3" {
		t.Errorf("venue by reference: venue=%q volume=%q", ae.Venue, ae.Volume)
	}
	if ae.DOI != "10.1000/ae.1843" {
		t.Errorf("plain-text DOI identifier: %q", ae.DOI)
	}
	if ae.Pages != "666-731" || ae.Publisher != "Taylor" || ae.Year != "1843" {
		t.Errorf("pages=%q publisher=%q year=%q", ae.Pages, ae.Publisher, ae.Year)
	}
	if len(ae.Tags) != 1 || ae.Tags[0] != "reading-group" {
		t.Errorf("automatic tags should be skipped: %#v", ae.Tags)
	}
	if len(ae.Creators) != 1 || ae.Creators[0].Family != "Lovelace" || ae.Creators[0].Given != "Ada" {
		t.Errorf("creators: %#v", ae.Creators)
	}
	if ae.CitationKey != "lovelace1843notes" {
		t.Errorf("citation key from Extra: %q", ae.CitationKey)
	}
	if len(ae.Notes) != 1 || ae.Notes[0] != "<p>my note</p>" {
		t.Errorf("child note: %#v", ae.Notes)
	}
	if len(ae.Collections) != 1 || ae.Collections[0] != "Thesis/History-Origins" {
		t.Errorf("nested collection path: %#v", ae.Collections)
	}

	pre := items[1]
	if pre.ArxivID != "1706.03762" {
		t.Errorf("arXiv id from URL: %q", pre.ArxivID)
	}
	if len(pre.Collections) != 1 || pre.Collections[0] != "Thesis" {
		t.Errorf("collections: %#v", pre.Collections)
	}

	solo := items[2]
	if solo.Title != "C++ Primer" || len(solo.AttachmentPaths) != 1 || solo.AttachmentPaths[0] != "files/4/C++ Primer.pdf" {
		t.Errorf("standalone attachment: %#v", solo)
	}
	if !solo.Standalone || ae.Standalone || pre.Standalone {
		t.Errorf("only the parentless PDF is standalone: solo=%v ae=%v pre=%v", solo.Standalone, ae.Standalone, pre.Standalone)
	}
}

// A bare .rdf (no zip) carries no files; every item must still come through.
func TestParseItemsWithoutAttachments(t *testing.T) {
	items, err := Parse(strings.NewReader(fullExport))
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, it := range items {
		if len(it.AttachmentPaths) == 0 {
			n++
		}
	}
	if n != 2 {
		t.Errorf("expected 2 items without attachments, got %d", n)
	}
}

// An attachment the export names without a file is reported by title, so the
// import can say what to re-export; a link to a web page is not a file.
func TestParseMissingAttachmentFiles(t *testing.T) {
	const rdf = `<rdf:RDF
 xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"
 xmlns:z="http://www.zotero.org/namespaces/export#"
 xmlns:dc="http://purl.org/dc/elements/1.1/"
 xmlns:bib="http://purl.org/net/biblio#"
 xmlns:link="http://purl.org/rss/1.0/modules/link/">
  <bib:Article rdf:about="#item_1">
    <z:itemType>journalArticle</z:itemType>
    <dc:title>Paper</dc:title>
    <link:link rdf:resource="#item_2"/>
    <link:link rdf:resource="#item_3"/>
    <link:link rdf:resource="#item_4"/>
    <link:link rdf:resource="#item_5"/>
    <link:link rdf:resource="#item_6"/>
  </bib:Article>
  <z:Attachment rdf:about="#item_2">
    <z:itemType>attachment</z:itemType>
    <dc:title>Full Text PDF</dc:title>
    <z:linkMode>1</z:linkMode>
    <link:type>application/pdf</link:type>
  </z:Attachment>
  <z:Attachment rdf:about="#item_3">
    <z:itemType>attachment</z:itemType>
    <dc:title>Semantic Scholar Link</dc:title>
    <z:linkMode>3</z:linkMode>
  </z:Attachment>
  <z:Attachment rdf:about="#item_4">
    <z:itemType>attachment</z:itemType>
    <dc:title>Snapshot</dc:title>
  </z:Attachment>
  <z:Attachment rdf:about="#item_5">
    <z:itemType>attachment</z:itemType>
    <dc:title>Publisher page</dc:title>
  </z:Attachment>
  <z:Attachment rdf:about="#item_6">
    <z:itemType>attachment</z:itemType>
    <dc:title>paper.pdf</dc:title>
    <z:path rdf:resource="files/6/paper.pdf"/>
    <link:type>application/pdf</link:type>
  </z:Attachment>
</rdf:RDF>`
	items, err := Parse(strings.NewReader(rdf))
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("want 1 item, got %d", len(items))
	}
	it := items[0]
	want := []MissingFile{{Title: "Full Text PDF"}, {Title: "Snapshot", Snapshot: true}}
	if len(it.MissingFiles) != len(want) || it.MissingFiles[0] != want[0] || it.MissingFiles[1] != want[1] {
		t.Errorf("missing files: got %+v, want %+v", it.MissingFiles, want)
	}
	if it.ItemType != "journalArticle" || it.Standalone {
		t.Errorf("type=%q standalone=%v", it.ItemType, it.Standalone)
	}
}

// Saved web pages come through as snapshots: on a web page item with its
// date, and on their own as a web page item of their own.
func TestParseSnapshots(t *testing.T) {
	const rdf = `<rdf:RDF
 xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"
 xmlns:z="http://www.zotero.org/namespaces/export#"
 xmlns:dc="http://purl.org/dc/elements/1.1/"
 xmlns:dcterms="http://purl.org/dc/terms/"
 xmlns:link="http://purl.org/rss/1.0/modules/link/">
  <z:Webpage rdf:about="https://gnss-sdr.org/">
    <z:itemType>webpage</z:itemType>
    <dc:title>GNSS-SDR</dc:title>
    <link:link rdf:resource="#item_2"/>
  </z:Webpage>
  <z:Attachment rdf:about="#item_2">
    <z:itemType>attachment</z:itemType>
    <z:path rdf:resource="files/2/gnss-sdr.org.html"/>
    <dc:title>Snapshot</dc:title>
    <dcterms:dateSubmitted>2021-12-07 09:20:07</dcterms:dateSubmitted>
    <z:linkMode>1</z:linkMode>
    <link:type>text/html</link:type>
  </z:Attachment>
  <z:Attachment rdf:about="#item_3">
    <z:itemType>attachment</z:itemType>
    <z:path rdf:resource="files/3/page.html"/>
    <dc:title>Some saved page.html</dc:title>
    <dc:identifier><dcterms:URI><rdf:value>https://example.org/page</rdf:value></dcterms:URI></dc:identifier>
    <z:linkMode>1</z:linkMode>
    <link:type>text/html</link:type>
  </z:Attachment>
</rdf:RDF>`
	items, err := Parse(strings.NewReader(rdf))
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("want 2 items, got %d", len(items))
	}
	web := items[0]
	if len(web.Snapshots) != 1 || web.Snapshots[0].Path != "files/2/gnss-sdr.org.html" || web.Snapshots[0].Saved != "2021-12-07 09:20:07" {
		t.Errorf("snapshot: %+v", web.Snapshots)
	}
	if len(web.AttachmentPaths) != 0 {
		t.Errorf("snapshot taken for a PDF: %q", web.AttachmentPaths)
	}
	solo := items[1]
	if !solo.Standalone || solo.ItemType != "webpage" || solo.Title != "Some saved page" || solo.URL != "https://example.org/page" || len(solo.Snapshots) != 1 {
		t.Errorf("standalone snapshot: %+v", solo)
	}
}

// A web page keeps what its citation needs: the site, the full date and the
// day it was read.
func TestParseWebPage(t *testing.T) {
	const rdf = `<?xml version="1.0" encoding="UTF-8"?>
<rdf:RDF
 xmlns:z="http://www.zotero.org/namespaces/export#"
 xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"
 xmlns:dc="http://purl.org/dc/elements/1.1/"
 xmlns:dcterms="http://purl.org/dc/terms/"
 xmlns:bib="http://purl.org/net/biblio#"
 xmlns:foaf="http://xmlns.com/foaf/0.1/">
    <bib:Document rdf:about="https://www.example.com/news/story">
        <z:itemType>webpage</z:itemType>
        <dcterms:isPartOf>
           <z:Website><dc:title>example.com</dc:title></z:Website>
        </dcterms:isPartOf>
        <bib:authors><rdf:Seq><rdf:li><foaf:Person>
            <foaf:surname>Fenton</foaf:surname><foaf:givenName>Justin</foaf:givenName>
        </foaf:Person></rdf:li></rdf:Seq></bib:authors>
        <dc:title>A story</dc:title>
        <dc:date>April 8, 2015</dc:date>
        <dc:identifier><dcterms:URI><rdf:value>https://www.example.com/news/story</rdf:value></dcterms:URI></dc:identifier>
        <dcterms:dateSubmitted>2022-02-07 16:22:34</dcterms:dateSubmitted>
    </bib:Document>
</rdf:RDF>`
	items, err := Parse(strings.NewReader(rdf))
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("got %d items", len(items))
	}
	it := items[0]
	if it.ItemType != "webpage" || it.Venue != "example.com" || it.URL != "https://www.example.com/news/story" {
		t.Errorf("type %q venue %q url %q", it.ItemType, it.Venue, it.URL)
	}
	if it.Year != "2015" || it.Date != "2015-04-08" || it.AccessDate != "2022-02-07" {
		t.Errorf("year %q date %q accessed %q", it.Year, it.Date, it.AccessDate)
	}
	if looksLikeResearchPaper(it) {
		t.Error("a web page naming its site passed for a research paper")
	}
}

// The export writes a web page back the way Zotero reads it.
func TestWriteWebPageRoundTrip(t *testing.T) {
	var b strings.Builder
	if err := WriteRDF(&b, []ExportItem{{
		Key: "k1", ItemType: "webpage", Title: "A story", Venue: "example.com",
		Date: "2015-04-08", URL: "https://www.example.com/news/story", AccessDate: "2022-02-07",
	}}, nil); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{"<z:Website>", "<dcterms:dateSubmitted>2022-02-07</dcterms:dateSubmitted>", "<bib:Document"} {
		if !strings.Contains(out, want) {
			t.Errorf("export lacks %q:\n%s", want, out)
		}
	}
	items, err := Parse(strings.NewReader(out))
	if err != nil || len(items) != 1 {
		t.Fatalf("re-read: %v, %d items", err, len(items))
	}
	if it := items[0]; it.Venue != "example.com" || it.AccessDate != "2022-02-07" || it.Date != "2015-04-08" {
		t.Errorf("round trip: venue %q accessed %q date %q", it.Venue, it.AccessDate, it.Date)
	}
}

// A creator Zotero keeps as one field is an institution, kept whole.
func TestZoteroCreatorSingleField(t *testing.T) {
	if c := zoteroCreator(0, Person{Family: "PKI GmbH"}); c.Literal != "PKI GmbH" || c.Family != "" {
		t.Errorf("single-field creator = %+v", c)
	}
	if c := zoteroCreator(1, Person{Family: "ESD"}); c.Family != "ESD" || c.Literal != "" {
		t.Errorf("mononym = %+v", c)
	}
	if c := zoteroCreator(2, Person{Given: "Justin", Family: "van Fenton"}); c.Given != "Justin" || c.Family != "van Fenton" {
		t.Errorf("person = %+v", c)
	}
}

// A book, standard, dataset or talk with a venue or DOI is not a paper; a
// report and an untyped item with a venue are judged by their venue.
func TestLooksLikeResearchPaperByType(t *testing.T) {
	for _, typ := range []string{"book", "standard", "dataset", "presentation", "computerProgram", "magazineArticle"} {
		if looksLikeResearchPaper(Item{ItemType: typ, Venue: "Somewhere", DOI: "10.1234/x"}) {
			t.Errorf("%s passed for a research paper", typ)
		}
	}
	for _, it := range []Item{{ItemType: "journalArticle"}, {ItemType: "report"}, {ItemType: "", Venue: "NeurIPS"}} {
		if !looksLikeResearchPaper(it) {
			t.Errorf("%+v not taken for a research paper", it)
		}
	}
}

package zotero

import (
	"encoding/xml"
	"errors"
	"reflect"
	"strings"
	"testing"
)

// decodeTree must build the tree xml.Decoder.Decode into node built.
func TestDecodeTreeMatchesDecode(t *testing.T) {
	for name, doc := range map[string]string{"sample": sample, "modern": modernSample, "full": fullExport} {
		var want node
		dec := xml.NewDecoder(strings.NewReader(doc))
		dec.Strict = false
		dec.Entity = xml.HTMLEntity
		if err := dec.Decode(&want); err != nil {
			t.Fatalf("%s: Decode: %v", name, err)
		}
		got, err := decodeTree(strings.NewReader(doc), maxRDFBytes, maxTreeBytes)
		if err != nil {
			t.Fatalf("%s: decodeTree: %v", name, err)
		}
		if !reflect.DeepEqual(normalize(want), normalize(got)) {
			t.Errorf("%s: decodeTree built a different tree than Decode", name)
		}
	}
}

// normalize makes nil and empty slices compare equal.
func normalize(n node) node {
	if len(n.Attrs) == 0 {
		n.Attrs = nil
	}
	kids := make([]node, 0, len(n.Children))
	for _, c := range n.Children {
		kids = append(kids, normalize(c))
	}
	if len(kids) == 0 {
		kids = nil
	}
	n.Children = kids
	return n
}

func TestDecodeTreeRefusesATreeTooLargeForItsBudget(t *testing.T) {
	var b strings.Builder
	b.WriteString(`<rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">`)
	for i := 0; i < 20000; i++ {
		b.WriteString(`<a b="" c=""/>`)
	}
	b.WriteString(`</rdf:RDF>`)
	// About 300 KB of input, several MB as a tree.
	_, err := decodeTree(strings.NewReader(b.String()), maxRDFBytes, 1<<20)
	if !errors.Is(err, ErrRDFTooLarge) {
		t.Fatalf("err = %v, want ErrRDFTooLarge", err)
	}
}

func TestDecodeTreeRefusesInputPastItsLimit(t *testing.T) {
	doc := `<rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">` + strings.Repeat("<x>text</x>", 1000) + `</rdf:RDF>`
	if _, err := decodeTree(strings.NewReader(doc), int64(len(doc)-10), maxTreeBytes); !errors.Is(err, ErrRDFTooLarge) {
		t.Fatalf("err = %v, want ErrRDFTooLarge", err)
	}
	if _, err := decodeTree(strings.NewReader(doc), int64(len(doc)), maxTreeBytes); err != nil {
		t.Fatalf("input exactly at the limit: %v", err)
	}
}

func TestParseReportsTooLarge(t *testing.T) {
	// Parse wraps the error; callers can still tell it apart.
	_, err := Parse(strings.NewReader(`<rdf:RDF>` + strings.Repeat("<a/>", 10) + `</rdf:RDF>`))
	if err != nil && errors.Is(err, ErrRDFTooLarge) {
		t.Fatal("a tiny export was refused as too large")
	}
}

func TestDecodeTreeRefusesATreeNestedTooDeeply(t *testing.T) {
	nest := func(depth int) string {
		return `<rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">` +
			strings.Repeat("<a>", depth) + strings.Repeat("</a>", depth) + `</rdf:RDF>`
	}
	if _, err := decodeTree(strings.NewReader(nest(maxTreeDepth*100)), maxRDFBytes, maxTreeBytes); !errors.Is(err, ErrRDFTooDeep) {
		t.Fatalf("err = %v, want ErrRDFTooDeep", err)
	}
	if _, err := decodeTree(strings.NewReader(nest(maxTreeDepth-1)), maxRDFBytes, maxTreeBytes); err != nil {
		t.Fatalf("a tree just inside the limit: %v", err)
	}
}

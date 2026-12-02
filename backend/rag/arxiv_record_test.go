package rag

import (
	"encoding/json"
	"testing"
)

func TestArxivIDFromDOI(t *testing.T) {
	cases := map[string]string{
		"10.48550/arXiv.2610.03089":                 "2610.03089",
		"https://doi.org/10.48550/arxiv.2106.09685": "2106.09685",
		"10.48550/arXiv.math.GT/0309136":            "math.GT/0309136",
		"10.1145/3397271.3401075":                   "",
		"10.48550/arXiv.not-an-id":                  "",
	}
	for in, want := range cases {
		if got := arxivIDFromDOI(in); got != want {
			t.Errorf("arxivIDFromDOI(%q) = %q, want %q", in, got, want)
		}
	}
}

const arxivAtom = `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom" xmlns:arxiv="http://arxiv.org/schemas/atom">
  <entry>
    <id>http://arxiv.org/abs/2610.03089v2</id>
    <published>2026-10-03T17:59:59Z</published>
    <title>Securing Computer-Use Agents
      Against Branch Steering Attacks</title>
    <author><name>Giulio Zingrillo</name></author>
    <author><name>Hanna Foerster</name></author>
    <arxiv:primary_category term="cs.CR" scheme="http://arxiv.org/schemas/atom"/>
    <category term="cs.CR"/><category term="cs.AI"/>
  </entry>
</feed>`

func TestArxivCSL(t *testing.T) {
	raw, err := arxivCSL([]byte(arxivAtom), "2610.03089v2")
	if err != nil || raw == nil {
		t.Fatalf("arxivCSL: %s, %v", raw, err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if m["primary-class"] != "cs.CR" || m["number"] != "2610.03089" || m["DOI"] != "10.48550/arXiv.2610.03089" {
		t.Errorf("record = %s", raw)
	}
	if m["title"] != "Securing Computer-Use Agents Against Branch Steering Attacks" || m["genre"] != "preprint" {
		t.Errorf("record = %s", raw)
	}
	authors, _ := m["author"].([]any)
	if len(authors) != 2 || authors[0].(map[string]any)["family"] != "Zingrillo" {
		t.Errorf("authors = %v", m["author"])
	}
}

func TestArxivCSL_NoEntry(t *testing.T) {
	raw, err := arxivCSL([]byte(`<feed xmlns="http://www.w3.org/2005/Atom"></feed>`), "2610.99999")
	if err != nil || raw != nil {
		t.Errorf("arxivCSL = %s, %v; want nil, nil", raw, err)
	}
}

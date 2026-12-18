package rag

import "testing"

func TestDetectSignals(t *testing.T) {
	cases := []struct {
		name                string
		pages               []string
		standard, publisher string
		isbn, arxiv         string
	}{
		{
			name: "RFC header",
			pages: []string{"Internet Engineering Task Force (IETF)                R. Fielding, Ed.\n" +
				"Request for Comments: 9110                                         Adobe\n" +
				"STD: 97                                                    June 2022\n\n" +
				"                            HTTP Semantics\n"},
			standard: "RFC 9110", publisher: "IETF",
		},
		{
			name:     "ISO cover",
			pages:    []string{"INTERNATIONAL\nSTANDARD\n\nISO/IEC\n27001\n\nThird edition\n2022-10\n\nISO/IEC 27001:2022(E)\n"},
			standard: "ISO/IEC 27001:2022", publisher: "ISO",
		},
		{
			name:     "IEEE Std",
			pages:    []string{"IEEE Standard for Information Technology\n\nIEEE Std 802.11-2020\n(Revision of IEEE Std 802.11-2016)\n"},
			standard: "IEEE Std 802.11-2020", publisher: "IEEE",
		},
		{
			name:     "3GPP",
			pages:    []string{"3GPP TS 23.501 V17.5.0 (2022-06)\nTechnical Specification\n"},
			standard: "3GPP TS 23.501", publisher: "3GPP",
		},
		{
			name: "a paper citing a standard deep in its text is not one",
			pages: []string{"Title\nAuthors\n1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n11\n12\n13\n14\n15\n16\n17\n18\n19\n20\n" +
				"We follow ISO 26262 throughout.\n"},
		},
		{
			name:  "ISBN on the copyright page",
			pages: []string{"Deep Learning\nIan Goodfellow", "Copyright 2016 MIT Press\nISBN: 978-0-262-03561-3\n"},
			isbn:  "9780262035613",
		},
		{
			name:  "ISBN with a wrong check digit is ignored",
			pages: []string{"ISBN 978-0-262-03561-4"},
		},
		{
			name:  "ISBN-10",
			pages: []string{"ISBN 0-306-40615-2"},
			isbn:  "0306406152",
		},
		{
			name:  "arXiv stamp",
			pages: []string{"arXiv:2301.01234v2 [cs.LG] 5 Jan 2023\nScaling Laws\n"},
			arxiv: "2301.01234",
		},
	}
	for _, c := range cases {
		s := detectSignals(docText{Pages: c.pages})
		if s.Standard != c.standard || s.StandardPublisher != c.publisher || s.ISBN != c.isbn || s.ArXivID != c.arxiv {
			t.Errorf("%s: got %+v", c.name, s)
		}
	}
}

func TestApplySignals(t *testing.T) {
	std := workSignals{Standard: "RFC 9110", StandardPublisher: "IETF"}

	m := InferredMetadata{ItemType: "report"}
	m.applySignals(std)
	if m.ItemType != "standard" || m.Number != "RFC 9110" || m.Publisher != "IETF" {
		t.Errorf("report with an RFC header: %+v", m)
	}

	m = InferredMetadata{ItemType: "standard", Number: "RFC 9110 (STD 97)", Publisher: "Internet Engineering Task Force"}
	m.applySignals(std)
	if m.Number != "RFC 9110 (STD 97)" || m.Publisher != "Internet Engineering Task Force" {
		t.Errorf("the model's own number or publisher was replaced: %+v", m)
	}

	m = InferredMetadata{ItemType: "conferencePaper"}
	m.applySignals(std)
	if m.ItemType != "conferencePaper" || m.Number != "" {
		t.Errorf("a specific answer was overridden: %+v", m)
	}

	m = InferredMetadata{ItemType: ""}
	m.applySignals(workSignals{ISBN: "9780262035613"})
	if m.ItemType != "book" || m.ISBN != "9780262035613" {
		t.Errorf("untyped with an ISBN: %+v", m)
	}
	m = InferredMetadata{ItemType: "thesis"}
	m.applySignals(workSignals{ISBN: "9780262035613"})
	if m.ItemType != "thesis" || m.ISBN == "" {
		t.Errorf("a thesis with an ISBN: %+v", m)
	}

	m = InferredMetadata{ItemType: "document"}
	m.applySignals(workSignals{ArXivID: "2301.01234"})
	if m.ItemType != "preprint" {
		t.Errorf("document with an arXiv stamp: %+v", m)
	}
	m = InferredMetadata{ItemType: "journalArticle"}
	m.applySignals(workSignals{ArXivID: "2301.01234"})
	if m.ItemType != "journalArticle" {
		t.Errorf("a journal article with an arXiv stamp: %+v", m)
	}
}

// A publisher's download stamp dates the copy, not the work.
func TestDownloadStampDropsTheDate(t *testing.T) {
	ieee := "2010 IEEE Symposium on Security and Privacy\nBootstrapping Trust in Commodity Computers\n" +
		"Authorized licensed use limited to: Example University. Downloaded on December 10,2026 at 10:04:33 UTC from IEEE Xplore.  Restrictions apply."
	s := detectSignals(docText{Pages: []string{ieee}})
	if !s.StampYears[2026] || len(s.StampYears) != 1 {
		t.Fatalf("stamp years = %v, want only 2026", s.StampYears)
	}
	m := InferredMetadata{ItemType: "conferencePaper", Date: "2026-12-10"}
	m.applySignals(s)
	if m.Date != "" {
		t.Errorf("the download date was kept as the publication date: %+v", m)
	}
	m = InferredMetadata{ItemType: "conferencePaper", Date: "2010-05"}
	m.applySignals(s)
	if m.Date != "2010-05" {
		t.Errorf("a date of another year was dropped: %+v", m)
	}

	// A year inside the stamp's address is the work's own, not the download's.
	wiley := "Downloaded from https://onlinelibrary.wiley.com/doi/10.1111/j.1365-2486.2009.02052.x by Example, Wiley Online Library on [03/12/2026]."
	if s := detectSignals(docText{Pages: []string{wiley}}); s.StampYears[2009] || !s.StampYears[2026] {
		t.Errorf("stamp years = %v, took the DOI's year", s.StampYears)
	}
	jstor := "This content downloaded from 192.0.2.1 on Thu, 10 Dec 2026 10:00:00 UTC"
	if s := detectSignals(docText{Pages: []string{jstor}}); !s.StampYears[2026] {
		t.Errorf("JSTOR stamp years = %v", s.StampYears)
	}
}

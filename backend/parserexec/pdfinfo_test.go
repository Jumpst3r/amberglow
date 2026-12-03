package parserexec

import "testing"

func TestParsePDFInfo(t *testing.T) {
	out := "Title:           RFC 9110: HTTP Semantics\n" +
		"Subject:         \n" +
		"Author:          R. Fielding, Ed.\n" +
		"Creator:         xml2rfc\n" +
		"CreationDate:    2022-06-06T12:00:00Z\n" +
		"Tagged:          no\n" +
		"Pages:           194\n"
	pages, info := ParsePDFInfo(out)
	if pages != 194 {
		t.Errorf("pages = %d", pages)
	}
	if info["Title"] != "RFC 9110: HTTP Semantics" || info["Author"] != "R. Fielding, Ed." || info["CreationDate"] != "2022-06-06T12:00:00Z" {
		t.Errorf("info = %v", info)
	}
	if _, ok := info["Subject"]; ok {
		t.Error("an empty field was kept")
	}
	if _, ok := info["Tagged"]; ok {
		t.Error("a field that is not document information was kept")
	}
}

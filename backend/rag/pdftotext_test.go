package rag

import (
	"reflect"
	"testing"
)

func TestCollapseSpaces(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"hello   world", "hello world"},
		{"  leading and trailing   ", "leading and trailing"},
		{"line\n\nwith\tnewlines", "line with newlines"},
		{"", ""},
	}
	for _, tc := range cases {
		if got := collapseSpaces(tc.in); got != tc.want {
			t.Errorf("collapseSpaces(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestSplitParagraphs(t *testing.T) {
	page := "para one line one\npara one line two\n\npara two\n\n\npara three\n"
	got := splitParagraphs(page)
	want := []string{"para one line one\npara one line two", "para two", "para three"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("splitParagraphs = %#v, want %#v", got, want)
	}
}

func TestSplitNonEmptyLines(t *testing.T) {
	got := splitNonEmptyLines("  foo  \n\n  bar\n   \nbaz")
	want := []string{"foo", "bar", "baz"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("splitNonEmptyLines = %#v, want %#v", got, want)
	}
}

func TestFuseNumberedHeadings(t *testing.T) {
	// pdftotext's default mode emits "2\n\nBackground and Related Work"
	// as two paragraphs; fuse them so DetectHeading sees a single line.
	in := []string{
		"1",
		"Introduction",
		"Today's computing platforms rely on privileged...",
		"2.1",
		"Attacker Model and Intel SGX",
		"Body of 2.1 here.",
	}
	got := fuseNumberedHeadings(in)
	want := []string{
		"1 Introduction",
		"Today's computing platforms rely on privileged...",
		"2.1 Attacker Model and Intel SGX",
		"Body of 2.1 here.",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("fuseNumberedHeadings = %#v\nwant %#v", got, want)
	}

	// Trailing number with no following paragraph is left alone.
	if got := fuseNumberedHeadings([]string{"text", "3"}); !reflect.DeepEqual(got, []string{"text", "3"}) {
		t.Errorf("trailing number not preserved: %#v", got)
	}
}

func TestJoinParagraphLines_DehyphenatesAtBreak(t *testing.T) {
	in := []string{"sus-", "pended"}
	if got := joinParagraphLines(in); got != "suspended" {
		t.Errorf("expected dehyphenation, got %q", got)
	}
	// Hyphen followed by uppercase or punctuation is preserved.
	if got := joinParagraphLines([]string{"side-", "Channel"}); got != "side-\nChannel" {
		t.Errorf("uppercase continuation should not be dehyphenated, got %q", got)
	}
}

func TestLooksLikeProse(t *testing.T) {
	prose := []string{"Our single-stepping objective is to execute one instruction at a time."}
	if !looksLikeProse(prose) {
		t.Errorf("expected prose to be recognized")
	}
	table := []string{"0.07 0.29 0.34 0.51", "100 200 300"}
	if looksLikeProse(table) {
		t.Errorf("expected numeric table rows to be rejected")
	}
}

func TestDropNumericParagraphs(t *testing.T) {
	// Dropped numeric paragraphs leave a StreamBarrier in place so the
	// chunker knows the neighbours are not adjacent on the rendered page.
	in := []string{"3", "Body of section.", "17"}
	got := dropNumericParagraphs(in)
	want := []string{StreamBarrier, "Body of section.", StreamBarrier}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("dropNumericParagraphs = %v, want %v", got, want)
	}
}

func TestCountNonWhitespace(t *testing.T) {
	cases := []struct {
		in   string
		want int
	}{
		{"", 0},
		{"   \n\t\n  ", 0},
		{"abc", 3},
		{"  a b c  ", 3},
	}
	for _, tc := range cases {
		if got := countNonWhitespace(tc.in); got != tc.want {
			t.Errorf("countNonWhitespace(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

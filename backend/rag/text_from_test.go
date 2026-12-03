package rag

import (
	"errors"
	"strings"
	"testing"
)

func TestFirstPageTextFromUsesOnlyPageOne(t *testing.T) {
	got, err := FirstPageTextFrom("  Title of the paper\n\fSecond page\f")
	if err != nil || got != "Title of the paper" {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := FirstPageTextFrom(" \n\fSecond page has text\f"); !errors.Is(err, ErrScannedPDF) {
		t.Fatalf("an empty first page is a scan: err = %v", err)
	}
}

func TestFormatPagesTextMarksPages(t *testing.T) {
	got, err := FormatPagesText("one\fdos\f")
	if err != nil {
		t.Fatal(err)
	}
	if want := "[Page 1]\none\n\n[Page 2]\ndos"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if _, err := FormatPagesText("\f \f"); !errors.Is(err, ErrScannedPDF) {
		t.Fatalf("err = %v, want ErrScannedPDF", err)
	}
}

func TestTextIsExtractableThreshold(t *testing.T) {
	if TextIsExtractable(strings.Repeat("a ", minTextExtractableChars-1)) {
		t.Error("below the threshold counted as text")
	}
	if !TextIsExtractable(strings.Repeat("a", minTextExtractableChars)) {
		t.Error("at the threshold not counted as text")
	}
}

package rag

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"unicode/utf8"
)

// TestValidateExtraction is a manual integration test: it runs
// ExtractFullText on the PDF whose path is given via TECHNO_RAG_VALIDATE_PDF
// and prints a structured summary. Skipped when the env var is not set so
// the regular test suite stays hermetic.
//
// Run with:
//
//	TECHNO_RAG_VALIDATE_PDF=/path/to/file.pdf go test -run TestValidateExtraction -v ./rag/...
func TestValidateExtraction(t *testing.T) {
	path := os.Getenv("TECHNO_RAG_VALIDATE_PDF")
	if path == "" {
		t.Skip("set TECHNO_RAG_VALIDATE_PDF to a PDF path to run this test")
	}

	if !IsTextExtractable(path) {
		t.Fatalf("IsTextExtractable returned false — unexpected for %s", path)
	}

	page1, err := ExtractFirstPageText(path)
	if err != nil {
		t.Fatalf("ExtractFirstPageText failed: %v", err)
	}
	fmt.Println("=========================================================")
	fmt.Printf(" FIRST PAGE TEXT (len=%d, runes=%d)\n", len(page1), utf8.RuneCountInString(page1))
	fmt.Println("=========================================================")
	preview := page1
	if utf8.RuneCountInString(preview) > 800 {
		runes := []rune(preview)
		preview = string(runes[:800]) + "...[truncated]"
	}
	fmt.Println(preview)

	items, p1, err := ExtractFullText(path)
	if err != nil {
		t.Fatalf("ExtractFullText failed: %v", err)
	}
	if len(items) == 0 {
		t.Fatalf("ExtractFullText returned 0 items")
	}

	fmt.Println()
	fmt.Println("=========================================================")
	fmt.Printf(" EXTRACTION SUMMARY: %d items, page1 len=%d\n", len(items), len(p1))
	fmt.Println("=========================================================")

	// Page distribution.
	pages := map[int]int{}
	for _, it := range items {
		pages[it.Page]++
	}
	maxPage := 0
	for p := range pages {
		if p > maxPage {
			maxPage = p
		}
	}
	fmt.Println()
	fmt.Println("Items per page:")
	for p := 1; p <= maxPage; p++ {
		if pages[p] > 0 {
			bar := strings.Repeat("#", pages[p])
			fmt.Printf("  p%2d  %3d  %s\n", p, pages[p], bar)
		}
	}

	// Headings detected.
	headingsSeen := map[string]int{}
	headingOrder := []string{}
	for _, it := range items {
		if it.Heading == "" {
			continue
		}
		if _, ok := headingsSeen[it.Heading]; !ok {
			headingOrder = append(headingOrder, it.Heading)
		}
		headingsSeen[it.Heading]++
	}
	fmt.Println()
	fmt.Printf("Distinct headings detected: %d\n", len(headingOrder))
	for _, h := range headingOrder {
		fmt.Printf("  %-50s (%d items)\n", truncate(h, 50), headingsSeen[h])
	}

	// Sample items.
	fmt.Println()
	fmt.Println("=========================================================")
	fmt.Println(" SAMPLE ITEMS (first 5, middle 3, last 3)")
	fmt.Println("=========================================================")
	printItem := func(idx int, it DocItem) {
		fmt.Printf("\n[item %d] page=%d heading=%q\n", idx, it.Page, truncate(it.Heading, 60))
		fmt.Println(truncate(it.Text, 400))
	}
	for i := 0; i < 5 && i < len(items); i++ {
		printItem(i, items[i])
	}
	if len(items) > 8 {
		mid := len(items) / 2
		for i := mid; i < mid+3 && i < len(items); i++ {
			printItem(i, items[i])
		}
	}
	if len(items) > 3 {
		for i := len(items) - 3; i < len(items); i++ {
			printItem(i, items[i])
		}
	}

	// Stats on item sizes.
	var totalRunes, minRunes, maxRunes int
	minRunes = 1 << 30
	for _, it := range items {
		n := utf8.RuneCountInString(it.Text)
		totalRunes += n
		if n < minRunes {
			minRunes = n
		}
		if n > maxRunes {
			maxRunes = n
		}
	}
	avg := totalRunes / len(items)
	fmt.Println()
	fmt.Println("=========================================================")
	fmt.Printf(" Item size stats (runes): min=%d avg=%d max=%d total=%d\n",
		minRunes, avg, maxRunes, totalRunes)
	fmt.Println("=========================================================")

	// DOI scan from page1.
	doi := ExtractDOIFromText(p1)
	fmt.Printf(" DOI extracted from page1: %q\n", doi)
}

func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	runes := []rune(s)
	return string(runes[:n]) + "..."
}

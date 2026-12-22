package rag

import (
	"strings"
	"testing"
)

func TestStripBoilerplate_RemovesRecurringHeader(t *testing.T) {
	pages := []string{
		"USENIX Association\n\nBody of page one with enough text to count.\n",
		"USENIX Association\n\nBody of page two.\n",
		"USENIX Association\n\nBody of page three.\n",
		"USENIX Association\n\nBody of page four.\n",
	}
	out, _ := stripBoilerplate(pages)
	for i, p := range out {
		if strings.Contains(p, "USENIX Association") {
			t.Errorf("page %d still contains the recurring header: %q", i, p)
		}
		if !strings.Contains(p, "Body of page") {
			t.Errorf("page %d lost its body content: %q", i, p)
		}
	}
}

func TestStripBoilerplate_RemovesPageNumberTemplates(t *testing.T) {
	pages := []string{
		"Page 1 of 4\n\nBody one.\n",
		"Page 2 of 4\n\nBody two.\n",
		"Page 3 of 4\n\nBody three.\n",
		"Page 4 of 4\n\nBody four.\n",
	}
	out, _ := stripBoilerplate(pages)
	for i, p := range out {
		if strings.Contains(p, "Page ") {
			t.Errorf("page %d still contains a page-number footer: %q", i, p)
		}
	}
}

func TestStripBoilerplate_RecognisesBylinePastPageTop(t *testing.T) {
	// ACM-style pages often place 4-5 caption / journal-strip lines
	// before the running author byline. The edge window must reach
	// far enough to catch the byline as boilerplate.
	body := "Body paragraph with enough text to count as content.\n"
	pages := make([]string, 0, 4)
	for i := 0; i < 4; i++ {
		pages = append(pages, "Conference Strip\nDOI line\nCopyright line\nFigure caption text\nMike Rosulek and Ni Trieu\n\n"+body)
	}
	out, _ := stripBoilerplate(pages)
	for i, p := range out {
		if strings.Contains(p, "Mike Rosulek and Ni Trieu") {
			t.Errorf("page %d: byline at edge position 5 was not stripped: %q", i, p)
		}
	}
}

func TestStripBoilerplate_PreservesUniqueLines(t *testing.T) {
	// A line that only appears on a single page must not be templated
	// out, even when sitting in the edge region.
	pages := []string{
		"Title\n\nBody of page one.\n",
		"Other\n\nBody of page two.\n",
	}
	out, _ := stripBoilerplate(pages)
	if !strings.Contains(out[0], "Title") || !strings.Contains(out[1], "Other") {
		t.Errorf("unique edge lines were stripped: %v", out)
	}
}

// Rotated running headers like Emerald's "Money laundering risks" are
// rendered by pdftotext as 1-3 single-word lines in the *middle* of
// the page output (not at the top/bottom edges), so the edge-window
// detector misses them. The body-line recurring stripper must catch
// them when they appear on enough pages.
func TestStripBoilerplate_RemovesRotatedRunningHeader(t *testing.T) {
	body := "Body paragraph one with enough text to count as content.\nMore body content here.\n"
	rotated := "\nMoney\nlaundering\nrisks\n\n"
	pages := []string{
		body + rotated + "203\n",
		body + "204\n",
		body + rotated + "205\n",
		body + "206\n",
		body + rotated + "207\n",
		body + rotated + "209\n",
	}
	out, _ := stripBoilerplate(pages)
	for i, p := range out {
		if strings.Contains(p, "Money") || strings.Contains(p, "laundering") || strings.Contains(p, "risks") {
			t.Errorf("page %d still contains rotated header fragment: %q", i, p)
		}
	}
}

func TestOpensWithCaption(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"Figure 1. Framework for single-stepping SGX enclaves.", true},
		{"TABLE 3. Machine learning methods used in AML domain.", true},
		{"Algorithm 2: Hashing to bins", true},
		{"Figure 3 Overview of the system", true},
		{"Table 2-1 Register layout of the device", true},
		{"Table 4 | Accuracy on the held-out split.", true},
		{"Figure 7", true},
		{"Figure 2 (continued)", true},
		{"Fig. 5 (b) Latency of the second run", true},
		{"Fig.2: Message flow", true},
		{"Listing 2: Polling loop", true},
		{"Algorithm 2 order oblivious loss", true}, // lowercase title
		{"Table 3: Cost of each step in milliseconds, averaged over\nten runs. The last column includes the network.", true},
		{"Figure 4\nMemory layout after the second allocation", true},

		{"Fig. 4 shows the results.", false},
		{"Figure 2-6 gives an example.", false},
		{"Table 3 lists the error rate of every configuration we tried on the small", false}, // cut at a column end
		{"Table 3\nlists the error rate of every configuration. Smaller caches do worse.", false},
		{"Table 5 and Table 6 vary the block size.", false},
		{"Figure 3a depicts the write path.", false},
		{"Figure 5(a) depicts the read path.", false},
		{"Fig. 3(d), Fig. 3(e) and Fig. 3(f) use the larger input.", false},
		{"Table 2 (left numbers) gives the medians.", false},
		{"Table 3, which we discuss below, has the full numbers.", false},
		{"Fig. 2) and the queue drains in under a second.", false}, // rest of a split sentence
		{"Table 2's first row is the baseline.", false},
		{"Equation 5 bounds the number of retries.", false},
		{"Algorithm 1 runs in linear time.", false},
		{"As shown in Figure 1, we observe", false}, // Figure mid-sentence
		{"This is a normal paragraph.", false},
		{"figure of merit is a useful metric", false}, // "figure" not followed by digit
	}
	for _, tc := range cases {
		if got := opensWithCaption(tc.in); got != tc.want {
			t.Errorf("opensWithCaption(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestFrontMatterParagraph(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"DOI 10.1108/JMLC-05-2020-0053", true},
		{"© 2016 IEEE", true},
		{"978-1-5090-1496-5/16/$31.00 © 2016 IEEE", true},
		{"Downloaded from http://www.emerald.com/", true},
		{"All rights reserved", true},
		{"This is a normal sentence about money laundering.", false},
		{"In 2017 the rules changed.", false},
	}
	for _, tc := range cases {
		if got := frontMatterParagraph(tc.in); got != tc.want {
			t.Errorf("frontMatterParagraph(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

// A specification prints the current chapter's title atop every page of that
// chapter. In a long document that is far below the page-share threshold, but
// it is still a running header.
func TestStripBoilerplate_RemovesChapterRunningHeader(t *testing.T) {
	var pages []string
	for i := 0; i < 30; i++ {
		body := "Body paragraph for this page with enough words to read as prose.\n"
		if i >= 10 && i < 16 {
			pages = append(pages, "TD-VMM-Communication Scenarios\n\n"+body)
			continue
		}
		pages = append(pages, body)
	}
	// A section title that opens two pages in a row is not a running header.
	pages[20] = "Migration Considerations\n\n" + pages[20]
	pages[21] = "Migration Considerations\n\n" + pages[21]

	out, _ := stripBoilerplate(pages)
	for i := 10; i < 16; i++ {
		if strings.Contains(out[i], "TD-VMM-Communication Scenarios") {
			t.Errorf("page %d still carries the chapter running header: %q", i, out[i])
		}
	}
	if !strings.Contains(out[20], "Migration Considerations") {
		t.Errorf("a title on two consecutive pages was stripped: %q", out[20])
	}
}

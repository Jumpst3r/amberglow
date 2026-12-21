package mcpserver

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Jumpst3r/amberglow/backend/conversation"
	"github.com/Jumpst3r/amberglow/backend/db"
)

// ── present_answer validation ───────────────────────────────────────────

const tdxText = "TD Migration does not migrate the HKIDs – a free HKID is assigned to the TD created on the destination platform.\n" +
	"All TD private memory is protected during transport from the source platform to the destination platform using an intermediate encryption performed using the MSK negotiated via the Migration TDs."

func withDocs(t *testing.T, docs map[string]string) {
	t.Helper()
	chunks := map[string][]docChunk{}
	for id, text := range docs {
		chunks[id] = []docChunk{{text: text, page: 1}}
	}
	withChunks(t, chunks)
}

func withChunks(t *testing.T, docs map[string][]docChunk) {
	t.Helper()
	prevChunks, prevMeta := docChunksFetcher, docMetaFetcher
	docChunksFetcher = func(_ context.Context, _ string, id string) ([]docChunk, error) { return docs[id], nil }
	docMetaFetcher = func(id string) (*docMeta, error) {
		if _, ok := docs[id]; !ok {
			return nil, nil
		}
		return &docMeta{fileName: id + ".pdf", description: "Title of " + id, authors: "A. Author", version: "v2", pageCount: 10}, nil
	}
	t.Cleanup(func() { docChunksFetcher, docMetaFetcher = prevChunks, prevMeta })
}

func TestValidateAnswerAcceptsAFaithfulAnswer(t *testing.T) {
	withDocs(t, map[string]string{"doc-1": tdxText})
	sources := []mcpSource{{DocID: "doc-1", Text: tdxText}}
	md := "Memory is re-encrypted in transit [^1|All TD private memory is protected during transport from the source platform to the destination platform]."
	problems, err := validateAnswer(context.Background(), "me", sources, md, nil)
	if err != nil || len(problems) != 0 {
		t.Fatalf("problems = %v, err = %v", problems, err)
	}
}

func TestValidateAnswerRejectsWhatTheAuditSent(t *testing.T) {
	withDocs(t, map[string]string{"doc-1": tdxText})
	sources := []mcpSource{
		{DocID: "doc-1", Text: tdxText},
		{DocID: "x", Text: "placeholder 2"},
		{DocID: "doc-1", Text: "Text the document never contained, invented to back a claim."},
	}
	md := "Bad quote [^1|this text does not appear anywhere]. Out of range [^9|foo]. " +
		"Ellipsis [^1|TD Migration does not ... HKIDs]."
	problems, err := validateAnswer(context.Background(), "me", sources, md, nil)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(problems, "\n")
	for _, want := range []string{
		"[Source 2] names doc_id x",
		"[Source 3] text does not appear in document doc-1",
		"is not in [Source 1]",
		"cites [Source 9], but only 3 source(s)",
		"ellipsis",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("problems do not mention %q:\n%s", want, joined)
		}
	}
}

func TestValidateAnswerChecksParts(t *testing.T) {
	withDocs(t, map[string]string{"doc-1": tdxText})
	sources := []mcpSource{{DocID: "doc-1", Text: tdxText}}
	parts := []mcpAnswerPart{{
		Markdown:   "HKIDs are not migrated {cite:0}, and {cite:3}.",
		References: []mcpAnswerReference{{SourceIndex: 1, Quote: "TD Migration does not migrate the HKIDs"}},
	}}
	problems, _ := validateAnswer(context.Background(), "me", sources, "", parts)
	if len(problems) != 1 || !strings.Contains(problems[0], "{cite:3}") {
		t.Errorf("problems = %v; want only the dangling {cite:3}", problems)
	}
}

func TestValidateAnswerRequiresCitations(t *testing.T) {
	withDocs(t, map[string]string{"doc-1": tdxText})
	problems, _ := validateAnswer(context.Background(), "me", []mcpSource{{DocID: "doc-1", Text: tdxText}}, "No citations here.", nil)
	if len(problems) != 1 || !strings.Contains(problems[0], "cites nothing") {
		t.Errorf("problems = %v", problems)
	}
}

func TestValidateAnswerRequiresSources(t *testing.T) {
	withDocs(t, map[string]string{})
	problems, _ := validateAnswer(context.Background(), "me", nil, "A claim with no source.", nil)
	joined := strings.Join(problems, "\n")
	if !strings.Contains(joined, "no sources") || !strings.Contains(joined, "cites nothing") {
		t.Errorf("problems = %v", problems)
	}
}

// What a page shows about a source comes from the library, whatever the
// caller sent.
func TestValidateAnswerTakesSourceMetadataFromTheLibrary(t *testing.T) {
	second := "All TD private memory is protected during transport from the source platform to the destination platform using an intermediate encryption performed using the MSK negotiated via the Migration TDs."
	withChunks(t, map[string][]docChunk{"doc-1": {
		{text: "TD Migration does not migrate the HKIDs – a free HKID is assigned to the TD created on the destination platform.", page: 4, sectionHeading: "Keys"},
		{text: second, page: 5, sectionHeading: "Transport"},
	}})
	sources := []mcpSource{
		{DocID: "doc-1", Text: second, Page: 99, SectionHeading: "Forged", FileName: "forged.pdf", Description: "A paper nobody wrote", Authors: "Someone Famous", Version: "x"},
		{DocID: "doc-1", Text: second, Page: 5, SectionHeading: "Transport"},
	}
	md := "Memory is re-encrypted in transit [^1|All TD private memory is protected during transport] [^2|using an intermediate encryption]."
	problems, err := validateAnswer(context.Background(), "me", sources, md, nil)
	if err != nil || len(problems) != 0 {
		t.Fatalf("problems = %v, err = %v", problems, err)
	}
	got := sources[0]
	if got.FileName != "doc-1.pdf" || got.Description != "Title of doc-1" || got.Authors != "A. Author" || got.Version != "v2" {
		t.Errorf("metadata not replaced: %+v", got)
	}
	if got.Page != 5 || got.SectionHeading != "Transport" {
		t.Errorf("page/section = %d %q; want the chunk's 5 \"Transport\"", got.Page, got.SectionHeading)
	}
	if sources[1].Page != 5 {
		t.Errorf("a correct page was changed to %d", sources[1].Page)
	}
}

func TestStripRawHTML(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{`Claim <sup data-cite="1" data-src="1">1</sup> here.`, "Claim 1 here."},
		{`<img src="/api/auth/logout">Text<!-- hidden -->.`, "Text."},
		{"Keep `<div>` in code, a < b, and <https://example.org>.", "Keep `<div>` in code, a < b, and <https://example.org>."},
		{"```html\n<p>kept</p>\n```\n<p>dropped</p>", "```html\n<p>kept</p>\n```\ndropped"},
		{"Line one<br>\nline <span\nclass=\"x\">two</span>", "Line one\nline two"},
	} {
		if got := stripRawHTML(tc.in); got != tc.want {
			t.Errorf("stripRawHTML(%q) = %q; want %q", tc.in, got, tc.want)
		}
	}
}

// A source stitched from overlapping neighbour chunks is still genuine.
func TestSourceTextInDocumentToleratesStitchedChunks(t *testing.T) {
	doc := "First chunk sentence about migration keys.\nSecond chunk sentence about session keys and transport."
	folded := conversation.FoldForMatch(doc)
	stitched := "First chunk sentence about migration keys.\nSecond chunk sentence about session keys and transport."
	if !sourceTextInDocument(stitched, folded) {
		t.Error("stitched source rejected")
	}
	if sourceTextInDocument("A paragraph that is in no chunk of this document at all.", folded) {
		t.Error("foreign source accepted")
	}
}

// ── metadata validation ─────────────────────────────────────────────────

func TestMetadataNormalizers(t *testing.T) {
	for _, tc := range []struct {
		fn      func(string) (string, error)
		in, out string
		bad     bool
	}{
		{normalizeYear, "2013", "2013", false},
		{normalizeYear, "not-a-year", "", true},
		{normalizeYear, "13", "", true},
		{normalizeYear, "", "", false},
		{normalizeDOI, "https://doi.org/10.48550/arXiv.1301.1299", "10.48550/arXiv.1301.1299", false},
		{normalizeDOI, "doi:10.1145/3578359.3593038", "10.1145/3578359.3593038", false},
		{normalizeDOI, "arXiv:1301.1299", "", true},
		{normalizePages, "31-", "", true},
		{normalizePages, "31–42", "31-42", false},
		{normalizePages, "31--42", "31-42", false},
		{normalizePages, "e1234", "e1234", false},
		{normalizePages, "S12-S20", "S12-S20", false},
	} {
		got, err := tc.fn(tc.in)
		if (err != nil) != tc.bad || got != tc.out {
			t.Errorf("normalize(%q) = %q, %v; want %q, bad=%v", tc.in, got, err, tc.out, tc.bad)
		}
	}
}

// ── list_documents ──────────────────────────────────────────────────────

func TestFilterByCollectionPathIncludesSubCollections(t *testing.T) {
	docs := []db.Document{
		{ID: "1", Collection: "Agentic-Security/Defenses"},
		{ID: "2", Collection: "Agentic-Security"},
		{ID: "3", Collection: "Agentic-Security-Old"},
		{ID: "4", Collection: "TEE", Collections: []string{"TEE", "Agentic-Security/Benchmarks"}},
	}
	got := filterByCollectionPath(docs, "Agentic-Security")
	ids := []string{}
	for _, d := range got {
		ids = append(ids, d.ID)
	}
	if strings.Join(ids, ",") != "1,2,4" {
		t.Errorf("filtered ids = %v; want 1,2,4", ids)
	}
}

func TestFormatDocumentPagePagesAndShowsTags(t *testing.T) {
	var docs []db.Document
	for i := 0; i < 5; i++ {
		docs = append(docs, db.Document{ID: string(rune('a' + i)), FileName: "f.pdf", Description: "T", Tags: []db.Tag{{Name: "zz"}}})
	}
	out := formatDocumentPage(docs, "your library", 1, 2, false)
	for _, want := range []string{"5 document(s) in your library; showing 2–3.", "Tags: zz", "2 more: call again with offset=3.", "Pages: unknown"} {
		if !strings.Contains(out, want) {
			t.Errorf("page output lacks %q:\n%s", want, out)
		}
	}
	if compact := formatDocumentPage(docs, "x", 0, 50, true); strings.Count(compact, "\n") != 7 {
		t.Errorf("compact output is not one line per document:\n%s", compact)
	}
}

func TestPublishedLineDoesNotRepeatTheYear(t *testing.T) {
	if got := publishedLine("NeurIPS 2025, San Diego, CA, USA, 2025", "2025"); got != "NeurIPS 2025, San Diego, CA, USA, 2025" {
		t.Errorf("got %q", got)
	}
	if got := publishedLine("CoRR", "2013"); got != "CoRR 2013" {
		t.Errorf("got %q", got)
	}
}

// ── duplicates and related work ─────────────────────────────────────────

func TestGroupDuplicates(t *testing.T) {
	now := time.Now()
	dup := "b"
	docs := []db.Document{
		{ID: "a", Description: "Automated Variational Inference in Probabilistic Programming", Authors: "David Wingate, Theophane Weber", DOI: "10.48550/arXiv.1301.1299", CreatedAt: now},
		{ID: "b", Description: "Automated Variational Inference in Probabilistic Programming", Authors: "David Wingate", DOI: "10.48550/ARXIV.1301.1299", CreatedAt: now.Add(time.Hour)},
		{ID: "c", Description: "About Time: On The Challenges Of Temporal Guarantees", Authors: "Fritz Alder", CreatedAt: now},
		{ID: "d", Description: "About time: on the challenges of temporal guarantees!", Authors: "F. Alder", CreatedAt: now.Add(time.Hour)},
		{ID: "e", Description: "About Time: On The Challenges Of Temporal Guarantees", Authors: "Someone Else", CreatedAt: now},
		{ID: "f", Description: "Unrelated", PossibleDuplicateOf: &dup, PossibleDuplicateSignal: "content_hash", CreatedAt: now.Add(2 * time.Hour)},
	}
	groups := groupDuplicates(docs)
	if len(groups) != 2 {
		t.Fatalf("got %d groups, want 2: %+v", len(groups), groups)
	}
	sizes := map[int]bool{}
	for _, g := range groups {
		sizes[len(g.docs)] = true
	}
	if !sizes[3] || !sizes[2] {
		t.Errorf("group sizes = %v; want the AVI group of 3 (DOI + flag) and the About Time pair", sizes)
	}
}

func TestRelatedWorkMergesSpellingsAndDropsHeldPapers(t *testing.T) {
	groups := []db.ExternalCitationGroup{
		{Title: "Controlled-Channel Attacks: Deterministic Side Channels for Untrusted Operating Systems", DOI: "10.1109/sp.2015.45", CitingDocs: []string{"1", "2"}},
		{Title: "Controlled-channel attacks: deterministic side channels for untrusted operating systems", CitingDocs: []string{"2", "3"}},
		{Title: "Efficient Robust Private Set Intersection", DOI: "10.1007/978-3-642-01957-9_8", CitingDocs: []string{"1", "4"}},
	}
	works := mergeCitationGroups(groups)
	if len(works) != 2 {
		t.Fatalf("got %d works, want 2", len(works))
	}
	for _, w := range works {
		if strings.HasPrefix(w.title, "Controlled") && len(w.citing) != 3 {
			t.Errorf("merged citing set = %v; want 3 documents", w.citing)
		}
	}
	held := []db.Document{{Description: "Efficient Robust Private Set Intersection", DOI: "10.1504/IJACT.2012.048080"}}
	left := dropWorksInLibrary(works, held)
	if len(left) != 1 || !strings.HasPrefix(left[0].title, "Controlled") {
		t.Errorf("after dropping held papers: %+v", left)
	}
}

// ── ingestion ───────────────────────────────────────────────────────────

func TestArxivDOI(t *testing.T) {
	for in, want := range map[string]string{
		"https://arxiv.org/pdf/1301.1299":     "10.48550/arXiv.1301.1299",
		"https://arxiv.org/abs/2605.15030v2":  "10.48550/arXiv.2605.15030",
		"https://www.usenix.org/system/x.pdf": "",
	} {
		if got := arxivDOI(in); got != want {
			t.Errorf("arxivDOI(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestStagePDFRejectsNonPDF(t *testing.T) {
	if p, msg := stagePDF(strings.NewReader("<!doctype html><html>landing page</html>"), 1<<20); p != nil || !strings.Contains(msg, "not a PDF") {
		t.Errorf("HTML staged: %v %q", p, msg)
	}
	p, msg := stagePDF(strings.NewReader("%PDF-1.7\n...binary..."), 1<<20)
	if p == nil {
		t.Fatalf("PDF refused: %q", msg)
	}
	defer p.discard()
	if _, err := os.Stat(p.path); err != nil || filepath.Ext(p.path) != ".pdf" || p.hash == "" {
		t.Errorf("staged = %+v, stat err %v", p, err)
	}
	if p2, msg := stagePDF(strings.NewReader("%PDF-"+strings.Repeat("x", 100)), 10); p2 != nil || !strings.Contains(msg, "exceeds") {
		t.Errorf("oversize staged: %q", msg)
	}
}

// ── small helpers ───────────────────────────────────────────────────────

func TestParsePageRange(t *testing.T) {
	if a, b, err := parsePageRange("2-4"); err != nil || a != 2 || b != 4 {
		t.Errorf("2-4 → %d %d %v", a, b, err)
	}
	if a, b, err := parsePageRange("7"); err != nil || a != 7 || b != 7 {
		t.Errorf("7 → %d %d %v", a, b, err)
	}
	for _, bad := range []string{"0", "5-3", "1-20", "x"} {
		if _, _, err := parsePageRange(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestMovedFrom(t *testing.T) {
	docs := []*db.Document{{Collection: "ML"}, {Collection: "ML"}, {Collection: ""}, {Collection: "Dest"}}
	if got := movedFrom(docs, "Dest"); got != "ML (2), no collection" {
		t.Errorf("movedFrom = %q", got)
	}
}

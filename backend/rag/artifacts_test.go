package rag

import "testing"

func TestCanonicalArtifactURL(t *testing.T) {
	tests := []struct {
		raw, wantURL, wantProvider string
		wantOK                     bool
	}{
		{"https://github.com/acme/project/?utm_source=paper#readme", "https://github.com/acme/project", "GitHub", true},
		{"www.zenodo.org/records/1234/", "https://zenodo.org/records/1234", "Zenodo", true},
		{"https://github.com/acme/project).", "https://github.com/acme/project", "GitHub", true},
		{"https://example.org/code", "", "", false},
	}
	for _, test := range tests {
		gotURL, gotProvider, gotOK := canonicalArtifactURL(test.raw)
		if gotURL != test.wantURL || gotProvider != test.wantProvider || gotOK != test.wantOK {
			t.Errorf("canonicalArtifactURL(%q) = (%q, %q, %v), want (%q, %q, %v)", test.raw, gotURL, gotProvider, gotOK, test.wantURL, test.wantProvider, test.wantOK)
		}
	}
}

func TestArtifactCandidateScoresContextAndKeepsPage(t *testing.T) {
	candidate, ok := makeArtifactCandidate("https://github.com/acme/project.", 7, "Our source code and model weights are available at https://github.com/acme/project.")
	if !ok {
		t.Fatal("expected GitHub candidate")
	}
	if candidate.CanonicalURL != "https://github.com/acme/project" || candidate.Page != 7 {
		t.Fatalf("unexpected candidate: %+v", candidate)
	}
	if candidate.OriginalURL != "https://github.com/acme/project" {
		t.Errorf("OriginalURL = %q, want cleaned URL", candidate.OriginalURL)
	}
	if candidate.HeuristicScore <= 1 {
		t.Errorf("context should increase score, got %d", candidate.HeuristicScore)
	}
}

func TestCleanArtifactURLKeepsURLDelimitersWhenBalanced(t *testing.T) {
	got := cleanArtifactURL("https://github.com/acme/project_(paper).")
	if got != "https://github.com/acme/project_(paper)" {
		t.Fatalf("cleanArtifactURL removed a balanced delimiter: %q", got)
	}
}

func TestQPDFURIHelpers(t *testing.T) {
	page := qpdfObjectValue(map[string]any{"value": map[string]any{"/Annots": []any{"9 0 R"}}})
	if page == nil || len(qpdfReferences(page["/Annots"])) != 1 {
		t.Fatalf("could not unwrap qpdf page object: %v", page)
	}
	refs := qpdfReferences([]any{"9 0 R", "not a reference"})
	if len(refs) != 1 || refs[0] != "9 0 R" {
		t.Fatalf("references = %v", refs)
	}
	uris := qpdfURIs(map[string]any{"/A": map[string]any{"/URI": "u:https://gitlab.com/acme/project"}})
	if len(uris) != 1 || uris[0] != "https://gitlab.com/acme/project" {
		t.Fatalf("URIs = %v", uris)
	}
}

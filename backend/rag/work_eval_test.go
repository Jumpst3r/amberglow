package rag

import (
	"path/filepath"
	"testing"
)

func loadEvalSet(t *testing.T) []WorkEvalCase {
	t.Helper()
	cases, err := LoadWorkEvalCases(filepath.Join("testdata", "workeval", "cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(cases) < 50 {
		t.Fatalf("the evaluation set has %d cases; it should keep at least 50", len(cases))
	}
	return cases
}

// The pattern checks and normalisation never turn a right answer wrong: the
// expected answer, fed through them, still scores on every field.
func TestWorkEvalSetSurvivesChecks(t *testing.T) {
	for _, c := range loadEvalSet(t) {
		in := c.Input()
		got := finishInference(c.Expect.AsAnswer(), in.text(), in.Info)
		for _, check := range c.Expect.Score(got) {
			// The authors and title in AsAnswer are fragments, and an ISBN
			// only comes from the pages; those are the model's to get right
			// or the next test's.
			if check.Field == EvalISBN || check.Field == EvalAuthors || check.Field == EvalTitle {
				continue
			}
			if !check.OK {
				t.Errorf("%s: %s", c.Name, check.Detail)
			}
		}
	}
}

// Where the pages carry an identifier only one kind of work has, the pattern
// checks find it, and a vague answer is corrected to the expected type.
func TestWorkEvalSetSignals(t *testing.T) {
	for _, c := range loadEvalSet(t) {
		text := c.Input().text()
		s := detectSignals(text)
		if c.Expect.ISBN != "" && s.ISBN != c.Expect.ISBN {
			t.Errorf("%s: ISBN %q, want %q", c.Name, s.ISBN, c.Expect.ISBN)
		}
		if s.Standard != "" && !c.Expect.AcceptsType("standard") {
			t.Errorf("%s: a standard's number %q was found in a %s", c.Name, s.Standard, c.Expect.ItemType)
		}
		if c.Expect.ItemType == "standard" && s.Standard != "" {
			got := finishInference(modelAnswer{ItemType: unknownItemType}, text, nil)
			if got.ItemType != "standard" || got.Number == "" {
				t.Errorf("%s: an unknown answer was not corrected to a standard: %+v", c.Name, got)
			}
		}
		if s.ArXivID != "" && !c.Expect.AcceptsType("preprint") {
			t.Errorf("%s: arXiv stamp on a %s", c.Name, c.Expect.ItemType)
		}
	}
}

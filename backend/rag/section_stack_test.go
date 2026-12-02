package rag

import "testing"

func TestSectionStack_BuildsBreadcrumb(t *testing.T) {
	s := newSectionStack()
	s.push("4 Evaluation")
	s.push("4.2 Strlen Attack")
	if got, want := s.breadcrumb(), "4 Evaluation > 4.2 Strlen Attack"; got != want {
		t.Errorf("breadcrumb = %q, want %q", got, want)
	}
}

func TestSectionStack_TruncatesOnHigherLevel(t *testing.T) {
	s := newSectionStack()
	s.push("4 Evaluation")
	s.push("4.2 Strlen Attack")
	s.push("5 Discussion")
	if got := s.breadcrumb(); got != "5 Discussion" {
		t.Errorf("expected stack to truncate to 'Discussion', got %q", got)
	}
}

func TestSectionStack_FillsMissingParent(t *testing.T) {
	// Pushing "3.2 Foo" while the level-1 slot still holds a stale
	// "Related Work" must reset level 1 to a synthetic placeholder
	// matching the new heading's prefix.
	s := newSectionStack()
	s.push("2 Related Work")
	s.push("3.2 OPRF Evaluation")
	if got := s.breadcrumb(); got != "3 > 3.2 OPRF Evaluation" {
		t.Errorf("expected synthetic '3' parent, got %q", got)
	}
}

func TestSectionStack_UnnumberedClearsStack(t *testing.T) {
	s := newSectionStack()
	s.push("4 Evaluation")
	s.push("4.2 Strlen Attack")
	s.push("Acknowledgments")
	if got := s.breadcrumb(); got != "Acknowledgments" {
		t.Errorf("expected unnumbered heading to clear ancestors, got %q", got)
	}
}

func TestSectionStack_RomanIsLevelOne(t *testing.T) {
	s := newSectionStack()
	s.push("I. INTRODUCTION")
	s.push("II. MOBILE PHONE NUMBER PREFIX DATABASE")
	if got := s.breadcrumb(); got != "II. MOBILE PHONE NUMBER PREFIX DATABASE" {
		t.Errorf("Roman headings should replace level 1, got %q", got)
	}
}

// IEEE-style lettered subsections (A., B., …) nest under the most
// recent level-1, typically a multi-letter Roman heading.
func TestSectionStack_LetteredNestsUnderRoman(t *testing.T) {
	s := newSectionStack()
	s.push("II. BACKGROUND")
	s.push("A. Setting")
	if got := s.breadcrumb(); got != "II. BACKGROUND > A. Setting" {
		t.Errorf("expected lettered subsection nested under Roman, got %q", got)
	}
	s.push("B. Notation")
	if got := s.breadcrumb(); got != "II. BACKGROUND > B. Notation" {
		t.Errorf("expected B. to replace A. at level 2, got %q", got)
	}
	s.push("III. METHODOLOGY")
	if got := s.breadcrumb(); got != "III. METHODOLOGY" {
		t.Errorf("expected new Roman to truncate stack, got %q", got)
	}
}

// Single-letter Romans that arrive while a multi-letter Roman is
// active are demoted to lettered subsections (avoids "I. → II. → C. →
// D." being interpreted as four top-level sections).
func TestSectionStack_DemotesSingleLetterRomanUnderMultiLetterRoman(t *testing.T) {
	s := newSectionStack()
	s.push("IV. RESULTS")
	s.push("C. EXPLAINABLE AI")
	if got := s.breadcrumb(); got != "IV. RESULTS > C. EXPLAINABLE AI" {
		t.Errorf("expected single-letter Roman demoted to level 2, got %q", got)
	}
}

// When a numbered child like "4.3 Foo" is pushed but the parent slot
// has been clobbered, history-based recovery should restore the
// previously-seen "4 Real Title" as the parent rather than
// synthesising a bare "4".
func TestSectionStack_RecoversParentFromHistory(t *testing.T) {
	s := newSectionStack()
	s.push("4 SEV-Step Design")
	s.push("4.2 User Space API")
	// A misdetected unnumbered heading clobbers the stack.
	s.push("Limitations")
	// The next legitimate child should bring back "4 SEV-Step Design".
	s.push("4.3 Single Stepping")
	if got := s.breadcrumb(); got != "4 SEV-Step Design > 4.3 Single Stepping" {
		t.Errorf("expected history-recovered parent, got %q", got)
	}
}

// A whitepaper whose top level is lettered ("D. …", "H. …") must not nest
// each section under the first: that labelled every later chunk of the
// Intel TDX overview "D. SECURE INTERRUPT … > H. VM PRESERVING UPDATES".
func TestSectionStack_LetteredTopLevelSiblings(t *testing.T) {
	s := newSectionStack()
	s.push("D. SECURE INTERRUPT & EXCEPTION DELIVERY")
	s.push("H. VM PRESERVING UPDATES")
	if got := s.breadcrumb(); got != "H. VM PRESERVING UPDATES" {
		t.Errorf("breadcrumb = %q, want the sibling alone", got)
	}
	s = newSectionStack()
	s.push("A. Motivation")
	s.push("B. Design")
	s.push("C. Evaluation")
	if got := s.breadcrumb(); got != "C. Evaluation" {
		t.Errorf("breadcrumb = %q, want %q", got, "C. Evaluation")
	}
}

// Lettered subsections under a single-letter Roman level-1 still nest.
func TestSectionStack_LetteredUnderSingleLetterRoman(t *testing.T) {
	s := newSectionStack()
	s.push("I. INTRODUCTION")
	s.push("A. Motivation")
	if got := s.breadcrumb(); got != "I. INTRODUCTION > A. Motivation" {
		t.Errorf("breadcrumb = %q", got)
	}
	s.push("C. Contributions")
	if got := s.breadcrumb(); got != "I. INTRODUCTION > C. Contributions" {
		t.Errorf("breadcrumb = %q", got)
	}
	s.push("V. EVALUATION")
	s.push("A. Setup")
	if got := s.breadcrumb(); got != "V. EVALUATION > A. Setup" {
		t.Errorf("breadcrumb = %q", got)
	}
}

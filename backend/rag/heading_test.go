package rag

import "testing"

func TestDetectHeading(t *testing.T) {
	cases := []struct {
		in     string
		want   string
		isHead bool
	}{
		{"Abstract", "Abstract", true},
		{"Introduction", "Introduction", true},
		{"INTRODUCTION", "Introduction", true},
		{"References", "References", true},
		{"1 Introduction", "1 Introduction", true},
		{"2.3 Related Work", "2.3 Related Work", true},
		{"3.1.4 Threat Model", "3.1.4 Threat Model", true},
		{"Threat Model", "Threat Model", true},

		// Negatives — must not match.
		{"This is a sentence.", "", false},
		{"As shown in Figure 1, we observe", "", false},
		{"1. We propose a new method", "", false},
		{"see Section 3 for details", "", false},
		{"", "", false},
		{"abstract: this is the start of an inline abstract", "", false},
		{"In conclusion,", "", false},

		// Sentences beginning with a digit must not pass as headings.
		{"3 Some messengers like WhatsApp and Signal allow", "", false},
		{"169 We also must choose the number of hash functions", "", false},
		{"2 Another important optimization is the use of PIR", "", false},

		// Decimal-style numeric prefixes ("13.05", "211.30") and
		// leading integers above 30 must be rejected.
		{"13.05 AES-GC-PSI", "", false},
		{"211.30 AES-GC-PSI", "", false},

		// Single-word numbered bodies are accepted only when the body
		// is on the section-name allowlist.
		{"1 Online", "", false},
		{"16 Communication", "", false},
		{"2 Preliminaries", "2 Preliminaries", true},
		{"6 Performance", "6 Performance", true},

		// Roman-numeral headings, including pdftotext-style drop caps.
		{"I. INTRODUCTION", "I. INTRODUCTION", true},
		{"I. I NTRODUCTION", "I. INTRODUCTION", true},
		{"VI. M ITIGATION T ECHNIQUES", "VI. MITIGATION TECHNIQUES", true},

		// Bare common nouns must NOT match as standalone headings —
		// they double as paragraph-leading bold words ("Protocol.
		// Our protocol …") and table column headers, generating
		// thousands of false positives across the corpus.
		{"Protocol", "", false},
		{"Protocols", "", false},
		{"Discussion", "", false},
		{"Setup", "", false},
		{"Setting", "", false},
		{"Design", "", false},
		{"Implementation", "", false},
		{"Evaluation", "", false},
		{"Performance", "", false},
		{"Security", "", false},
		{"Construction", "", false},
		{"Notation", "", false},
		{"Analysis", "", false},
		{"Summary", "", false},
		{"Overview", "", false},
		{"Methods", "", false},
		{"Method", "", false},
		{"Approach", "", false},
		{"Experiments", "", false},
		{"Results", "", false},

		// …but the same words ARE accepted when carried by a
		// numeric prefix — the section number is strong evidence.
		{"5 Protocol", "5 Protocol", true},
		{"5 Discussion", "5 Discussion", true},
		{"3 Design", "3 Design", true},
		{"5 Implementation", "5 Implementation", true},
		{"4 Evaluation", "4 Evaluation", true},
		{"6 Performance", "6 Performance", true},
		{"2 Construction", "2 Construction", true},
		{"3 Notation", "3 Notation", true},
		{"7 Analysis", "7 Analysis", true},

		// Caption-like fused lines must be rejected: pdftotext
		// emits the figure/table number on its own line and the
		// caption on the next, which would otherwise fuse into
		// "13 TABLE II" / "4 Fig. 3" headings.
		{"4 TABLE I", "", false},
		{"13 TABLE II", "", false},
		{"4 Fig. 3", "", false},
		{"5 Algorithm 2", "", false},
		{"7 Theorem", "", false},
		{"3 Lemma", "", false},
		{"2 Corollary", "", false},
		{"6 Proof", "", false},
		{"4 Equation", "", false},

		// Trailing-dot section numbers ("2.", "4.3.1.") used by
		// Elsevier and many ACM templates must be recognised.
		{"2. Background", "2 Background", true},
		{"4.3.1. Hashing to Bins", "4.3.1 Hashing to Bins", true},
		{"3. Related Work", "3 Related Work", true},

		// Headings still in commonHeadings (post-pruning) must
		// continue to match as bare standalones.
		{"Preliminaries", "Preliminaries", true},
		{"Limitations", "Limitations", true},
		{"Future Work", "Future Work", true},
		{"Methodology", "Methodology", true},
		{"Acknowledgments", "Acknowledgments", true},
		{"Appendix", "Appendix", true},

		// Section "0" must be rejected — papers don't number sections
		// from zero, and "0.918 Balanced accuracy" is a confusion-matrix
		// table cell, not a heading.
		{"0 Introduction", "", false},
		{"0.918 Balanced Accuracy", "", false},

		// Bodies whose first token starts with a digit are table cells.
		{"3 0.918 accuracy", "", false},

		// Question-form numbered headings (Emerald-style journals).
		{"2.2 How are money mules recruited?", "2.2 How are money mules recruited?", true},
		{"2.1 Who is a money mule?", "2.1 Who is a money mule?", true},
		{"2.3 Where does the money come from?", "2.3 Where does the money come from?", true},

		// Sentence-case noun-phrase headings — accepted when the body
		// has ≥2 preposition/article stopwords AND no finite verbs / no
		// sentence-subject pronouns.
		{"2.4 Role of money mules in the money laundering cycle",
			"2.4 Role of money mules in the money laundering cycle", true},
		{"3.5 Paying close attention to customers who make use of",
			"3.5 Paying close attention to customers who make use of", true},

		// Lettered IEEE-style level-2 subsections.
		{"A. AIM AND RESEARCH QUESTIONS", "A. AIM AND RESEARCH QUESTIONS", true},
		{"B. Search and Selection Process", "B. Search and Selection Process", true},
		{"E. FUTURE RESEARCH DIRECTIONS", "E. FUTURE RESEARCH DIRECTIONS", true},

		// Single-letter Romans matched as Roman headings; section_stack
		// demotes them to lettered when needed (covered by stack tests).
		{"C. EXPLAINABLE AI", "C. EXPLAINABLE AI", true},

		// ALL-CAPS standalone section names admitted only when
		// rendered uppercase. The mixed-case versions stay rejected.
		{"RESULTS", "Results", true},
		{"DISCUSSION", "Discussion", true},
		{"MATERIALS AND METHODS", "Materials and Methods", true},

		// Negative: wrapped sentences with subject pronouns or finite
		// verbs must still be rejected even with the relaxed cap.
		{"3 Some messengers like WhatsApp and Signal allow", "", false},
		{"169 We also must choose the number of hash functions", "", false},
		{"2 Another important optimization is the use of PIR", "", false},
		{"4 The result is that we found a new attack", "", false},
	}

	for _, tc := range cases {
		got, ok := DetectHeading(tc.in)
		if ok != tc.isHead {
			t.Errorf("DetectHeading(%q) isHeading = %v, want %v", tc.in, ok, tc.isHead)
			continue
		}
		if got != tc.want {
			t.Errorf("DetectHeading(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestDetectHeading_ZeroPaddedTopLevel(t *testing.T) {
	for _, tc := range []struct {
		line string
		want string
		ok   bool
	}{
		{"03. Threat Model Overview", "03 Threat Model Overview", true},
		{"01 Introduction", "01 Introduction", true},
		{"00 Preface", "", false},
		{"3.05 Measured Latency", "", false},
		{"03.1 Threat Model", "", false},
	} {
		got, ok := DetectHeading(tc.line)
		if ok != tc.ok || got != tc.want {
			t.Errorf("DetectHeading(%q) = %q, %v; want %q, %v", tc.line, got, ok, tc.want, tc.ok)
		}
	}
}

// A titled heading with a subtitle after a colon is still a heading; rejected,
// its body was filed under the previous section ("8.7.1 Overview").
func TestDetectHeading_ColonSubtitle(t *testing.T) {
	got, ok := DetectHeading("8.8. Security Analysis: Achieving Memory Migration Security Objectives")
	if !ok || got != "8.8 Security Analysis: Achieving Memory Migration Security Objectives" {
		t.Errorf("got %q, %v", got, ok)
	}
	// A sentence with a colon is not.
	if got, ok := DetectHeading("3 Note that: the results hold"); ok {
		t.Errorf("sentence accepted as heading: %q", got)
	}
}

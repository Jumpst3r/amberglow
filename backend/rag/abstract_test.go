package rag

import "testing"

func TestExtractAbstractHeading(t *testing.T) {
	items := []DocItem{
		{Text: "A Paper About Things", Page: 1},
		{Text: "∗ Corresponding author: someone@example.com", Page: 1, Heading: "Abstract"},
		{Text: "We present a system that does something useful, and we evaluate it on a corpus of documents. The results show that it works well in practice and generalises across domains.", Page: 1, Heading: "Abstract"},
		{Text: "CCS CONCEPTS • Security and privacy", Page: 1, Heading: "Abstract"},
		{Text: "Body text of the introduction section goes here.", Page: 1, Heading: "1 Introduction"},
	}
	got := ExtractAbstract(items)
	want := "We present a system that does something useful, and we evaluate it on a corpus of documents. The results show that it works well in practice and generalises across domains."
	if got != want {
		t.Errorf("abstract = %q, want %q", got, want)
	}
}

// A two-column page whose centred title-block elements sort into a phantom
// middle column puts the "Abstract" heading *after* the abstract body, so
// the heading collects author names and the tail of the right column. The
// positional fallback must recover the real abstract paragraph.
func TestExtractAbstractMisplacedHeading(t *testing.T) {
	items := []DocItem{
		{Text: "[19] Goguen and Meseguer. Security policies and security models.", Page: 1, Heading: MetaHeading},
		{Text: "System-Level Defense against Indirect Prompt Injection Attacks: An Information Flow Control Perspective", Page: 1},
		{Text: "Large Language Model-based systems (LLM systems) are information and query processing systems that use LLMs to plan operations from natural-language prompts. To tackle this problem, we present a system-level defense based on the principles of information flow control.", Page: 1},
		{Text: "The ability of Large Language Models (LLMs) to effectively interpret natural language has rapidly upended the landscape.", Page: 1, Heading: "Introduction"},
		{Text: "∗ Corresponding Author: Fangzhou Wu <fwu89@wisc.edu>.", Page: 1, Heading: "Introduction"},
		{Text: "Fangzhou Wu 1∗ Ethan Cecchetti 1", Page: 1, Heading: "Introduction"},
		{Text: "Chaowei Xiao 1", Page: 1, Heading: "Abstract"},
		{Text: "major companies like Apple through its recent announcement of Apple Intelligence for upcoming devices [1].", Page: 1, Heading: "Abstract"},
		{Text: "Unfortunately, the simple structure of these systems raises serious security and privacy concerns, because an attacker can place malicious prompt material in data the system reads.", Page: 1, Heading: "Abstract"},
	}
	got := ExtractAbstract(items)
	want := items[2].Text
	if got != want {
		t.Errorf("abstract = %q, want %q", got, want)
	}
}

func TestExtractAbstractInlinePrefix(t *testing.T) {
	items := []DocItem{
		{Text: "A Paper About Things", Page: 1},
		{Text: "Abstract— We present a system that does something useful, and we evaluate it on a corpus of documents. The results show that it works well in practice.", Page: 1},
		{Text: "Index Terms—security, systems", Page: 1},
	}
	want := "We present a system that does something useful, and we evaluate it on a corpus of documents. The results show that it works well in practice."
	if got := ExtractAbstract(items); got != want {
		t.Errorf("abstract = %q, want %q", got, want)
	}
}

func TestExtractAbstractNone(t *testing.T) {
	items := []DocItem{
		{Text: "A Report Without An Abstract", Page: 1},
		{Text: "The introduction starts right away and runs on for a while about the background of the work, which is long enough to clear the length bar for a fallback abstract but sits under a section heading.", Page: 1, Heading: "1 Introduction"},
	}
	if got := ExtractAbstract(items); got != "" {
		t.Errorf("abstract = %q, want empty", got)
	}
}

// A multi-paragraph abstract split across a column break must be reassembled
// by the positional fallback, but an unrelated following block must not be.
func TestExtractAbstractPositionalContinuation(t *testing.T) {
	items := []DocItem{
		{Text: "Some Title Of A Paper That Is Not Long Enough To Be Mistaken For An Abstract Paragraph", Page: 1},
		{Text: "We present a system that does something useful, and we evaluate it on a corpus of documents, showing that the approach generalises across several domains and remains efficient even as the corpus of documents grows well beyond the sizes reported in earlier work on the", Page: 1},
		{Text: "same problem. Our code is released publicly.", Page: 1},
		{Text: "Unrelated trailing block that should not be swallowed.", Page: 1},
	}
	want := "We present a system that does something useful, and we evaluate it on a corpus of documents, showing that the approach generalises across several domains and remains efficient even as the corpus of documents grows well beyond the sizes reported in earlier work on the same problem. Our code is released publicly."
	if got := ExtractAbstract(items); got != want {
		t.Errorf("abstract = %q, want %q", got, want)
	}
}

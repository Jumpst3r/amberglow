package conversation

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/llm"
)

func markerTestRefs() []AnswerReference {
	return []AnswerReference{
		{SourceIndex: 1, Quote: "jointly learns semantic segmentation and saliency detection"},
		{SourceIndex: 2, Quote: "edge-aware guidance to fuse RGB and thermal"},
	}
}

func markerTestSources() []Source {
	return []Source{
		{Text: "SOSD-Net jointly learns semantic segmentation and saliency detection with depth.", Score: 0.8},
		{Text: "EGFNet uses edge-aware guidance to fuse RGB and thermal features.", Score: 0.8},
	}
}

func TestNormalizeCiteMarkers(t *testing.T) {
	tests := []struct {
		name     string
		md       string
		refs     []AnswerReference
		want     string
		remapped int
		invalid  int
	}{
		{name: "local markers untouched", md: "A. {cite:0} B. {cite:1}", refs: markerTestRefs(), want: "A. {cite:0} B. {cite:1}"},
		// The failure behind false refusals: {cite:2} meant [Source 2].
		{name: "source number out of range", md: "B. {cite:2}", refs: markerTestRefs(), want: "B. {cite:1}", remapped: 1},
		// {cite:1} meant [Source 1] but is in range: read locally it would
		// cite the EGFNet quote. The out-of-range {cite:2} disambiguates.
		{name: "source numbers partly in range", md: "A. {cite:1} B. {cite:2}", refs: markerTestRefs(), want: "A. {cite:0} B. {cite:1}", remapped: 2},
		{name: "square brackets", md: "A. [cite:0]", refs: markerTestRefs(), want: "A. {cite:0}"},
		{name: "inner spaces", md: "A. { cite : 1 }", refs: markerTestRefs(), want: "A. {cite:1}"},
		{name: "several indices in one marker", md: "Both. {cite:0, 1}", refs: markerTestRefs(), want: "Both. {cite:0}{cite:1}"},
		{name: "several source numbers in one marker", md: "Both. {cite:1;2}", refs: markerTestRefs(), want: "Both. {cite:0}{cite:1}", remapped: 2},
		{name: "fits neither reading", md: "A. {cite:0} C. {cite:7}", refs: markerTestRefs(), want: "A. {cite:0} C. {cite:7}", invalid: 1},
		{name: "repeated source picks first reference", md: "A. {cite:5}", refs: []AnswerReference{{SourceIndex: 5, Quote: "x"}, {SourceIndex: 5, Quote: "y"}}, want: "A. {cite:0}", remapped: 1},
		{name: "no markers", md: "Plain prose about citation practice.", refs: markerTestRefs(), want: "Plain prose about citation practice."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, fix := normalizeCiteMarkers(tt.md, tt.refs)
			if got != tt.want {
				t.Errorf("markdown = %q, want %q", got, tt.want)
			}
			if fix.remapped != tt.remapped || fix.invalid != tt.invalid {
				t.Errorf("fix = %+v, want remapped=%d invalid=%d", fix, tt.remapped, tt.invalid)
			}
		})
	}
}

// TestSourceNumberedMarkersSurviveGrounding is the end-to-end regression for
// answers whose quotes verified but which came back as "not supported by your
// library" because every marker was a [Source N] number.
func TestSourceNumberedMarkersSurviveGrounding(t *testing.T) {
	answer := &CitedAnswer{Parts: []AnswerPart{{
		Markdown:   "EGFNet fuses RGB and thermal with edge guidance. {cite:2}",
		References: markerTestRefs(),
	}}}
	c := verifyCitationsCount(answer, markerTestSources(), nil)
	if c.kept != 2 || c.markersRemapped != 1 {
		t.Fatalf("counts = %+v, want kept=2 markersRemapped=1", c)
	}
	ok, g := groundAnswerCounts(answer)
	if !ok {
		t.Fatalf("answer was not grounded; grounding counts %+v", g)
	}
	if got := answer.Parts[0].Markdown; got != "EGFNet fuses RGB and thermal with edge guidance. {cite:1}" {
		t.Fatalf("markdown = %q", got)
	}
	if answer.Parts[0].References[1].SourceIndex != 2 {
		t.Fatalf("marker points at the wrong source: %+v", answer.Parts[0].References)
	}
}

// A marker remapped to a reference whose quote fails verification must still
// be removed, not left pointing at a neighbouring reference.
func TestRemappedMarkerToDroppedReferenceIsRemoved(t *testing.T) {
	answer := &CitedAnswer{Parts: []AnswerPart{{
		Markdown: "A. {cite:1} B. {cite:2}",
		References: []AnswerReference{
			{SourceIndex: 1, Quote: "this sentence is not in any source at all"},
			{SourceIndex: 2, Quote: "edge-aware guidance to fuse RGB and thermal"},
		},
	}}}
	verifyCitationsCount(answer, markerTestSources(), nil)
	if got := answer.Parts[0].Markdown; got != "A.  B. {cite:0}" {
		t.Fatalf("markdown = %q", got)
	}
}

func TestGroundAnswerCounts(t *testing.T) {
	answer := &CitedAnswer{Parts: []AnswerPart{
		{Markdown: "## Overview\nUncited synthesis.\n\n## SOSD-Net\nIt uses depth. {cite:0}", References: markerTestRefs()[:1]},
		{Markdown: "A part with no references."},
		{Markdown: "A part whose marker is gone.", References: markerTestRefs()[:1]},
	}}
	ok, c := groundAnswerCounts(answer)
	if !ok {
		t.Fatal("expected the first part to ground the answer")
	}
	if c.partsDropped != 2 || c.sectionsDropped != 1 {
		t.Fatalf("counts = %+v, want partsDropped=2 sectionsDropped=1", c)
	}
	if len(answer.Parts) != 1 {
		t.Fatalf("kept %d parts, want 1", len(answer.Parts))
	}
}

func TestShouldRepairGrounding(t *testing.T) {
	if shouldRepairGrounding(citationCounts{dropped: 3}) {
		t.Error("no verified quote: repairing would pressure the model to fabricate")
	}
	if !shouldRepairGrounding(citationCounts{kept: 1}) {
		t.Error("a verified quote means the plumbing, not the evidence, failed")
	}
}

func TestRepairMessages(t *testing.T) {
	base := []llm.Message{{Role: "system", Content: "answer from the sources"}}
	out := repairMessages(base, `{"tldr":"x","parts":[]}`, citationCounts{kept: 8, dropped: 1, markersInvalid: 3}, groundingCounts{sectionsDropped: 2})
	if len(out) != len(base)+2 {
		t.Fatalf("len = %d", len(out))
	}
	if out[len(out)-2].Role != "assistant" || out[len(out)-1].Role != "user" {
		t.Fatalf("roles = %s, %s", out[len(out)-2].Role, out[len(out)-1].Role)
	}
	prompt := out[len(out)-1].Content
	for _, want := range []string{"8 quote(s)", "1 quote(s) did not appear", "3 {cite:N} marker(s)", "2 section(s)", "never a [Source N] number"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("repair prompt lacks %q:\n%s", want, prompt)
		}
	}
	if len(base) != 1 {
		t.Fatal("repairMessages must not modify its input")
	}
}

func TestUngroundedResponseIsDistinct(t *testing.T) {
	resp := ungroundedResponse("id", "q", "trace")
	if resp.Status != "ungrounded_answer" || len(resp.Sources) != 0 {
		t.Fatalf("unexpected response: %#v", resp)
	}
	statuses := map[string]string{resp.Status: tldrOf(t, resp)}
	for _, d := range []RequestDecision{RequestAllow, RequestDeny, RequestClarify} {
		r := guardedResponse("id", "q", "trace", d)
		if _, dup := statuses[r.Status]; dup {
			t.Fatalf("status %q reused", r.Status)
		}
		tldr := tldrOf(t, r)
		for s, other := range statuses {
			if other == tldr {
				t.Errorf("statuses %q and %q share the TL;DR %q", s, r.Status, tldr)
			}
		}
		statuses[r.Status] = tldr
	}
}

func tldrOf(t *testing.T, r *createResponse) string {
	t.Helper()
	var a CitedAnswer
	if err := json.Unmarshal([]byte(r.StructuredAnswer), &a); err != nil {
		t.Fatal(err)
	}
	return a.TLDR
}

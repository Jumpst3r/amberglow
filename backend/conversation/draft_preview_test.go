package conversation

import (
	"encoding/json"
	"testing"
)

func TestEmitDraftPreview(t *testing.T) {
	var got []SSEEvent
	emit := func(ev SSEEvent) { got = append(got, ev) }

	emitDraftPreview(emit, &CitedAnswer{TLDR: "  "})
	if len(got) != 0 {
		t.Fatalf("blank summary emitted %d events, want none", len(got))
	}

	emitDraftPreview(emit, &CitedAnswer{TLDR: " SGX is not required by TDX. ", Parts: []AnswerPart{{Markdown: "body {cite:1}"}}})
	if len(got) != 1 || got[0].Event != "draft" {
		t.Fatalf("got %+v, want one draft event", got)
	}
	var d map[string]string
	if err := json.Unmarshal([]byte(got[0].Data), &d); err != nil {
		t.Fatal(err)
	}
	if d["tldr"] != "SGX is not required by TDX." || len(d) != 1 {
		t.Fatalf("draft payload %v: want only the trimmed summary", d)
	}
}

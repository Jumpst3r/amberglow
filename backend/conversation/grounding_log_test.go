package conversation

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestGroundingCountsCollectDroppedText(t *testing.T) {
	answer := &CitedAnswer{Parts: []AnswerPart{
		{Markdown: "## Kept\nSOSD-Net learns both tasks. {cite:0}\n\n## Uncited\nA claim with no marker.", References: markerTestRefs()[:1]},
		{Markdown: "A part with no references at all."},
	}}
	_, c := groundAnswerCounts(answer)
	if c.partsDropped != 1 || c.sectionsDropped != 1 {
		t.Fatalf("counts = %+v", c)
	}
	joined := droppedTextAttr(c.droppedText)
	for _, want := range []string{"## Uncited", "A part with no references at all."} {
		if !strings.Contains(joined, want) {
			t.Errorf("dropped text lacks %q: %q", want, joined)
		}
	}
	if strings.Contains(joined, "SOSD-Net learns both tasks") {
		t.Errorf("kept text recorded as dropped: %q", joined)
	}
}

func TestDroppedTextAttrIsBounded(t *testing.T) {
	got := droppedTextAttr([]string{strings.Repeat("é", droppedTextMaxRunes+50)})
	if n := utf8.RuneCountInString(got); n != droppedTextMaxRunes+1 || !utf8.ValidString(got) {
		t.Fatalf("len = %d runes", n)
	}
	if droppedTextAttr([]string{" ", ""}) != "" {
		t.Error("blank text must record nothing")
	}
}

func TestStatsRecordFirstSearchAndUngrounded(t *testing.T) {
	ctx, s := withStats(context.Background())
	statsFrom(ctx).recordFirstSearch(firstSearch{})
	if s.FirstBestScore != nil {
		t.Fatal("an unscored first search records no score")
	}
	statsFrom(ctx).recordFirstSearch(firstSearch{best: 0.512345, scored: true})
	ungroundedAnswer(ctx, noopSpan(), "id", "q", "trace", firstSearch{best: 0.5, scored: true})
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"first_best_score":0.5123`, `"ungrounded":true`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("stats JSON lacks %s: %s", want, b)
		}
	}
}

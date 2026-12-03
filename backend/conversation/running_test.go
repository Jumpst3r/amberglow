package conversation

import (
	"context"
	"testing"
)

func TestStageTimer_RecordsStagesAndFirstText(t *testing.T) {
	tm := newStageTimer()
	tm.observe(SSEEvent{Event: "stage", Data: `{"stage":"search","status":"running"}`})
	tm.observe(SSEEvent{Event: "stage", Data: `{"stage":"search","status":"done"}`})
	tm.observe(SSEEvent{Event: "stage", Data: `{"stage":"rerank","status":"running"}`}) // never finishes
	tm.observe(SSEEvent{Event: "markdown_delta", Data: `{"chunk":"a"}`})
	sum := tm.summary()
	if _, ok := sum["search"]; !ok {
		t.Errorf("search duration missing: %v", sum)
	}
	if _, ok := sum["rerank"]; ok {
		t.Errorf("unfinished stage reported: %v", sum)
	}
	if _, ok := sum["total"]; !ok {
		t.Errorf("total missing: %v", sum)
	}
	off := tm.offsets()
	if v, ok := off["search"]; !ok || v < 0 || v > sum["total"] {
		t.Errorf("search offset = %v (%v)", v, off)
	}
	if _, ok := off["rerank"]; ok {
		t.Errorf("unfinished stage has an offset: %v", off)
	}
}

func TestCancelRunning_OnlyOwnerCanStop(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	registerRunning("conv-1", "a@example.com", cancel)
	defer unregisterRunning("conv-1")

	if cancelRunning("conv-1", "b@example.com") {
		t.Fatal("another user stopped the pipeline")
	}
	if ctx.Err() != nil {
		t.Fatal("context cancelled by non-owner")
	}
	if !cancelRunning("conv-1", "a@example.com") || ctx.Err() == nil {
		t.Fatal("owner could not stop the pipeline")
	}
	if cancelRunning("missing", "a@example.com") {
		t.Fatal("cancelled a pipeline that does not exist")
	}
}

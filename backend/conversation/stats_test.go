package conversation

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/aiusage"
)

func TestAnswerStatsNilSafe(t *testing.T) {
	// Pipelines run without a collector (MCP, the non-stream API, tests).
	s := statsFrom(context.Background())
	s.recordRetrieval("multi_doc", []string{"q"}, &pipelineMetrics{}, false)
	s.recordContext(3)
	s.recordCitations(citationCounts{kept: 1})
	s.finish(nil, nil, nil, 3)
}

func TestAnswerStatsCollects(t *testing.T) {
	ctx, tally := aiusage.WithTally(context.Background())
	ctx, s := withStats(ctx)

	aiusage.Record(ctx, aiusage.Event{Provider: "p", Model: "m", InputTokens: 100, OutputTokens: 20})
	aiusage.Record(ctx, aiusage.Event{Provider: "p", Model: "r", BilledUnits: 1, BillingUnit: "search_unit"})

	statsFrom(ctx).recordRetrieval("multi_doc", []string{"a", "b"}, &pipelineMetrics{
		NumCandidates: 400, RerankInputCount: 60, RerankOutputCount: 18,
	}, false)
	statsFrom(ctx).recordContext(10)
	statsFrom(ctx).recordCitations(citationCounts{kept: 7, dropped: 1, recovered: 2})
	s.finish(map[string]int64{"total": 1234}, nil, tally, 12)

	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]float64{
		"candidates": 400, "reranked": 60, "above_threshold": 18, "in_context": 10,
		"critique_added": 2, "citations_kept": 7, "citations_dropped": 1, "citations_recovered": 2,
	} {
		if got[k] != want {
			t.Errorf("%s = %v, want %v", k, got[k], want)
		}
	}
	usage := got["usage"].(map[string]any)
	if usage["calls"] != float64(2) || usage["input_tokens"] != float64(100) || usage["output_tokens"] != float64(20) || usage["billed_units"] != float64(1) {
		t.Errorf("usage = %v", usage)
	}
	if got["pipeline"] != "multi_doc" {
		t.Errorf("pipeline = %v", got["pipeline"])
	}
}

func TestAnswerStatsFullContextHasNoCritiqueAdded(t *testing.T) {
	_, s := withStats(context.Background())
	s.recordFullContext(2)
	s.recordContext(40)
	// Full-context answers return only the cited passages, so a smaller
	// final list is expected and nothing was "added".
	s.finish(nil, nil, nil, 50)
	if s.CritiqueAdded != 0 || s.PapersRead != 2 {
		t.Errorf("got %+v", s)
	}
}

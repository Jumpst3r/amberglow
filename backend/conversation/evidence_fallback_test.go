package conversation

import (
	"testing"

	"github.com/Jumpst3r/amberglow/backend/rerank"
)

// After a failed rerank the first search is read on the retrieval scale:
// strong and thin use that scale's line, not the reranker's.
func TestFirstSearchOfDegradedRerank(t *testing.T) {
	t.Cleanup(rerank.SetConfiguredForTest(true))

	strong := firstSearchOf([]Source{{Text: "Passage.", Score: 0.03, retrievalScore: 0.6}}, true)
	if !strong.scored || !strong.retrievalScale || strong.best != 0.6 {
		t.Fatalf("firstSearchOf = %+v, want the best retrieval score on the retrieval scale", strong)
	}
	if !strong.strong() || strong.thin() {
		t.Errorf("0.6 on the retrieval scale: strong=%v thin=%v, want strong", strong.strong(), strong.thin())
	}
	weak := firstSearchOf([]Source{{Text: "Passage.", Score: 0.03, retrievalScore: 0.45}}, true)
	if weak.strong() || !weak.thin() {
		t.Errorf("0.45 on the retrieval scale: strong=%v thin=%v, want thin", weak.strong(), weak.thin())
	}
	// A rerank score of 0.45 is thin too, and 0.6 strong: the reranker's
	// own line is unchanged.
	if f := firstSearchOf([]Source{{Text: "Passage.", Score: 0.59, retrievalScore: 0.9}}, false); f.retrievalScale || f.strong() {
		t.Errorf("rerank scale: %+v, want the rerank score, below the line", f)
	}
	if f := firstSearchOf([]Source{{Text: "Passage.", Score: 0.99}}, true); f.scored {
		t.Errorf("degraded without retrieval scores: %+v, want unscored", f)
	}

	// The retrieval scale's score is kept out of the reranker-score stat.
	var stats AnswerStats
	stats.recordFirstSearch(strong)
	if stats.FirstBestScore != nil {
		t.Errorf("FirstBestScore = %v, want none for a retrieval-scale score", *stats.FirstBestScore)
	}
	if a, ok := strong.scoreAttr(); !ok || string(a.Key) != "rag.evidence.retrieval.first_best_score" {
		t.Errorf("score attribute = %v %v", a.Key, ok)
	}
}

func TestEvidenceScoreAttrsKeepScalesApart(t *testing.T) {
	t.Cleanup(rerank.SetConfiguredForTest(true))
	sources := []Source{{Text: "A", Score: 0.8, retrievalScore: 0.5}, {Text: "B", Score: 0.4, retrievalScore: 0.6}}

	reranked := map[string]string{}
	for _, a := range evidenceScoreAttrs(sources, false) {
		reranked[string(a.Key)] = a.Value.Emit()
	}
	if reranked["rag.evidence.scale"] != "rerank" || reranked["rag.evidence.best_score"] != "0.800000011920929" {
		t.Errorf("rerank attrs = %v", reranked)
	}
	if reranked["rag.evidence.retrieval.best_score"] != "0.6000000238418579" {
		t.Errorf("rerank attrs carry no best retrieval score beside the rerank score: %v", reranked)
	}

	degraded := map[string]string{}
	for _, a := range evidenceScoreAttrs(sources, true) {
		degraded[string(a.Key)] = a.Value.Emit()
	}
	if _, ok := degraded["rag.evidence.best_score"]; ok {
		t.Errorf("degraded attrs reuse the rerank key: %v", degraded)
	}
	if degraded["rag.evidence.scale"] != "retrieval" || degraded["rag.evidence.retrieval.best_score"] != "0.6000000238418579" || degraded["rag.evidence.retrieval.strong_passages"] != "1" {
		t.Errorf("degraded attrs = %v", degraded)
	}
}

// A failed rerank with a strong retrieval score answers, from the passages in
// retrieval order; with a poor one the reader gets "not enough support".
func TestDegradedRerankWithStrongRetrievalAnswers(t *testing.T) {
	t.Cleanup(rerank.SetConfiguredForTest(true))
	ret := retrieval{degraded: true, sources: []Source{
		{DocID: "a", Text: "The log is replicated by a leader.", Score: 0.065, retrievalScore: 0.31},
		{DocID: "b", Text: "Followers acknowledge each entry.", Score: 0.05, retrievalScore: 0.64},
	}}
	if got := assessEvidence(ret.sources, ret.degraded); got != evidenceStrong {
		t.Fatalf("assessEvidence = %v, want strong", got)
	}
	// The passages keep their retrieval order.
	if ret.sources[0].DocID != "a" {
		t.Fatal("order changed")
	}
	weak := retrieval{degraded: true, sources: []Source{{DocID: "a", Text: "Unrelated.", Score: 0.065, retrievalScore: 0.2}}}
	if got := assessEvidence(weak.sources, weak.degraded); got != evidenceNone {
		t.Fatalf("assessEvidence = %v, want none: not enough support", got)
	}
}

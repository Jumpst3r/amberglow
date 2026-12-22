package conversation

import (
	"context"
	"math"
	"sync"

	"github.com/Jumpst3r/amberglow/backend/aiusage"
)

// AnswerStats is the "stats for nerds" behind one answer: how retrieval
// narrowed the library down to the passages the model read, what
// verification did to its citations, what it cost and where the time went.
// It is collected on the request context as the pipeline runs, sent with the
// streamed "done" event and stored with the conversation.
//
// Every field is optional: a guarded answer stops before generation, the
// full-text pipeline has no retrieval funnel, and older rows have no stats.
type AnswerStats struct {
	// Pipeline is "multi_doc", "single_doc" or "full_context".
	Pipeline string `json:"pipeline,omitempty"`
	// ScopeKind is what the question was asked of: "library", "collection",
	// "papers" (a hand-picked set) or "paper". ScopeCollections are the
	// collection ids picked, for "collection". Both are ids, never text, so
	// analytics can say where answers come up empty without showing what was
	// asked.
	ScopeKind        string   `json:"scope_kind,omitempty"`
	ScopeCollections []string `json:"scope_collections,omitempty"`
	// QueryVariants are the search queries the question was rewritten into.
	QueryVariants []string `json:"query_variants,omitempty"`
	// Intent is how the query planner classified the question ("lookup",
	// "compare", "survey", "list_papers"); FollowUp how it related a
	// follow-up to the conversation ("reformat", "drill_down", "elaborate",
	// "new_topic"); Retrieval which retrieval strategy ran (retrieval.strategy).
	Intent    string `json:"intent,omitempty"`
	FollowUp  string `json:"follow_up,omitempty"`
	Retrieval string `json:"retrieval,omitempty"`
	// Evidence is how the answer gate graded retrieval: "strong", "weak"
	// (answered in thin-evidence mode) or "none" (refused).
	Evidence string `json:"evidence,omitempty"`
	// FirstBestScore is the best reranker score of the first library
	// search, before any research; unset when it had none (no reranker, a
	// degraded rerank, reused passages).
	FirstBestScore *float64 `json:"first_best_score,omitempty"`

	// The retrieval funnel: unique chunks after cross-query fusion, how many
	// of those the reranker scored, how many cleared its relevance threshold,
	// and how many reached the answer prompt.
	Candidates     int `json:"candidates,omitempty"`
	Reranked       int `json:"reranked,omitempty"`
	AboveThreshold int `json:"above_threshold,omitempty"`
	InContext      int `json:"in_context,omitempty"`
	// RerankDegraded is set when the reranker was unavailable and retrieval
	// order was used instead.
	RerankDegraded bool `json:"rerank_degraded,omitempty"`
	// CritiqueAdded counts passages the self-critique loop retrieved on top
	// of the initial context.
	CritiqueAdded int `json:"critique_added,omitempty"`
	// PapersRead is the number of papers read whole (full_context only).
	PapersRead int `json:"papers_read,omitempty"`
	// ResearchActions counts the actions research took after its first
	// search, ResearchStop why it stopped ("answer", "budget", "timeout",
	// "invalid", "planner_error"), and ExternalPapers the papers from
	// outside the library that reached the answer prompt.
	// ResearchTrigger is why research ran: "deepen" or "beyond_library"
	// (the planner's call), "thin_evidence" or "no_evidence" (the first
	// search's); empty when it did not.
	ResearchTrigger string `json:"research_trigger,omitempty"`
	ResearchActions int    `json:"research_actions,omitempty"`
	ResearchStop    string `json:"research_stop,omitempty"`
	ExternalPapers  int    `json:"external_papers,omitempty"`
	// ResearchSteps is how the answer was researched, step by step, as the
	// reader saw it while it was written: kept so the answer can show it
	// afterwards. Only the owner sees it (a shared answer leaves stats out).
	ResearchSteps []agentStep `json:"research_steps,omitempty"`

	// Citation verification: references whose quote matched the source
	// verbatim, matched only after typography folding, or were dropped.
	CitationsKept      int `json:"citations_kept"`
	CitationsRecovered int `json:"citations_recovered,omitempty"`
	CitationsDropped   int `json:"citations_dropped"`
	// Inline-marker repairs: {cite:N} markers written as [Source N] numbers
	// and rewritten to part-local indices, and markers that pointed at no
	// reference and were removed.
	CiteMarkersRemapped int `json:"cite_markers_remapped,omitempty"`
	CiteMarkersInvalid  int `json:"cite_markers_invalid,omitempty"`
	// Grounding: answer parts and sections removed because they carried no
	// verified citation marker.
	PartsDropped    int `json:"parts_dropped,omitempty"`
	SectionsDropped int `json:"sections_dropped,omitempty"`
	// GroundingRepair is "ok" or "failed" when no part of the first answer
	// survived grounding and the model was asked once to fix its citations.
	GroundingRepair string `json:"grounding_repair,omitempty"`
	// Ungrounded is set when the answer was withheld because no part of it
	// survived citation verification and grounding.
	Ungrounded bool `json:"ungrounded,omitempty"`
	// Abstained is set when the reply is that the sources do not state what
	// was asked.
	Abstained bool `json:"abstained,omitempty"`

	// Usage sums every model call (embedding, rerank, LLM) for the answer.
	Usage *aiusage.TallySnapshot `json:"usage,omitempty"`
	// Timings is the wall time of each pipeline stage in ms, plus
	// "first_text" (the first answer text shown, provisional or not),
	// "first_verified" (the first verified part) and "total".
	Timings map[string]int64 `json:"timings,omitempty"`
	// Offsets is when each stage in Timings began, in ms from the start of
	// the request. Answers saved before offsets were recorded have none.
	Offsets map[string]int64 `json:"offsets,omitempty"`

	mu sync.Mutex
}

type statsKey struct{}

// withStats returns ctx carrying a fresh collector the pipeline fills in.
func withStats(ctx context.Context) (context.Context, *AnswerStats) {
	s := &AnswerStats{}
	return context.WithValue(ctx, statsKey{}, s), s
}

// statsFrom returns the request's collector, or nil (every method is
// nil-safe, so pipelines run without one: tests, MCP, the non-stream API).
func statsFrom(ctx context.Context) *AnswerStats {
	s, _ := ctx.Value(statsKey{}).(*AnswerStats)
	return s
}

// recordScope stores what the question was asked of.
func (s *AnswerStats) recordScope(docID string, scope CollectionScope) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case docID != "":
		s.ScopeKind = "paper"
	case len(scope.RootIDs) > 0:
		s.ScopeKind = "collection"
		s.ScopeCollections = append([]string(nil), scope.RootIDs...)
	case len(scope.DocIDs) > 0:
		s.ScopeKind = "papers"
	default:
		s.ScopeKind = "library"
	}
}

// recordRetrieval stores the query variants and retrieval funnel.
func (s *AnswerStats) recordRetrieval(pipeline string, variants []string, m *pipelineMetrics, degraded bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Pipeline = pipeline
	s.QueryVariants = append([]string(nil), variants...)
	if m != nil {
		s.Candidates = m.NumCandidates
		s.Reranked = m.RerankInputCount
		s.AboveThreshold = m.RerankOutputCount
	}
	s.RerankDegraded = degraded
}

// recordFullContext marks an answer written from whole papers.
func (s *AnswerStats) recordFullContext(papers int) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Pipeline = "full_context"
	s.PapersRead = papers
	s.QueryVariants = nil
	s.Candidates, s.Reranked, s.AboveThreshold = 0, 0, 0
}

// recordContext stores how many passages the answer prompt was given.
func (s *AnswerStats) recordContext(n int) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.InContext = n
}

// recordCitations stores what citation verification did. A later call
// replaces an earlier one: the final verification pass is the one of record.
func (s *AnswerStats) recordCitations(c citationCounts) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.CitationsKept = c.kept
	s.CitationsRecovered = c.recovered
	s.CitationsDropped = c.dropped
	s.CiteMarkersRemapped = c.markersRemapped
	s.CiteMarkersInvalid = c.markersInvalid
}

// recordGrounding stores what grounding removed. Like recordCitations, the
// last call is the one of record.
func (s *AnswerStats) recordGrounding(c groundingCounts) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.PartsDropped = c.partsDropped
	s.SectionsDropped = c.sectionsDropped
}

// recordRepair stores the outcome of a grounding repair attempt.
func (s *AnswerStats) recordRepair(ok bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.GroundingRepair = "failed"
	if ok {
		s.GroundingRepair = "ok"
	}
}

// finish adds what only the handler knows: the stage timings, the usage
// tally, and the final source count (self-critique may have grown it).
func (s *AnswerStats) finish(timings, offsets map[string]int64, tally *aiusage.Tally, finalSources int) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Timings = timings
	if len(offsets) > 0 {
		s.Offsets = offsets
	}
	if tally != nil {
		u := tally.Snapshot()
		if u.Calls > 0 {
			s.Usage = &u
		}
	}
	if s.InContext > 0 && finalSources > s.InContext && s.Pipeline != "full_context" {
		s.CritiqueAdded = finalSources - s.InContext
	}
}

// recordPlan stores how the question was planned and retrieved.
func (s *AnswerStats) recordPlan(plan queryPlan, strategy string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Intent = string(plan.intent)
	s.FollowUp = string(plan.followUp)
	s.Retrieval = strategy
}

// recordEvidence stores the answer gate's grading.
func (s *AnswerStats) recordEvidence(level evidenceLevel) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Evidence = level.String()
}

// recordResearchSteps keeps the research trail with the answer.
func (s *AnswerStats) recordResearchSteps(steps []agentStep) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ResearchSteps = steps
}

// recordResearch notes a research-mode run and its external papers.
func (s *AnswerStats) recordResearch(trigger string, actions int, stop string, sources []Source) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ResearchTrigger, s.ResearchActions, s.ResearchStop = trigger, actions, stop
	seen := map[string]bool{}
	for _, src := range sources {
		if src.External && !seen[src.DocID] {
			seen[src.DocID] = true
			s.ExternalPapers++
		}
	}
}

// recordFirstSearch stores the first library search's best reranker score.
//
// A retrieval score (after a failed rerank) is on another scale and is not
// stored there.
func (s *AnswerStats) recordFirstSearch(f firstSearch) {
	if s == nil || !f.scored || f.retrievalScale {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	best := math.Round(float64(f.best)*1e4) / 1e4
	s.FirstBestScore = &best
}

func (s *AnswerStats) recordAbstained() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Abstained = true
}

// recordUngrounded marks the answer as withheld.
func (s *AnswerStats) recordUngrounded() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Ungrounded = true
}

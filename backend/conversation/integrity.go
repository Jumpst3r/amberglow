package conversation

import (
	"context"

	"go.opentelemetry.io/otel/attribute"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/tracing"
)

// finalizeAnswer is the last stage of every answer, after generation,
// verification and grounding: nothing edits the answer after it. In one
// pass, in this order:
//
//  0. citation placement: markers moved onto the sentences their quotes
//     support, and references without a marker given one, decided in code
//     (cite_placement.go), so the checks below judge each sentence by its
//     own quotes;
//     then claim quotes: a claim sentence with no marker of its own given
//     a quote of its own from the passages its paragraph cites, found in
//     code (claim_quotes.go), so the checks below judge it by a quote that
//     states it rather than by the paragraph's one quote;
//  1. provenance: each cited claim's subject against its quotes' papers
//     (provenance.go), decided in code;
//  2. the support check's constrained corrections, removals and citation
//     moves, and the relevance check's removals of off-topic claims and
//     reframings of tangential ones, every one re-judged before it is
//     applied (attribution.go, relevance.go);
//  3. corrections that repeat a sentence of their block merged;
//  4. unused references pruned and markers renumbered;
//  5. grounding (groundAnswerCounts) again, so a section or part left
//     without cited content goes; an answer that would be left empty is
//     kept as it was (rag.attribution.kept_original);
//  6. repeated markers merged: the same marker twice in a sentence or on
//     consecutive sentences (cite_placement.go; with placement);
//  7. the summary checked against the final body (summary_check.go);
//  8. quote repair: quotes too narrow for their claims widened or added to,
//     never the prose (quote_repair.go; asked for beside steps 1 to 7);
//  9. figures and tables under parts that no longer cite their paper
//     dropped (figures.go).
//
// overviews may be nil; they are then loaded for the sources' papers, for
// titles, authors and abstracts. relations are the paper relation labels
// of a list or survey question (nil for none): the relevance check never
// edits a claim about a paper labelled as doing or analysing what is asked.
// answer is never modified.
func finalizeAnswer(ctx context.Context, question string, answer *CitedAnswer, sources []Source, overviews map[string]db.DocumentOverview, relations paperRelations) *CitedAnswer {
	if answer == nil || len(answer.Parts) == 0 {
		return answer
	}
	place := citePlacementEnabled()
	quote := claimQuotesEnabled()
	if !place && !quote && !attributionCheckEnabled() && !provenanceCheckEnabled() && !summaryCheckEnabled() {
		return answer
	}
	ctx, span := tracing.Tracer().Start(ctx, "rag.integrity", traceAttrs("chat", "integrity"))
	defer span.End()
	if overviews == nil {
		overviews = integrityOverviews(ctx, sources)
	}
	x := buildPaperIndex(sources, overviews)
	x.setRelations(relations)
	x.dropTopicNames(question)
	placed := answer
	if place {
		var po placementOutcome
		placed, po = placeCitations(answer, sources, x)
		setPlacementAttrs(span, po)
	}
	if quote {
		var qo claimQuoteOutcome
		placed, qo = quoteClaims(placed, sources, x)
		setClaimQuoteAttrs(span, qo)
	}
	repair := startQuoteRepair(ctx, placed, sources)
	out, _ := reviseAnswerBody(ctx, question, placed, sources, x)
	if place {
		var n int
		out, n = dedupeMarkers(out, sources, x)
		span.SetAttributes(attribute.Int("rag.placement.deduped", n))
	}
	if tldr, _ := checkSummary(ctx, question, placed, out, sources, x); tldr != out.TLDR {
		if out == answer {
			out = cloneAnswer(answer)
		}
		out.TLDR = tldr
	}
	return pruneFigures(ctx, repair.apply(ctx, out, sources), sources)
}

// integrityOverviews loads the overviews of the sources' papers (nil
// without a database, as in tests, or on an error: the checks then go by
// what the sources carry).
var integrityOverviews = func(ctx context.Context, sources []Source) map[string]db.DocumentOverview {
	if db.DB == nil {
		return nil
	}
	seen := map[string]bool{}
	var ids []string
	for _, s := range sources {
		if s.DocID != "" && !seen[s.DocID] {
			seen[s.DocID] = true
			ids = append(ids, s.DocID)
		}
	}
	m, err := documentOverviews(ctx, ids)
	if err != nil {
		return nil
	}
	return m
}

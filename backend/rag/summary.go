package rag

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"sync"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	oteltrace "go.opentelemetry.io/otel/trace"
	"golang.org/x/sync/errgroup"

	"github.com/Jumpst3r/amberglow/backend/aiprovider"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/llm"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/tracing"
)

// summaryQueries are targeted queries to retrieve relevant chunks from a research paper.
var summaryQueries = []string{
	"abstract introduction contributions main goals",
	"methodology design approach architecture",
	"evaluation results experiments performance",
	"conclusion limitations future work",
}

const summarySystemPrompt = `You are a research paper summarizer. Given excerpts from a research paper, produce a structured summary in Markdown with exactly these sections:

## Overview
A concise summary of the paper's goals, contributions, and key findings (3-5 sentences).

## Methodology
The approach, methods, or architecture used (3-5 sentences).

## Results
Key results, evaluations, or experiments (3-5 sentences).

## Limitations
Limitations, future work, or open questions (2-4 sentences).

## Sample Questions
2-3 short, general questions a reader might ask across a library or collection containing this paper. Keep them concise (under 10 words each), self-contained, and useful when several papers are retrieved. Ask about concepts, methods, findings, comparisons, or open questions. Do not refer to "this study", "this paper", "this document", "it", or "the authors" as if one source were selected. One question per line, prefixed with "- ".

Use clear, precise language. Do not invent information not present in the excerpts. If a section cannot be filled from the given excerpts, write "Not enough information in the available excerpts."

` + summaryMathRule

// summaryMathRule says how a summary writes math. The pane renders $…$ and
// $$…$$ with KaTeX, as it does for answers; \(…\) would read as escaped
// brackets in Markdown and show its LaTeX source.
const summaryMathRule = "Write a mathematical symbol or expression in LaTeX between dollar signs, `$\\tau = 0.2$` inline or `$$...$$` on its own line, never between `\\(` and `\\)`. Write plain numbers and units as plain text."

const genericSummarySystemPrompt = `You are a document summarizer. Given excerpts from a document, produce a structured summary in Markdown with exactly these sections:

## Overview
A concise summary of the document's purpose and key content (3-5 sentences).

## Sample Questions
2-3 short, general questions a reader might ask across a library or collection containing this document. Keep them concise (under 10 words each), self-contained, and useful when several documents are retrieved. Ask about concepts, methods, findings, comparisons, or open questions. Do not refer to "this study", "this paper", "this document", "it", or "the authors" as if one source were selected. One question per line, prefixed with "- ".

Use clear, precise language. Do not invent information not present in the excerpts.

` + summaryMathRule + `

Negative Examples (do not):

- What is the thread model?
- How is performance impacted?

Instead, do:

- What is the threat model in mPSI?
- How is PSI performance impacted in the semi-malicous model?

`

// withDocumentContentConsent records whether the LLM content of a
// document-scoped operation may be traced.
//
// Two accounts are involved and both have to have agreed: the reader who asked
// for the summary, and the account whose paper is about to be read out to the
// model. They are usually the same person; when an admin or a collaborator
// triggers this for someone else's paper, the paper's owner still gets a say.
// An owner who cannot be established is nobody who could have consented.
//
// It also returns whose chunks to read: the paper's are indexed under its
// owner, so a collaborator's own user id would find none. When the owner
// cannot be established that is the requester, as before.
func withDocumentContentConsent(ctx context.Context, docID, requesterID string) (context.Context, string) {
	owner, err := db.GetDocumentOwner(docID)
	if err != nil || owner == "" {
		if err != nil {
			logging.Ctx(ctx).Errorf("[trace-consent] document %s owner lookup failed: %v", docID, err)
		}
		return tracing.WithContentConsent(ctx, false), requesterID
	}
	return tracing.WithContentConsent(ctx, db.TraceContentConsent(requesterID, owner), requesterID, owner), owner
}

// GenerateDocumentSummary runs targeted RAG queries against a document's chunks,
// deduplicates results, and generates a structured summary via the light LLM.
// It is traced as a root "rag.paper_summary" span with a child span per
// embed+search query and a final "prompt.paper_summary" span for the LLM call.
//
// userID is who asked: the paper's owner, or a collaborator whose access the
// caller has checked. The chunks are read from the owner's index either way.
func GenerateDocumentSummary(ctx context.Context, docID, userID string) (string, error) {
	ctx, chunkOwner := withDocumentContentConsent(ctx, docID, userID)
	tracer := tracing.Tracer()
	ctx, rootSpan := tracer.Start(ctx, "rag.paper_summary",
		oteltrace.WithAttributes(
			attribute.String("gen_ai.operation.name", "chain"),
			attribute.String("pipeline.step", "paper_summary"),
			attribute.String("rag.doc_id", docID),
		),
	)
	defer func() {
		rootSpan.End()
		tracing.ForceFlush()
	}()

	// Fan out all embed+search queries concurrently; they are independent.
	var mu sync.Mutex
	seen := make(map[string]bool)
	var allChunks []string

	var eg errgroup.Group
	for _, query := range summaryQueries {
		query := query
		eg.Go(func() error {
			qCtx, qSpan := tracer.Start(ctx, "rag.summary_retrieval",
				oteltrace.WithAttributes(
					attribute.String("gen_ai.operation.name", "retrieval"),
					tracing.SensitiveAttr(ctx, "rag.query", query),
				),
			)
			defer qSpan.End()

			embeddings, err := EmbedTextsCtx(qCtx, []string{query})
			if err != nil {
				qSpan.SetStatus(codes.Error, err.Error())
				return fmt.Errorf("embed query %q: %w", query, err)
			}
			if len(embeddings) == 0 {
				return nil
			}

			results, err := SearchChunksByDocID(qCtx, embeddings[0], query, docID, chunkOwner, 3)
			if err != nil {
				qSpan.SetStatus(codes.Error, err.Error())
				return fmt.Errorf("search doc %s: %w", docID, err)
			}

			qSpan.SetAttributes(attribute.Int("rag.chunks_retrieved", len(results)))

			mu.Lock()
			for _, r := range results {
				key := fmt.Sprintf("%s:%d", r.DocID, r.ChunkIndex)
				if !seen[key] {
					seen[key] = true
					allChunks = append(allChunks, r.Text)
				}
			}
			mu.Unlock()
			return nil
		})
	}
	if err := eg.Wait(); err != nil {
		rootSpan.SetStatus(codes.Error, err.Error())
		return "", err
	}

	if len(allChunks) == 0 {
		rootSpan.SetStatus(codes.Ok, "no content")
		return "No content found for this document.", nil
	}

	rootSpan.SetAttributes(attribute.Int("rag.total_chunks", len(allChunks)))

	// Build the user message with all collected excerpts.
	var excerpts strings.Builder
	for i, chunk := range allChunks {
		fmt.Fprintf(&excerpts, "--- Excerpt %d ---\n%s\n\n", i+1, chunk)
	}

	messages := []llm.Message{
		{Role: "system", Content: summarySystemPrompt},
		{Role: "user", Content: excerpts.String()},
	}

	ctx, llmSpan := tracer.Start(ctx, "prompt.paper_summary",
		oteltrace.WithAttributes(
			attribute.String("gen_ai.operation.name", "chat"),
			attribute.String("gen_ai.system", aiprovider.System()),
			attribute.String("pipeline.step", "paper_summary_llm"),
		),
	)
	llmSpan.SetAttributes(tracing.LLMContentAttr(ctx, "gen_ai.prompt", formatSummaryMessages(messages)))
	defer llmSpan.End()

	content, _, err := llm.ChatCompletion(ctx, messages) // the light model: a summary is extraction from given excerpts, not reasoning
	if err != nil {
		llmSpan.SetStatus(codes.Error, err.Error())
		rootSpan.SetStatus(codes.Error, err.Error())
		return "", fmt.Errorf("llm summary: %w", err)
	}

	llmSpan.SetAttributes(tracing.LLMContentAttr(ctx, "gen_ai.completion", content))
	llmSpan.SetStatus(codes.Ok, "")
	rootSpan.SetStatus(codes.Ok, "")

	return stripOuterCodeFence(content), nil
}

// GenerateGenericDocumentSummary generates a summary for non-research
// documents, traced like GenerateDocumentSummary.
func GenerateGenericDocumentSummary(ctx context.Context, docID, userID string) (string, error) {
	ctx, chunkOwner := withDocumentContentConsent(ctx, docID, userID)
	tracer := tracing.Tracer()
	ctx, rootSpan := tracer.Start(ctx, "rag.document_summary",
		oteltrace.WithAttributes(
			attribute.String("gen_ai.operation.name", "chain"),
			attribute.String("pipeline.step", "document_summary"),
			attribute.String("rag.doc_id", docID),
		),
	)
	defer func() {
		rootSpan.End()
		tracing.ForceFlush()
	}()

	query := "introduction overview abstract purpose"

	rCtx, rSpan := tracer.Start(ctx, "rag.summary_retrieval",
		oteltrace.WithAttributes(
			attribute.String("gen_ai.operation.name", "retrieval"),
			tracing.SensitiveAttr(ctx, "rag.query", query),
		),
	)

	embeddings, err := EmbedTextsCtx(rCtx, []string{query})
	if err != nil {
		rSpan.SetStatus(codes.Error, err.Error())
		rSpan.End()
		rootSpan.SetStatus(codes.Error, err.Error())
		return "", fmt.Errorf("embed query: %w", err)
	}
	if len(embeddings) == 0 {
		rSpan.End()
		rootSpan.SetStatus(codes.Ok, "no embeddings")
		return "No content found for this document.", nil
	}

	results, err := SearchChunksByDocID(rCtx, embeddings[0], query, docID, chunkOwner, 6)
	if err != nil {
		rSpan.SetStatus(codes.Error, err.Error())
		rSpan.End()
		rootSpan.SetStatus(codes.Error, err.Error())
		return "", fmt.Errorf("search doc %s: %w", docID, err)
	}
	rSpan.SetAttributes(attribute.Int("rag.chunks_retrieved", len(results)))
	rSpan.End()

	if len(results) == 0 {
		rootSpan.SetStatus(codes.Ok, "no chunks")
		return "No content found for this document.", nil
	}

	rootSpan.SetAttributes(attribute.Int("rag.total_chunks", len(results)))

	var excerpts strings.Builder
	for i, r := range results {
		fmt.Fprintf(&excerpts, "--- Excerpt %d ---\n%s\n\n", i+1, r.Text)
	}

	messages := []llm.Message{
		{Role: "system", Content: genericSummarySystemPrompt},
		{Role: "user", Content: excerpts.String()},
	}

	ctx, llmSpan := tracer.Start(ctx, "prompt.document_summary",
		oteltrace.WithAttributes(
			attribute.String("gen_ai.operation.name", "chat"),
			attribute.String("gen_ai.system", aiprovider.System()),
			attribute.String("pipeline.step", "document_summary_llm"),
		),
	)
	llmSpan.SetAttributes(tracing.LLMContentAttr(ctx, "gen_ai.prompt", formatSummaryMessages(messages)))
	defer llmSpan.End()

	content, _, err := llm.ChatCompletion(ctx, messages) // the light model: a summary is extraction from given excerpts, not reasoning
	if err != nil {
		llmSpan.SetStatus(codes.Error, err.Error())
		rootSpan.SetStatus(codes.Error, err.Error())
		return "", fmt.Errorf("llm summary: %w", err)
	}

	llmSpan.SetAttributes(tracing.LLMContentAttr(ctx, "gen_ai.completion", content))
	llmSpan.SetStatus(codes.Ok, "")
	rootSpan.SetStatus(codes.Ok, "")

	return stripOuterCodeFence(content), nil
}

// outerCodeFenceRe matches a summary whose entire body is wrapped in a single
// fenced code block (e.g. ```markdown … ```). The LLM sometimes emits this, and
// if left in place it makes the Markdown renderer show the summary as raw text.
var outerCodeFenceRe = regexp.MustCompile("(?s)\\A(?:`{3,}|~{3,})[^\n]*\n(.*?)\n?(?:`{3,}|~{3,})\\s*\\z")

// stripOuterCodeFence removes a single code fence wrapping the whole summary,
// returning the inner content. Input that is not fully fenced is returned
// trimmed but otherwise unchanged.
func stripOuterCodeFence(s string) string {
	s = strings.TrimSpace(s)
	if m := outerCodeFenceRe.FindStringSubmatch(s); m != nil {
		return strings.TrimSpace(m[1])
	}
	return s
}

// formatSummaryMessages formats a slice of messages as a plain string for gen_ai.prompt.
func formatSummaryMessages(messages []llm.Message) string {
	parts := make([]string, 0, len(messages))
	for _, m := range messages {
		parts = append(parts, fmt.Sprintf("[%s] %s", m.Role, m.Content))
	}
	return strings.Join(parts, "\n")
}

// ExtractSampleQuestions parses the "## Sample Questions" section from a summary
// and returns the question strings.
func ExtractSampleQuestions(summary string) []string {
	idx := strings.Index(summary, "## Sample Questions")
	if idx < 0 {
		return nil
	}
	section := summary[idx+len("## Sample Questions"):]

	if next := strings.Index(section, "\n## "); next >= 0 {
		section = section[:next]
	}

	var questions []string
	for _, line := range strings.Split(section, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "- ") {
			q := strings.TrimSpace(line[2:])
			if q != "" {
				questions = append(questions, q)
			}
		}
	}
	return questions
}

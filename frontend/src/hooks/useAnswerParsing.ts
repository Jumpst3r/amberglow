import { useMemo } from "react";
import {
  citationKey,
  detectAnswerFormat,
  parseMarkdownAnswer,
  parseCitedAnswer,
  parseCitationsFromMarkdown,
  parseCitationsFromCitedAnswer,
} from "../utils/citationHelpers";
import type {
  Source,
  MarkdownAnswer,
  CitedAnswer,
  CitationItem,
  AnswerFormat,
} from "../types/conversation";

interface StreamState {
  tldr: string | null;
  markdownChunks: string | string[];
  sources: unknown;
  partReferences: Array<Array<{ source_index: number; quote: string; page?: number }>>;
}

interface ConversationData {
  structured_answer?: string;
  sources?: Source[];
  answer?: string;
  error?: string;
  message?: string;
  query?: string;
}

export function useAnswerParsing(
  data: ConversationData | null,
  stream: StreamState,
) {
  const answerFormat: AnswerFormat = data?.structured_answer
    ? detectAnswerFormat(data.structured_answer)
    : (
        typeof stream.markdownChunks === "string"
          ? stream.markdownChunks.length > 0
          : stream.markdownChunks.length > 0
      )
      ? "cited"
      : null;

  const citedAnswerParsed: CitedAnswer | null = data?.structured_answer
    ? parseCitedAnswer(data.structured_answer)
    : null;

  const mdAnswer: MarkdownAnswer | null = (answerFormat === "markdown" && data?.structured_answer)
    ? parseMarkdownAnswer(data.structured_answer)
    : null;

  const activeSources: Source[] = data?.sources ?? (stream.sources as Source[] | null) ?? [];
  const markdownText = mdAnswer?.markdown ?? "";
  const tldrText = citedAnswerParsed?.tldr ?? mdAnswer?.tldr ?? stream.tldr ?? "";

  const { displayNumberMap, citedItems } = useMemo(() => {
    if (answerFormat === "cited" && citedAnswerParsed) return parseCitationsFromCitedAnswer(citedAnswerParsed);
    if (answerFormat === "markdown" && markdownText) return parseCitationsFromMarkdown(markdownText);
    if (stream.partReferences.length > 0) {
      const dm = new Map<string, number>();
      const ci: CitationItem[] = [];
      let counter = 1;
      for (const refs of stream.partReferences) {
        for (const ref of refs) {
          const key = citationKey(ref.source_index, ref.quote);
          if (!dm.has(key)) {
            dm.set(key, counter);
            ci.push({ sourceIndex: ref.source_index, verbatimQuote: ref.quote, displayNum: counter, page: ref.page });
            counter++;
          }
        }
      }
      return { displayNumberMap: dm, citedItems: ci };
    }
    return { displayNumberMap: new Map<string, number>(), citedItems: [] as CitationItem[] };
  }, [answerFormat, citedAnswerParsed, markdownText, stream.partReferences]);

  const usedCitations = useMemo(() => {
    if (citedItems.length > 0) return new Set(citedItems.map((ci) => ci.sourceIndex));
    return new Set<number>();
  }, [citedItems]);

  return {
    answerFormat,
    citedAnswerParsed,
    mdAnswer,
    activeSources,
    markdownText,
    tldrText,
    displayNumberMap,
    citedItems,
    usedCitations,
  };
}

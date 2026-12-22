import { scopeCandidateQuestions } from "../lib/questionScope";
import QuestionChips from "./QuestionChips";

interface Props {
  questions: string[];
  onSelect: (question: string) => void;
  placement: "desktop" | "mobile";
  activeCollections: string[];
  /** Hand-picked papers in the scope. */
  docIds?: string[];
  max?: number;
}

/**
 * One-tap starts make a new corpus useful before a reader knows which phrasing
 * will lead to a useful answer. Both shells use the same scope-aware set.
 */
export default function QuestionCandidates({ questions, onSelect, placement, activeCollections, docIds = [], max = 4 }: Props) {
  const shown = scopeCandidateQuestions(questions, activeCollections, max, docIds);
  return (
    <QuestionChips
      chips={shown.map((question) => ({ label: question, question }))}
      onSelect={onSelect}
      prefix={placement === "mobile" ? "ask-suggest" : "question-candidates"}
      ariaLabel="Candidate questions"
      heading="Try asking"
    />
  );
}

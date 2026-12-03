import { scopeCandidateQuestions } from "../lib/questionScope";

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
  if (shown.length === 0) return null;

  const prefix = placement === "mobile" ? "ask-suggest" : "question-candidates";

  return (
    <section className={prefix} aria-label="Candidate questions">
      <h2 className={`${prefix}__label`}>Try asking</h2>
      {shown.map((question) => (
        <button key={question} type="button" className={`${prefix}__item`} onClick={() => onSelect(question)}>
          <span className={`${prefix}__text`}>{question}</span>
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <line x1="5" y1="12" x2="19" y2="12" />
            <polyline points="12 5 19 12 12 19" />
          </svg>
        </button>
      ))}
    </section>
  );
}

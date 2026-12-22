import QuestionChips, { type QuestionChip } from "../QuestionChips";

interface Props {
  suggestions: QuestionChip[];
  /** Asks the question as the conversation's next follow-up. */
  onSelect: (question: string) => void;
}

/** Suggested next questions under a reply that is not an answer. */
export default function SuggestionPills({ suggestions, onSelect }: Props) {
  return (
    <QuestionChips
      chips={suggestions}
      onSelect={onSelect}
      prefix="question-candidates"
      className="question-candidates--reply"
      ariaLabel="Suggested questions"
      heading="Try asking"
      headingAs="p"
    />
  );
}

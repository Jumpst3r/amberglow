import type { SuggestedQuestion } from "../../lib/replySuggestions";
import { creditsBlockAnswers } from "../../lib/aiCredits";
import { useAICredits } from "../../hooks/useAICredits";

interface Props {
  suggestions: SuggestedQuestion[];
  /** Asks the question as the conversation's next follow-up. */
  onSelect: (question: string) => void;
}

/** The questions to ask next, at the end of the latest reply: one click
 *  asks one as a follow-up. */
export default function SuggestionPills({ suggestions, onSelect }: Props) {
  const { credits } = useAICredits();
  if (suggestions.length === 0 || creditsBlockAnswers(credits)) return null;
  return (
    <section className="next-questions" aria-label="Suggested questions">
      {/* Not a heading: headings make the answer's outline. */}
      <p className="next-questions__label">Ask next</p>
      <ul>
        {suggestions.map((s) => (
          <li key={s.question}>
            <button type="button" className="next-question" title={s.label !== s.question ? s.question : undefined} onClick={() => onSelect(s.question)}>
              <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                <polyline points="15 10 20 15 15 20" />
                <path d="M4 4v7a4 4 0 0 0 4 4h12" />
              </svg>
              <span>{s.label}</span>
            </button>
          </li>
        ))}
      </ul>
    </section>
  );
}

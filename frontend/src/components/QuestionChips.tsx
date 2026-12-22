export interface QuestionChip {
  /** What the button shows. */
  label: string;
  /** What is asked when it is clicked. */
  question: string;
}

interface Props {
  chips: QuestionChip[];
  onSelect: (question: string) => void;
  /** Class prefix: "question-candidates" (desktop) or "ask-suggest" (mobile). */
  prefix: string;
  /** Names the group for assistive technology. */
  ariaLabel: string;
  heading: string;
  /** The heading's element: a section heading on the Ask page, a plain
   *  label inside a conversation, where headings make the answer outline. */
  headingAs?: "h2" | "p";
  className?: string;
}

/** One-click questions, as buttons: the Ask page's candidate questions and a
 *  conversation's suggested questions share this look. */
export default function QuestionChips({ chips, onSelect, prefix, ariaLabel, heading, headingAs: Heading = "h2", className }: Props) {
  if (chips.length === 0) return null;
  return (
    <section className={className ? `${prefix} ${className}` : prefix} aria-label={ariaLabel}>
      <Heading className={`${prefix}__label`}>{heading}</Heading>
      {chips.map((chip) => (
        <button
          key={chip.question}
          type="button"
          className={`${prefix}__item`}
          title={chip.label !== chip.question ? chip.question : undefined}
          onClick={() => onSelect(chip.question)}
        >
          <span className={`${prefix}__text`}>{chip.label}</span>
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <line x1="5" y1="12" x2="19" y2="12" />
            <polyline points="12 5 19 12 12 19" />
          </svg>
        </button>
      ))}
    </section>
  );
}

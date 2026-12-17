import { useState } from "react";

/**
 * Copy in an answer's toolbar: puts the answer (as Markdown) on the
 * clipboard. `iconOnly` draws just the glyph, with `label` as its name.
 */
export default function CopyAnswerButton({ getText, label = "Copy", iconOnly = false }: {
  getText: () => string;
  label?: string;
  iconOnly?: boolean;
}) {
  const [copied, setCopied] = useState(false);
  const copy = () => {
    void navigator.clipboard?.writeText(getText()).then(() => {
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1800);
    });
  };
  const size = iconOnly ? 15 : 13;
  return (
    <button
      type="button"
      className={`answer-tool-btn${iconOnly ? " answer-tool-btn--icon" : ""}`}
      onClick={copy}
      title={iconOnly ? (copied ? "Copied" : `${label} as Markdown`) : "Copy answer as Markdown"}
      aria-label={iconOnly ? (copied ? "Copied" : label) : undefined}
      aria-live="polite"
    >
      {copied ? (
        <svg className="check-draw" width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><polyline points="20 6 9 17 4 12" /></svg>
      ) : (
        <svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><rect x="9" y="9" width="13" height="13" rx="2" ry="2" /><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1" /></svg>
      )}
      {!iconOnly && (copied ? "Copied" : label)}
    </button>
  );
}

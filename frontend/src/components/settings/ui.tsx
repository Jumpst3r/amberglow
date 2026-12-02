import { useEffect, useRef, type CSSProperties, type ReactNode } from "react";
import type { Flash, Tone } from "./useFlash";

/**
 * The parts every settings panel is built from.
 *
 * Each panel used to bring its own: chips borrowed from the answer toolbar,
 * buttons from the MCP page, a save button from the profile form, a notice
 * style per tab. The same decision — a switch, a choice of three, a button
 * with a consequence — looked different depending on which tab asked it.
 * These are the one way to draw each of them.
 */

/** A titled block: a heading, an optional line under it, then its content. */
export function Section({
  title,
  description,
  action,
  danger,
  children,
}: {
  title: string;
  description?: ReactNode;
  /** A control that belongs to the whole block, set against its heading. */
  action?: ReactNode;
  danger?: boolean;
  children: ReactNode;
}) {
  return (
    <section className={`settings-section${danger ? " settings-section--danger" : ""}`}>
      <div className="settings-section__head">
        <div className="settings-section__heading">
          <h3 className="settings-section__title">{title}</h3>
          {description && <p className="settings-section__desc">{description}</p>}
        </div>
        {action}
      </div>
      {children}
    </section>
  );
}

/** The bordered surface a block's rows sit in, divided by hairlines. */
export function Card({ children, padded }: { children: ReactNode; padded?: boolean }) {
  return <div className={`settings-card${padded ? " settings-card--padded" : ""}`}>{children}</div>;
}

/**
 * One setting: what it is on the left, the control that changes it on the
 * right, and anything that opens beneath (a confirmation, a disclosure).
 */
export function Row({
  label,
  help,
  icon,
  control,
  labelId,
  htmlFor,
  children,
}: {
  label: ReactNode;
  help?: ReactNode;
  icon?: ReactNode;
  control?: ReactNode;
  /** Set on the label, for a control that names itself with aria-labelledby. */
  labelId?: string;
  /** Makes the label a real <label> for a native input. */
  htmlFor?: string;
  children?: ReactNode;
}) {
  const LabelTag = htmlFor ? "label" : "span";
  return (
    <div className="settings-row">
      <div className="settings-row__main">
        {icon && <span className="settings-row__icon">{icon}</span>}
        <div className="settings-row__text">
          <LabelTag className="settings-row__label" id={labelId} htmlFor={htmlFor}>{label}</LabelTag>
          {help && <span className="settings-row__help">{help}</span>}
        </div>
        {control && <div className="settings-row__control">{control}</div>}
      </div>
      {children}
    </div>
  );
}

export function Switch({
  checked,
  onChange,
  disabled,
  label,
  labelledBy,
}: {
  checked: boolean;
  onChange: (next: boolean) => void;
  disabled?: boolean;
  label?: string;
  labelledBy?: string;
}) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={checked}
      aria-label={label}
      aria-labelledby={labelledBy}
      className={`settings-switch${checked ? " settings-switch--on" : ""}`}
      disabled={disabled}
      onClick={() => onChange(!checked)}
    >
      <span className="settings-switch__knob" aria-hidden="true" />
    </button>
  );
}

export interface SegmentedOption<T extends string> {
  key: T;
  label: string;
  icon?: ReactNode;
  title?: string;
  style?: CSSProperties;
}

/**
 * A choice of a few, all of them on screen: a radio group drawn as one
 * control. Arrow keys move the choice, as they do in a native radio group, and
 * only the chosen option is a tab stop.
 */
export function Segmented<T extends string>({
  options,
  value,
  onChange,
  disabled,
  labelledBy,
  label,
}: {
  options: SegmentedOption<T>[];
  value: T | null;
  onChange: (key: T) => void;
  disabled?: boolean;
  labelledBy?: string;
  label?: string;
}) {
  const refs = useRef<(HTMLButtonElement | null)[]>([]);
  const current = options.findIndex((o) => o.key === value);

  const onKeyDown = (e: React.KeyboardEvent) => {
    let next = -1;
    const from = current < 0 ? 0 : current;
    if (e.key === "ArrowRight" || e.key === "ArrowDown") next = (from + 1) % options.length;
    if (e.key === "ArrowLeft" || e.key === "ArrowUp") next = (from - 1 + options.length) % options.length;
    if (e.key === "Home") next = 0;
    if (e.key === "End") next = options.length - 1;
    if (next < 0) return;
    e.preventDefault();
    e.stopPropagation();
    onChange(options[next].key);
    refs.current[next]?.focus();
  };

  return (
    <div
      className="settings-segmented"
      role="radiogroup"
      aria-labelledby={labelledBy}
      aria-label={label}
      onKeyDown={onKeyDown}
    >
      {options.map((opt, i) => {
        const on = opt.key === value;
        return (
          <button
            key={opt.key}
            ref={(el) => { refs.current[i] = el; }}
            type="button"
            role="radio"
            aria-checked={on}
            tabIndex={on || (current < 0 && i === 0) ? 0 : -1}
            className={`settings-segmented__option${on ? " settings-segmented__option--on" : ""}`}
            style={opt.style}
            title={opt.title}
            disabled={disabled}
            onClick={() => onChange(opt.key)}
          >
            {opt.icon}
            {opt.label}
          </button>
        );
      })}
    </div>
  );
}

/** What just happened, said next to the control that did it. */
export function Status({ tone, children }: { tone: Tone; children: ReactNode }) {
  return (
    <p
      className={`settings-status settings-status--${tone}`}
      role={tone === "error" ? "alert" : "status"}
    >
      {tone === "ok" && (
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
          <polyline points="5 12 10 17 19 7" />
        </svg>
      )}
      <span>{children}</span>
    </p>
  );
}

/** The message for one control, if the current one is its own. */
export function FlashFor({ flash, at }: { flash: Flash | null; at: string }) {
  if (!flash || flash.at !== at) return null;
  return <Status tone={flash.tone}>{flash.text}</Status>;
}

/**
 * A question asked in place, under the row that raised it.
 *
 * In the flow rather than as a second dialog: a modal over a modal fights the
 * surface underneath it for both Escape and the focus trap.
 */
export function Confirm({
  children,
  confirmLabel,
  busyLabel,
  busy,
  onConfirm,
  onCancel,
}: {
  children: ReactNode;
  confirmLabel: string;
  busyLabel?: string;
  busy?: boolean;
  onConfirm: () => void;
  onCancel: () => void;
}) {
  const cancelRef = useRef<HTMLButtonElement>(null);
  useEffect(() => { cancelRef.current?.focus(); }, []);
  return (
    <div
      className="settings-confirm"
      role="group"
      onKeyDown={(e) => {
        // Escape answers the question, not the dialog around it.
        if (e.key === "Escape" && !busy) { e.stopPropagation(); onCancel(); }
      }}
    >
      <p className="settings-confirm__text">{children}</p>
      <div className="settings-actions">
        <button type="button" className="settings-btn" ref={cancelRef} onClick={onCancel} disabled={busy}>
          Cancel
        </button>
        <button type="button" className="settings-btn settings-btn--danger" onClick={onConfirm} disabled={busy}>
          {busy ? busyLabel ?? confirmLabel : confirmLabel}
        </button>
      </div>
    </div>
  );
}

/** Reference text that most people read once: folded away, one click from open. */
export function Disclosure({ summary, children }: { summary: string; children: ReactNode }) {
  return (
    <details className="settings-disclosure">
      <summary className="settings-disclosure__summary">
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
          <polyline points="9 6 15 12 9 18" />
        </svg>
        {summary}
      </summary>
      <div className="settings-disclosure__body">{children}</div>
    </details>
  );
}

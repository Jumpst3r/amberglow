import { useCallback, useEffect, useId, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { useBackDismiss } from "../../hooks/useBackDismiss";
import { useMobileSheet } from "../../hooks/useMobileSheet";
import { useReadingPrefs } from "../../hooks/useReadingPrefs";
import {
  ALIGN_LABELS,
  FONT_STACKS,
  LEADING_VALUES,
  MEASURE_VALUES,
  SIZE_MAX,
  SIZE_MIN,
  isDefaultPrefs,
  type Align,
  type AnswerFont,
  type Leading,
  type Measure,
} from "../../lib/readingPrefs";

/** A labelled row of mutually exclusive chips, wired up as a radio group. */
function ChipRow<T extends string>({
  label,
  options,
  value,
  onChange,
}: {
  label: string;
  options: { key: T; label: string; title?: string; style?: React.CSSProperties }[];
  value: T;
  onChange: (key: T) => void;
}) {
  const groupId = useId();
  return (
    <div className="reading-controls__row">
      <span className="reading-controls__label" id={groupId}>{label}</span>
      {/* Four options sit two by two: four across truncated "Hyperlegible". */}
      <div
        className={`reading-controls__chips${options.length > 3 ? " reading-controls__chips--two-up" : ""}`}
        role="radiogroup"
        aria-labelledby={groupId}
      >
        {options.map((opt) => (
          <button
            key={opt.key}
            type="button"
            role="radio"
            aria-checked={value === opt.key}
            className={`reading-chip${value === opt.key ? " reading-chip--on" : ""}`}
            style={opt.style}
            title={opt.title}
            onClick={() => onChange(opt.key)}
          >
            {opt.label}
          </button>
        ))}
      </div>
    </div>
  );
}

/**
 * "Aa" popover in the answer toolbar: typeface, text size, leading, measure and
 * justification. Changes apply live to every answer on the page and persist.
 */
export default function ReadingControls() {
  const { prefs, update, stepSize, reset } = useReadingPrefs();
  const [open, setOpen] = useState(false);
  const wrapRef = useRef<HTMLDivElement | null>(null);
  const panelRef = useRef<HTMLElement | null>(null);
  const triggerRef = useRef<HTMLButtonElement | null>(null);
  const panelId = useId();
  const close = useCallback(() => setOpen(false), []);
  // A phone gets a sheet from the bottom edge, outside the page's bar.
  const { ref: sheetRef, isPhone } = useMobileSheet({ onClose: close, active: open });
  useBackDismiss(open && isPhone ? 1 : 0, close);
  const attachPanel = useCallback((node: HTMLDivElement | null) => {
    panelRef.current = node;
    sheetRef(isPhone ? node : null);
  }, [sheetRef, isPhone]);

  useEffect(() => {
    if (!open) return;
    const onClick = (e: MouseEvent) => {
      const at = e.target as Node;
      if (!wrapRef.current?.contains(at) && !panelRef.current?.contains(at)) setOpen(false);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      setOpen(false);
      triggerRef.current?.focus();
    };
    document.addEventListener("mousedown", onClick);
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("mousedown", onClick);
      document.removeEventListener("keydown", onKey);
    };
  }, [open]);

  useEffect(() => { if (open) panelRef.current?.focus(); }, [open]);

  const panel = open && (
    <div
      id={panelId}
      ref={attachPanel}
      className={`reading-controls__panel${isPhone ? " reading-controls__panel--sheet" : ""}`}
      role="dialog"
      aria-label="Reading settings"
      aria-modal={isPhone || undefined}
      tabIndex={-1}
    >
      {isPhone && <div className="sheet-grab" data-sheet-handle aria-hidden="true" />}
      <ChipRow<AnswerFont>
        label="Typeface"
        value={prefs.font}
        onChange={(font) => update({ font })}
        options={(Object.keys(FONT_STACKS) as AnswerFont[]).map((key) => ({
          key,
          label: FONT_STACKS[key].label,
          title: FONT_STACKS[key].hint,
          // Preview each option in its own face.
          style: { fontFamily: FONT_STACKS[key].stack },
        }))}
      />

      <div className="reading-controls__row">
        <span className="reading-controls__label" id={`${panelId}-size`}>Text size</span>
        <div className="reading-stepper" role="group" aria-labelledby={`${panelId}-size`}>
          <button
            type="button"
            className="reading-stepper__btn"
            onClick={() => stepSize(-1)}
            disabled={prefs.size <= SIZE_MIN}
            aria-label="Decrease text size"
          >
            <span aria-hidden="true">A</span>
            <span className="reading-stepper__sign" aria-hidden="true">−</span>
          </button>
          <span className="reading-stepper__value" aria-live="polite">{prefs.size}px</span>
          <button
            type="button"
            className="reading-stepper__btn reading-stepper__btn--lg"
            onClick={() => stepSize(1)}
            disabled={prefs.size >= SIZE_MAX}
            aria-label="Increase text size"
          >
            <span aria-hidden="true">A</span>
            <span className="reading-stepper__sign" aria-hidden="true">+</span>
          </button>
        </div>
      </div>

      <ChipRow<Leading>
        label="Line spacing"
        value={prefs.leading}
        onChange={(leading) => update({ leading })}
        options={(Object.keys(LEADING_VALUES) as Leading[]).map((key) => ({
          key,
          label: LEADING_VALUES[key].label,
        }))}
      />

      <ChipRow<Measure>
        label="Line width"
        value={prefs.measure}
        onChange={(measure) => update({ measure })}
        options={(Object.keys(MEASURE_VALUES) as Measure[]).map((key) => ({
          key,
          label: MEASURE_VALUES[key].label,
          title: `${MEASURE_VALUES[key].value} measure`,
        }))}
      />

      <ChipRow<Align>
        label="Alignment"
        value={prefs.align}
        onChange={(align) => update({ align })}
        options={(Object.keys(ALIGN_LABELS) as Align[]).map((key) => ({
          key,
          label: ALIGN_LABELS[key],
          title: key === "justify"
            ? "Flush both edges, with hyphenation"
            : "Even word spacing, ragged right edge",
        }))}
      />

      <button
        type="button"
        className="reading-controls__reset"
        onClick={reset}
        disabled={isDefaultPrefs(prefs)}
      >
        Reset to defaults
      </button>
    </div>
  );

  return (
    <div className="reading-controls" ref={wrapRef}>
      <button
        ref={triggerRef}
        type="button"
        className={`answer-tool-btn reading-controls__trigger${open ? " answer-tool-btn--on" : ""}`}
        onClick={() => setOpen((v) => !v)}
        title="Reading settings: typeface, size, spacing"
        aria-label="Reading settings"
        aria-expanded={open}
        aria-haspopup="dialog"
        aria-controls={open ? panelId : undefined}
      >
        Aa
      </button>

      {open && (isPhone
        ? createPortal(<><div className="reading-controls__backdrop" aria-hidden="true" />{panel}</>, document.body)
        : panel)}
    </div>
  );
}

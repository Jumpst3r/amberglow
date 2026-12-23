import { useEffect, useRef, useState, type RefObject } from "react";
import RichText from "../RichText";

interface CardState {
  num: string;
  title: string;
  page: string;
  /** The figure or table quoted from ("Table 2"), if it is one. */
  figure: string;
  quote: string;
  /** A paper from outside the library, quoted from its abstract. */
  external: boolean;
  top: number;
  left: number;
  below: boolean;
}

const CARD_WIDTH = 320;
const OPEN_DELAY = 250;

/**
 * A preview of the cited passage on hover or keyboard focus of a citation
 * mark: paper, page and quote, so a reader can check a claim without
 * opening the PDF. One card serves every answer on the page — it listens on
 * the column and reads the mark's data attributes — so marks re-rendered by
 * a streaming answer never lose it.
 */
export default function CitationHoverCard({ rootRef }: { rootRef: RefObject<HTMLElement | null> }) {
  const [card, setCard] = useState<CardState | null>(null);
  const timerRef = useRef<number | null>(null);
  const currentRef = useRef<HTMLElement | null>(null);
  // A click opens the PDF and re-renders the answer, which swaps the mark
  // under the pointer for a fresh element; without this the card would pop
  // straight back over the text the reader just acted on.
  const suppressedRef = useRef<string | null>(null);

  useEffect(() => {
    const root = rootRef.current;
    if (!root) return;
    // Touch has no hover, and a tap already opens the PDF.
    const canHover = window.matchMedia?.("(hover: hover)").matches ?? true;

    const clear = () => {
      if (timerRef.current) window.clearTimeout(timerRef.current);
      timerRef.current = null;
    };
    const hide = () => {
      clear();
      currentRef.current = null;
      setCard(null);
    };
    const show = (el: HTMLElement, immediate: boolean) => {
      if (currentRef.current === el) return;
      clear();
      currentRef.current = el;
      const open = () => {
        if (currentRef.current !== el || !el.isConnected) return;
        const r = el.getBoundingClientRect();
        const below = r.top < 200;
        const left = Math.min(Math.max(8, r.left + r.width / 2 - CARD_WIDTH / 2), window.innerWidth - CARD_WIDTH - 8);
        setCard({
          num: el.dataset.num ?? "",
          title: el.dataset.tipTitle ?? "",
          page: el.dataset.tipPage ?? "",
          figure: el.dataset.tipFigure ?? "",
          quote: el.dataset.tipQuote ?? "",
          external: el.dataset.tipExternal === "1",
          top: below ? r.bottom + 8 : r.top - 8,
          left,
          below,
        });
      };
      if (immediate) open();
      else timerRef.current = window.setTimeout(open, OPEN_DELAY);
    };
    const identity = (el: HTMLElement) => `${el.dataset.num}\u0000${el.dataset.tipQuote ?? ""}`;
    const markOf = (t: EventTarget | null) =>
      t instanceof Element ? (t.closest("sup.citation-ref[data-tip-title]") as HTMLElement | null) : null;

    const onOver = (e: MouseEvent) => {
      if (!canHover) return;
      const el = markOf(e.target);
      if (el && identity(el) !== suppressedRef.current) show(el, false);
    };
    const onOut = (e: MouseEvent) => {
      const el = markOf(e.target);
      if (el && !el.contains(e.relatedTarget as Node | null)) {
        hide();
        if (!markOf(e.relatedTarget)) suppressedRef.current = null;
      }
    };
    const onClick = (e: MouseEvent) => {
      const el = markOf(e.target);
      suppressedRef.current = el ? identity(el) : null;
      hide();
    };
    const onFocus = (e: FocusEvent) => {
      const el = markOf(e.target);
      if (el && el.matches(":focus-visible")) show(el, true);
    };
    const onBlur = (e: FocusEvent) => { if (markOf(e.target)) hide(); };
    const onKey = (e: KeyboardEvent) => { if (e.key === "Escape") hide(); };

    root.addEventListener("mouseover", onOver);
    root.addEventListener("mouseout", onOut);
    root.addEventListener("focusin", onFocus);
    root.addEventListener("focusout", onBlur);
    root.addEventListener("scroll", hide, { passive: true });
    root.addEventListener("click", onClick);
    document.addEventListener("keydown", onKey);
    return () => {
      clear();
      root.removeEventListener("mouseover", onOver);
      root.removeEventListener("mouseout", onOut);
      root.removeEventListener("focusin", onFocus);
      root.removeEventListener("focusout", onBlur);
      root.removeEventListener("scroll", hide);
      root.removeEventListener("click", onClick);
      document.removeEventListener("keydown", onKey);
    };
  }, [rootRef]);

  if (!card) return null;
  return (
    <div
      className={`cite-card${card.below ? " cite-card--below" : ""}`}
      style={{ top: card.top, left: card.left, width: CARD_WIDTH }}
      role="tooltip"
    >
      <div className="cite-card__head">
        <span className="cite-card__num">{card.num}</span>
        <span className="cite-card__title">{card.title}</span>
        {card.external
          ? <span className="cite-card__page">abstract</span>
          : card.page && <span className="cite-card__page">{card.figure && `${card.figure}, `}p. {card.page}</span>}
      </div>
      {card.quote && <p className="cite-card__quote">“<RichText text={card.quote} mode="math" />”</p>}
      <div className="cite-card__hint">
        {card.external ? "Not in your library. Click to open the paper's page" : "Click to open at this passage"}
      </div>
    </div>
  );
}
